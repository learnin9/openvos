package telephony

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Monitor struct {
	OpenSIPSSocket string
	RTPengineNG    string
}

func (m Monitor) OpenSIPSReady(ctx context.Context) bool {
	var result struct{ Server string }
	return m.openSIPSMI(ctx, "core:version", nil, &result) == nil && result.Server != ""
}

func (m Monitor) MediaReady(ctx context.Context) bool {
	cookie := rand.Text()
	data, err := mediaExchange(ctx, m.RTPengineNG, []byte(cookie+` {"command":"ping"}`))
	prefix, payload, ok := bytes.Cut(data, []byte(" "))
	var result struct{ Result string }
	return err == nil && ok && string(prefix) == cookie && json.Unmarshal(payload, &result) == nil && result.Result == "pong"
}

type LiveCall struct {
	ID        string     `json:"id"`
	CallID    string     `json:"callId"`
	Caller    string     `json:"caller"`
	Callee    string     `json:"callee"`
	Direction string     `json:"direction,omitempty"`
	Status    string     `json:"status"`
	Started   *time.Time `json:"startedAt,omitempty"`
	Answered  *time.Time `json:"answeredAt,omitempty"`
}

type DialogCounts struct {
	Connected *int `json:"connected"`
	Early     *int `json:"early"`
}

type LiveCalls struct {
	DialogCounts
	More  bool       `json:"more"`
	Calls []LiveCall `json:"calls"`
	Total int        `json:"-"`
}

const LivePageSize = 20

var ErrMIIncomplete = errors.New("OpenSIPS 返回了不完整的管理响应")

// DeviceCalls 查询 reserve_call 占用的名额，包含振铃、已接通和映射话机。
func (m Monitor) DeviceCalls(ctx context.Context, key string) (int, error) {
	var result struct {
		Profile struct {
			Name, Value string
			Count       *int
		}
	}
	params := map[string]string{"profile": "callLimit", "value": key}
	if err := m.openSIPSMI(ctx, "dialog:profile_get_size", params, &result); err != nil {
		return 0, err
	}
	p := result.Profile
	if p.Name != "callLimit" || p.Value != key || p.Count == nil || *p.Count < 0 {
		return 0, ErrMIIncomplete
	}
	return *p.Count, nil
}

type MICommandError struct {
	Method string
	Code   int
}

func (e MICommandError) Error() string {
	return fmt.Sprintf("OpenSIPS %s 返回错误 %d", e.Method, e.Code)
}

type liveDialog struct {
	ID, CallID string
	Caller     string `json:"from_uri"`
	Callee     string `json:"to_uri"`
	State      int
	TimeStart  int64
	Context    struct{ Values []map[string]json.RawMessage }
}

func (m Monitor) liveDialogs(ctx context.Context, offset, pageSize int) ([]liveDialog, int, error) {
	next, total := offset, offset+pageSize
	limit := min(pageSize, LivePageSize)
	dialogs := make([]liveDialog, 0, pageSize)
	for len(dialogs) < pageSize && next < total {
		var batch struct {
			Count   int
			Dialogs []liveDialog
		}
		size := min(limit, pageSize-len(dialogs))
		err := m.openSIPSMI(ctx, "dialog:list_ctx", map[string]any{"index": next, "counter": size}, &batch)
		var commandError MICommandError
		if size > 1 && (errors.Is(err, ErrMIIncomplete) || (errors.As(err, &commandError) && commandError.Code == -32603)) {
			limit = size / 2
			continue
		}
		if err != nil {
			return nil, 0, err
		}
		dialogs = append(dialogs, batch.Dialogs...)
		total = batch.Count
		next += len(batch.Dialogs)
		if len(batch.Dialogs) < size {
			break
		}
	}
	return dialogs, total, nil
}

// 首页只读全局计数，不枚举 SIP 对话。缺少计数时保留空值。
func (m Monitor) Counts(ctx context.Context) (DialogCounts, error) {
	var result DialogCounts
	var stats map[string]int
	if err := m.openSIPSMI(ctx, "get_statistics", map[string]any{"statistics": []string{"dialog:"}}, &stats); err != nil {
		return result, err
	}
	for name, count := range stats {
		_, stat, found := strings.Cut(name, ":")
		if !found {
			stat = name
		}
		switch strings.TrimSpace(stat) {
		case "active_dialogs":
			result.Connected = &count
		case "early_dialogs":
			result.Early = &count
		}
	}
	return result, nil
}

func (m Monitor) Calls(ctx context.Context, offset, pageSize int) (LiveCalls, error) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	statsDone := make(chan DialogCounts, 1)
	go func() {
		counts, _ := m.Counts(ctx)
		statsDone <- counts
	}()
	dialogs, total, err := m.liveDialogs(ctx, offset, pageSize)
	if err != nil {
		return LiveCalls{}, err
	}
	more := len(dialogs) > 0 && offset+len(dialogs) < total
	result := LiveCalls{DialogCounts: <-statsDone, Total: total, More: more, Calls: make([]LiveCall, 0, len(dialogs))}
	var early, connected int
	seen := make(map[string]bool, len(dialogs))
	for _, dialog := range dialogs {
		if dialog.State < 1 || dialog.State > 4 {
			continue
		}
		if seen[dialog.ID] {
			continue
		}
		seen[dialog.ID] = true
		row := LiveCall{ID: dialog.ID, CallID: dialog.CallID, Caller: dialog.Caller, Callee: dialog.Callee, Status: "ringing"}
		if dialog.State >= 3 {
			row.Status = "connected"
			row.Answered = unixTime(dialog.TimeStart)
			connected++
		} else if dialog.State == 2 {
			early++
		}
		for _, values := range dialog.Context.Values {
			if value := values["direction"]; value != nil {
				_ = json.Unmarshal(value, &row.Direction)
			}
			if value := values["request_time"]; value != nil {
				var seconds int64
				if json.Unmarshal(value, &seconds) != nil {
					var stamp string
					_ = json.Unmarshal(value, &stamp)
					seconds, _ = strconv.ParseInt(stamp, 10, 64)
				}
				row.Started = unixTime(seconds)
			}
		}
		result.Calls = append(result.Calls, row)
	}
	if offset == 0 && !more {
		if result.Connected == nil {
			result.Connected = &connected
		}
		if result.Early == nil {
			result.Early = &early
		}
	}
	return result, nil
}

func unixTime(seconds int64) *time.Time {
	if seconds <= 0 {
		return nil
	}
	value := time.Unix(seconds, 0).UTC()
	return &value
}

func (m Monitor) openSIPSMI(ctx context.Context, method string, params any, result any) error {
	id := rand.Text()
	request := map[string]any{"jsonrpc": "2.0", "method": method, "id": id}
	if params != nil {
		request["params"] = params
	}
	data, err := json.Marshal(request)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp(filepath.Dir(m.OpenSIPSSocket), ".openvos-mi-")
	if errors.Is(err, os.ErrPermission) {
		dir, err = os.MkdirTemp("/tmp", "openvos-mi-")
	}
	if err != nil {
		return err
	}
	defer os.Remove(dir)
	// OpenSIPS 通过文件名回复到随机私有目录中的套接字。
	if err := os.Chmod(dir, 0711); err != nil {
		return err
	}
	address := &net.UnixAddr{Name: filepath.Join(dir, "reply.sock"), Net: "unixgram"}
	defer os.Remove(address.Name)
	conn, err := net.ListenUnixgram("unixgram", address)
	if err != nil {
		return err
	}
	defer conn.Close()
	// mi_datagram 使用独立的发送套接字回复，通过随机 JSON-RPC ID 关联响应。
	if err := os.Chmod(address.Name, 0622); err != nil {
		return err
	}
	if err := conn.SetDeadline(probeDeadline(ctx)); err != nil {
		return err
	}
	remote := &net.UnixAddr{Name: m.OpenSIPSSocket, Net: "unixgram"}
	if _, err := conn.WriteToUnix(data, remote); err != nil {
		return err
	}
	reply := make([]byte, 256<<10)
	n, err := conn.Read(reply)
	if err != nil {
		return err
	}
	var envelope struct {
		ID     string
		Result json.RawMessage
		Error  *struct{ Code int }
	}
	if json.Unmarshal(reply[:n], &envelope) != nil {
		return ErrMIIncomplete
	}
	if envelope.Error != nil && (envelope.ID == id || envelope.ID == "") {
		return MICommandError{Method: method, Code: envelope.Error.Code}
	}
	if envelope.ID != id || len(envelope.Result) == 0 {
		return errors.New("OpenSIPS 管理接口未返回有效结果")
	}
	return json.Unmarshal(envelope.Result, result)
}

func probeDeadline(ctx context.Context) time.Time {
	end := time.Now().Add(2 * time.Second)
	if deadline, ok := ctx.Deadline(); ok && deadline.Before(end) {
		return deadline
	}
	return end
}

func mediaExchange(ctx context.Context, remote string, request []byte) ([]byte, error) {
	conn, err := (&net.Dialer{Deadline: probeDeadline(ctx)}).DialContext(ctx, "udp", remote)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if err := conn.SetDeadline(probeDeadline(ctx)); err != nil {
		return nil, err
	}
	if _, err := conn.Write(request); err != nil {
		return nil, err
	}
	data := make([]byte, 2048)
	n, err := conn.Read(data)
	return data[:n], err
}
