package serviceconfig

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const memoryDefaults = "# OpenSIPS startup options\r\nRUN_OPENSIPS=no\r\nUSER=opensips\r\n" +
	"GROUP=opensips\r\nP_MEMORY = \"4\" \r\n# shared memory\r\nS_MEMORY=64\r\nDUMP_CORE=no\r\nOPTIONS=\"\""

func TestOpenSIPSMemoryPreservesOtherSettings(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "opensips")
	if err := os.WriteFile(path, []byte(memoryDefaults), 0640); err != nil {
		t.Fatal(err)
	}
	node := &ConfigEditor{tested: &testedConfig{token: "existing"}}
	editor := &OpenSIPSMemoryEditor{
		file: &ConfigEditor{dir: dir, file: "opensips", limit: 32 << 10, meta: func(os.FileInfo) (int, bool) { return -1, true }},
		node: node, target: func(context.Context) error { return nil },
	}
	original, err := editor.Read()
	if err != nil || original.SharedMB != 64 || original.PackageMB != 4 || original.Revision == "" {
		t.Fatalf("读取启动内存参数失败，%+v，%v", original, err)
	}
	draft := OpenSIPSMemory{SharedMB: 256, PackageMB: 12, Revision: original.Revision}
	node.mu.Lock()
	_, err = editor.Save(t.Context(), draft)
	node.mu.Unlock()
	if !errors.Is(err, ErrConfigBusy) {
		t.Fatalf("节点配置发布期间应阻止保存，%v", err)
	}
	if _, err := editor.Save(t.Context(), OpenSIPSMemory{SharedMB: 0, PackageMB: 12, Revision: original.Revision}); err == nil {
		t.Fatal("内存值为零时应拒绝保存")
	}
	saved, err := editor.Save(t.Context(), draft)
	if err != nil || saved.Revision == original.Revision || saved.SharedMB != 256 || saved.PackageMB != 12 {
		t.Fatalf("保存启动内存参数失败，%+v，%v", saved, err)
	}
	want := strings.NewReplacer("S_MEMORY=64", "S_MEMORY=256", `P_MEMORY = "4"`, `P_MEMORY = "12"`).Replace(memoryDefaults)
	expectConfig(t, path, want)
	expectConfig(t, filepath.Join(dir, ".openvos-opensips.previous"), memoryDefaults)
	if node.tested != nil {
		t.Fatal("内存参数保存后应重新测试尚未发布的节点配置")
	}
	if _, err := editor.Save(t.Context(), draft); !errors.Is(err, ErrRevision) {
		t.Fatalf("旧版本应被拒绝，%v", err)
	}
	expectConfig(t, path, want)
}

func TestParseOpenSIPSMemoryFile(t *testing.T) {
	file, err := parseMemoryFile("OPTIONS='\nS_MEMORY=999\nP_MEMORY=999\n'\n" +
		"EXTRA=first\\\nS_MEMORY=111\nS_MEMORY=\"64\"\nP_MEMORY='004'\n")
	if err != nil || file.values.SharedMB != 64 || file.values.PackageMB != 4 {
		t.Fatalf("其他变量中的多行内容不得被识别成内存参数，%+v，%v", file.values, err)
	}
	for _, content := range []string{
		"S_MEMORY=64\n",
		"P_MEMORY=4\nS_MEMORY=64\nS_MEMORY=128\n",
		"P_MEMORY=0\nS_MEMORY=64\n",
		"P_MEMORY=4\nS_MEMORY=2147483648\n",
		"P_MEMORY=4\nS_MEMORY=64.5\n",
		"P_MEMORY=4\nS_MEMORY=64 # 共享内存\n",
	} {
		if _, err := parseMemoryFile(content); err == nil {
			t.Errorf("应拒绝不明确或格式无效的内存定义 %q", content)
		}
	}
}
