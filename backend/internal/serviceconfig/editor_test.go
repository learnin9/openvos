package serviceconfig

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

const oldNode = "log_level=2\nsocket=udp:127.0.0.1:5060\n"
const newNode = "log_level=3\nsocket=tcp:[::1]:5060 as 203.0.113.10:5061\n"

func editorFixture(t *testing.T) *ConfigEditor {
	t.Helper()
	e := &ConfigEditor{dir: t.TempDir(), file: nodeConfig, limit: maxNodeSize, group: -1, validate: checkNode,
		meta:   func(os.FileInfo) (int, bool) { return -1, true },
		target: func(context.Context) error { return nil }, restart: func(context.Context, bool) error { return nil }}
	for name, content := range map[string]string{nodeConfig: oldNode, entryConfig: "include_file \"node.cfg\"\ninclude_file \"modules.cfg\"\n"} {
		if err := os.WriteFile(filepath.Join(e.dir, name), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	e.check = func(_ context.Context, path string) error {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		match := regexp.MustCompile(`^include_file "(\.openvos-node-[0-9]+\.cfg)"\ninclude_file "modules.cfg"\n$`).FindSubmatch(data)
		if match == nil {
			t.Fatalf("完整配置入口未保留，%s", data)
		}
		expectConfig(t, filepath.Join(e.dir, string(match[1])), newNode)
		expectConfig(t, filepath.Join(e.dir, nodeConfig), oldNode)
		return nil
	}
	return e
}

func expectConfig(t *testing.T, path, expected string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != expected {
		t.Fatalf("%s = %q, err = %v", filepath.Base(path), data, err)
	}
}

func testDraft(t *testing.T, e *ConfigEditor) string {
	t.Helper()
	state, err := e.Read()
	if err != nil {
		t.Fatal(err)
	}
	token, err := e.Test(t.Context(), "session", File{Content: newNode, Revision: state.Revision})
	if err != nil || token == "" {
		t.Fatalf("test token = %q, err = %v", token, err)
	}
	return token
}

func TestConfigEditorPublishesTestedDraft(t *testing.T) {
	e := editorFixture(t)
	token := testDraft(t, e)
	live := filepath.Join(e.dir, nodeConfig)
	expectConfig(t, live, oldNode)
	if _, err := e.Publish(t.Context(), "another session", token); !errors.Is(err, ErrTestNeeded) {
		t.Fatalf("publish from another session = %v", err)
	}
	e.restart = func(_ context.Context, recovering bool) error {
		if recovering {
			t.Fatal("正常发布不应回退")
		}
		expectConfig(t, live, newNode)
		return nil
	}
	result, err := e.Publish(t.Context(), "session", token)
	if err != nil || result.Content != newNode {
		t.Fatalf("publish result = %+v, err = %v", result, err)
	}
	expectConfig(t, filepath.Join(e.dir, e.backupName()), oldNode)
	if _, err := e.Publish(t.Context(), "session", token); !errors.Is(err, ErrTestNeeded) {
		t.Fatalf("repeated publish = %v", err)
	}
	staged, err := filepath.Glob(filepath.Join(e.dir, ".openvos-*.cfg"))
	if err != nil || len(staged) != 0 {
		t.Fatalf("remaining staged files = %v, err = %v", staged, err)
	}
}

func TestConfigEditorRejectsStaleDraft(t *testing.T) {
	e := editorFixture(t)
	token := testDraft(t, e)
	live := filepath.Join(e.dir, nodeConfig)
	external := "# 本地修改\n" + oldNode
	if err := os.WriteFile(live, []byte(external), 0644); err != nil {
		t.Fatal(err)
	}
	e.restart = func(context.Context, bool) error {
		t.Fatal("旧草稿不能重启服务")
		return nil
	}
	if _, err := e.Publish(t.Context(), "session", token); !errors.Is(err, ErrRevision) {
		t.Fatalf("publish stale draft = %v", err)
	}
	expectConfig(t, live, external)
}

func TestConfigEditorRollsBackUnhealthyRestart(t *testing.T) {
	e := editorFixture(t)
	token := testDraft(t, e)
	live := filepath.Join(e.dir, nodeConfig)
	calls := 0
	e.restart = func(_ context.Context, recovering bool) error {
		calls++
		if calls == 1 {
			if recovering {
				t.Fatal("首次重启不应处于回退模式")
			}
			expectConfig(t, live, newNode)
			return errors.New("service unavailable")
		}
		if !recovering {
			t.Fatal("恢复上一版时应先停止服务")
		}
		expectConfig(t, live, oldNode)
		return nil
	}
	if _, err := e.Publish(t.Context(), "session", token); !errors.Is(err, ErrRestored) || calls != 2 {
		t.Fatalf("rollback = %v, restarts = %d", err, calls)
	}
}

func TestNodeConfigRejectsUnsupportedStatements(t *testing.T) {
	for _, line := range []string{
		"socket=udp:127.0.0.1:65536", "socket=udp:[invalid]:5060",
		"#!define SAMPLE", "include_file \"other.cfg\"", "log_level=3; loadmodule \"other.so\"",
	} {
		if err := checkNode(oldNode + line + "\n"); err == nil {
			t.Errorf("accepted unsupported line %q", line)
		}
	}
}
