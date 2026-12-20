package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"openvos/internal/auth"
	"openvos/internal/sngrep"
	"openvos/internal/validation"
)

// 只允许一个实时查看会话。管理端重启后开关恢复关闭。
type signalTerminal struct {
	parent  context.Context
	mu      sync.Mutex
	enabled bool
	cancel  context.CancelFunc
}

func (t *signalTerminal) status(c *gin.Context) {
	t.mu.Lock()
	enabled, busy := t.enabled, t.cancel != nil
	t.mu.Unlock()
	c.JSON(http.StatusOK, gin.H{"enabled": enabled, "available": sngrep.Available(), "busy": busy})
}

func (t *signalTerminal) toggle(c *gin.Context) {
	var input struct {
		Enabled *bool `json:"enabled"`
	}
	if !decode(c, &input) {
		return
	}
	if input.Enabled == nil {
		c.JSON(400, gin.H{"error": "请选择是否启用信令跟踪"})
		return
	}
	if *input.Enabled && !sngrep.Available() {
		c.JSON(503, gin.H{"error": "请检查 sngrep 和 prlimit 是否已安装且权限正确"})
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.enabled = *input.Enabled
	if !t.enabled && t.cancel != nil {
		t.cancel()
	}
	if entry := auditEntry(c); entry != nil {
		entry.Detail = "关闭实时信令跟踪"
		if t.enabled {
			entry.Detail = "启用实时信令跟踪"
		}
	}
	c.Status(http.StatusNoContent)
}

func (t *signalTerminal) reserve() (context.Context, context.CancelFunc, string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.enabled {
		return nil, nil, "请先在系统设置中启用信令跟踪"
	}
	if t.cancel != nil {
		return nil, nil, "已有信令终端正在运行"
	}
	ctx, cancel := context.WithTimeout(t.parent, 10*time.Minute)
	t.cancel = cancel
	return ctx, cancel, ""
}

func (t *signalTerminal) release() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.cancel()
	t.cancel = nil
}

const signalProtocol = "openvos.sngrep.v1"

func (s server) signalStream(c *gin.Context) {
	r := c.Request
	origin := c.GetHeader("Origin")
	// 浏览器的 WebSocket 握手不能自定义 X-OpenVOS。必须同源并声明固定子协议。
	if (origin != "https://"+r.Host && (s.secure || r.TLS != nil || origin != "http://"+r.Host)) ||
		c.GetHeader("Sec-WebSocket-Protocol") != signalProtocol || r.URL.RawQuery != "" {
		c.Status(http.StatusForbidden)
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	kind := c.Param("kind")
	if err != nil || id == 0 || (kind != "extension" && kind != "carrier" && kind != "customer") {
		c.Status(http.StatusBadRequest)
		return
	}
	ws, err := websocket.Accept(c.Writer, r, &websocket.AcceptOptions{Subprotocols: []string{signalProtocol}})
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ws.SetReadLimit(96)
	entry := auditEntry(c)
	if entry != nil {
		entry.Status = http.StatusForbidden
	}
	ctx, cancel, reason := s.terminal.reserve()
	if reason != "" {
		ws.Close(websocket.StatusPolicyViolation, reason)
		return
	}
	defer s.terminal.release()
	lookup, stop := context.WithTimeout(ctx, 3*time.Second)
	target, err := sngrep.Resolve(s.db.WithContext(lookup), s.opensipsDatabase, kind, id)
	stop()
	if err != nil {
		reason = "无法读取跟踪对象，请刷新后重试"
		var input validation.Error
		if errors.As(err, &input) {
			reason = input.Error()
		}
		ws.Close(websocket.StatusPolicyViolation, reason)
		return
	}
	if entry != nil {
		entry.Detail = "实时信令跟踪 · " + auditText(target.Label, 150)
		entry.Status = http.StatusServiceUnavailable
	}
	term, err := sngrep.Start(ctx, target)
	if err != nil {
		s.log.Warn("启动 sngrep 失败", zap.Error(err))
		ws.Close(websocket.StatusInternalError, "信令终端启动失败，请检查 sngrep 及抓包权限")
		return
	}
	defer term.Close()
	token, _ := c.Cookie(cookieName)
	ip := clientIP(c)
	var workers sync.WaitGroup
	defer func() {
		cancel()
		ws.CloseNow()
		workers.Wait()
	}()
	workers.Go(func() {
		defer cancel()
		readTerminalKeys(ws, term)
	})
	workers.Go(func() {
		defer cancel()
		s.watchTerminal(ctx, ws, token, ip)
	})
	buf := make([]byte, 16384)
	for {
		n, err := term.Read(buf)
		if n > 0 {
			out, stop := context.WithTimeout(ctx, 4*time.Second)
			writeErr := ws.Write(out, websocket.MessageBinary, buf[:n])
			stop()
			if writeErr != nil {
				return
			}
			if entry != nil {
				entry.Status = http.StatusOK
			}
		}
		if err != nil {
			exitErr := term.Wait()
			switch {
			case errors.Is(ctx.Err(), context.DeadlineExceeded):
				ws.Close(websocket.StatusNormalClosure, "已达到 10 分钟跟踪时限")
			case ctx.Err() != nil:
				ws.Close(websocket.StatusNormalClosure, "信令跟踪已停止")
			case exitErr != nil:
				if entry != nil {
					entry.Status = http.StatusServiceUnavailable
				}
				s.log.Warn("sngrep 退出异常", zap.Error(exitErr))
				ws.Close(websocket.StatusInternalError, "sngrep 异常退出，请检查抓包权限和资源限制")
			default:
				ws.Close(websocket.StatusNormalClosure, "信令终端已结束")
			}
			return
		}
	}
}

func (s server) watchTerminal(ctx context.Context, ws *websocket.Conn, token, ip string) {
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			state, ok := s.guard.Session(token, ip)
			if !ok || state.MustChange {
				return
			}
			check, stop := context.WithTimeout(ctx, 2*time.Second)
			version, err := auth.CurrentPasswordVersion(s.db.WithContext(check))
			if err == nil && version == state.PasswordVersion {
				err = ws.Ping(check)
			}
			stop()
			if err != nil || version != state.PasswordVersion {
				return
			}
		}
	}
}

type terminalInput struct {
	Key  string `json:"key"`
	Cols uint16 `json:"cols"`
	Rows uint16 `json:"rows"`
}

func readTerminalKeys(ws *websocket.Conn, term *sngrep.Terminal) {
	start, count := time.Now(), 0
	for {
		// 由主循环关闭连接并中止读取，保留服务端发送关闭原因的机会。
		kind, raw, err := ws.Read(context.Background())
		if err != nil || kind != websocket.MessageText {
			return
		}
		if time.Since(start) >= time.Second {
			start, count = time.Now(), 0
		}
		count++
		var input terminalInput
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if count > 100 || !json.Valid(raw) || dec.Decode(&input) != nil {
			return
		}
		if input.Key != "" {
			if input.Cols != 0 || input.Rows != 0 || term.Key(input.Key) != nil {
				return
			}
		} else if term.Resize(input.Cols, input.Rows) != nil {
			return
		}
	}
}
