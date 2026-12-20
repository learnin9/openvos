package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"gorm.io/gorm"

	"openvos/internal/sngrep"
	"openvos/internal/telephony"
)

// 仅在 TestManagement 的无外网容器内执行。使用管理端的实际会话和原生 sngrep。
func checkSignalTerminal(t *testing.T, db *gorm.DB, native string, cookie *http.Cookie) {
	t.Helper()
	var carrier, customer telephony.Trunk
	var phone telephony.Extension
	for _, row := range []struct {
		dest      any
		condition string
	}{
		{&carrier, "code='GW1-EDIT'"}, {&customer, "code='PBX1'"}, {&phone, "username='1001'"},
	} {
		if err := db.Where(row.condition).First(row.dest).Error; err != nil {
			t.Fatal(err)
		}
	}
	if _, err := sngrep.Resolve(db, native, "customer", customer.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := sngrep.Resolve(db, native, "extension", phone.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := sngrep.Resolve(db, native, "customer", carrier.ID); err == nil {
		t.Fatal("中继类别不匹配")
	}

	const host = "127.0.0.1:8080"
	const url = "/api/system/sngrep"
	ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
	defer cancel()
	call := func(method, body string, want int) (busy bool) {
		t.Helper()
		r, err := http.NewRequestWithContext(ctx, method, "http://"+host+url, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r.AddCookie(cookie)
		r.Header.Set("X-OpenVOS", "1")
		r.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("%s 信令跟踪接口异常 %d", method, res.StatusCode)
		}
		if method == "GET" {
			var status struct{ Busy bool }
			if err := json.NewDecoder(res.Body).Decode(&status); err != nil {
				t.Fatal(err)
			}
			return status.Busy
		}
		return false
	}
	waitIdle := func() {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for call("GET", "", 200) {
			if time.Now().After(deadline) {
				t.Fatal("信令终端未释放")
			}
			time.Sleep(30 * time.Millisecond)
		}
	}
	dial := func() *websocket.Conn {
		t.Helper()
		ws, _, err := websocket.Dial(ctx, fmt.Sprintf("ws://%s%s/carrier/%d", host, url, carrier.ID), &websocket.DialOptions{
			HTTPHeader:   http.Header{"Origin": {"http://" + host}, "Cookie": {cookie.Name + "=" + cookie.Value}},
			Subprotocols: []string{signalProtocol},
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ws.CloseNow() })
		return ws
	}
	rejected := func() {
		t.Helper()
		_, _, err := dial().Read(ctx)
		if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
			t.Fatalf("未拒绝被禁用或重复的终端 %v", err)
		}
	}
	write := func(ws *websocket.Conn, data string) {
		t.Helper()
		if err := ws.Write(ctx, websocket.MessageText, []byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	until := func(ws *websocket.Conn, token string) string {
		t.Helper()
		var output bytes.Buffer
		for !bytes.Contains(output.Bytes(), []byte(token)) {
			typ, data, err := ws.Read(ctx)
			if err != nil || typ != websocket.MessageBinary {
				t.Fatalf("未收到终端画面 %q，已收 %d 字节，%v", token, output.Len(), err)
			}
			output.Write(data)
		}
		return output.String()
	}
	expectStop := func(ws *websocket.Conn) {
		t.Helper()
		for {
			if _, _, err := ws.Read(ctx); err != nil {
				if ctx.Err() != nil {
					t.Fatal("终端未按时断开")
				}
				break
			}
		}
		waitIdle()
	}

	rejected()
	call("PUT", `{"enabled":true}`, 204)
	ws := dial()
	write(ws, `{"cols":147,"rows":30}`)
	until(ws, "Online [any]")
	rejected()
	sendSignalCall(t)
	until(ws, "INVITE")
	write(ws, `{"key":"Enter"}`)
	flow := until(ws, "BYE")
	if !strings.Contains(flow, "Call flow for inbound-010124") || !strings.Contains(flow, "180 Ringing") {
		t.Fatal("未进入所选中继的呼叫流程图")
	}
	write(ws, `{"key":"t"}`)
	time.Sleep(150 * time.Millisecond)
	write(ws, `{"key":"t"}`)
	until(ws, "Max-Forwards")
	call("PUT", `{"enabled":false}`, 204)
	expectStop(ws)
	rejected()

	call("PUT", `{"enabled":true}`, 204)
	ws = dial()
	until(ws, "Online [any]")
	write(ws, `{"key":"unsupported"}`)
	expectStop(ws)
	ws = dial()
	until(ws, "Online [any]")
	ws.CloseNow()
	waitIdle()
	call("PUT", `{"enabled":false}`, 204)
}

func sendSignalCall(t *testing.T) {
	t.Helper()
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.3"), Port: 5075})
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	peer, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5060})
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	// 同一 IP 上的另一个中继先发起呼叫。选中第一条记录时应只看到 5075 的对话。
	other, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.3"), Port: 5071})
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	for i, method := range []string{"INVITE", "180 Ringing", "200 OK", "ACK", "BYE", "200 OK"} {
		req := method + " sip:010124@127.0.0.1 SIP/2.0"
		sock, addr := udp, peer.LocalAddr()
		cseq := method
		if method[0] < 'A' {
			req = "SIP/2.0 " + method
			sock, addr = peer, udp.LocalAddr()
			cseq = "INVITE"
			if i > 3 {
				cseq = "BYE"
			}
		}
		num := 1
		if i >= 4 {
			num = 2
		}
		msg := fmt.Sprintf("%s\r\nVia: SIP/2.0/UDP 127.0.0.3:5075;branch=z9hG4bK-test\r\nFrom: <sip:1001@127.0.0.3>;tag=test\r\nTo: <sip:010124@127.0.0.1>\r\nCall-ID: inbound-010124\r\nCSeq: %d %s\r\nMax-Forwards: 70\r\nContent-Length: 0\r\n\r\n", req, num, cseq)
		if method == "INVITE" {
			unrelated := strings.NewReplacer("5075", "5071", "inbound-010124", "other-trunk").Replace(msg)
			if _, err := other.WriteTo([]byte(unrelated), addr); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := sock.WriteTo([]byte(msg), addr); err != nil {
			t.Fatal(err)
		}
		time.Sleep(80 * time.Millisecond)
	}
}
