package telephony

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestLiveDialogsWithLimitedMIResponse(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("OpenSIPS 使用 Linux Unix 数据报套接字")
	}
	dir, err := os.MkdirTemp("/tmp", "openvos-monitor-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(dir)
	address := &net.UnixAddr{Name: filepath.Join(dir, "mi.sock"), Net: "unixgram"}
	conn, err := net.ListenUnixgram("unixgram", address)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(address.Name)
	done := make(chan struct{})
	go func() {
		defer close(done)
		packet := make([]byte, 4096)
		for {
			n, peer, err := conn.ReadFromUnix(packet)
			if err != nil {
				return
			}
			var request struct {
				ID     string
				Method string
				Params struct{ Index, Counter int }
			}
			if json.Unmarshal(packet[:n], &request) != nil {
				continue
			}
			var result string
			if request.Method == "get_statistics" {
				result = fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"error":{"code":404}}`, request.ID)
			} else if request.Params.Counter > 5 {
				result = `{"jsonrpc":"2.0","result":`
			} else {
				const total = 23
				rows := make([]liveDialog, 0, request.Params.Counter)
				for i := request.Params.Index; i < min(request.Params.Index+request.Params.Counter, total); i++ {
					rows = append(rows, liveDialog{ID: fmt.Sprint(i), State: 4, Caller: "sip:1001@pbx.test"})
				}
				body, _ := json.Marshal(rows)
				result = fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"result":{"count":%d,"Dialogs":%s}}`, request.ID, total, body)
			}
			_, _ = conn.WriteToUnix([]byte(result), peer)
		}
	}()
	defer func() { _ = conn.Close(); <-done }()
	monitor := Monitor{OpenSIPSSocket: address.Name}
	first, err := monitor.Calls(context.Background(), 0, LivePageSize)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Calls) != LivePageSize || first.Total != 23 || !first.More || first.Connected != nil || first.Early != nil {
		t.Fatalf("分页缩小后仍应返回完整第一页，缺失的全局计数保留为空，%+v", first)
	}
	next, err := monitor.Calls(context.Background(), 20, 10)
	if err != nil || len(next.Calls) != 3 || next.More || next.Calls[0].ID != "20" {
		t.Fatalf("下一页对话不完整，%+v，%v", next, err)
	}
	large, err := monitor.Calls(context.Background(), 0, 50)
	if err != nil || len(large.Calls) != 23 || large.Total != 23 || large.More {
		t.Fatalf("每页 50 条时未合并全部 MI 批次，%+v，%v", large, err)
	}
}
