package sngrep

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"

	"github.com/creack/pty"
)

const executable = "/usr/bin/sngrep"
const limiter = "/usr/bin/prlimit"

type Terminal struct {
	file *os.File
	cmd  *exec.Cmd
}

func Start(ctx context.Context, target Target) (*Terminal, error) {
	// sngrep 把第一个位置参数当作内容匹配式，第二个参数才是 BPF。
	if target.filter == "" || len(target.filter) > 480 || !Available() {
		return nil, errors.New("sngrep 不可用或缺少对端")
	}
	// 先在已降权的进程中设硬上限，再由 prlimit 原地执行固定程序，不启动 shell。
	cmd := exec.CommandContext(ctx, limiter, "--as=268435456", "--fsize=0", "--core=0", "--",
		executable, "-F", "-f", "/proc/self/fd/3", "-d", "any", "-l", "200", "-R", "--", ".", target.filter)
	cmd.Dir = "/"
	cmd.Env = []string{"TERM=xterm-256color", "LANG=C.UTF-8", "HOME=/nonexistent", "TZ=Asia/Shanghai", "ESCDELAY=50"}
	return launch(cmd)
}

func (t *Terminal) Read(data []byte) (int, error) { return t.file.Read(data) }

func (t *Terminal) Wait() error { return t.cmd.Wait() }

func (t *Terminal) Close() {
	_ = t.file.Close()
	if t.cmd.ProcessState == nil {
		_ = t.cmd.Process.Kill()
		_ = t.cmd.Wait()
	}
}

func (t *Terminal) Resize(cols, rows uint16) error {
	if cols < 80 || cols > 240 || rows < 24 || rows > 80 {
		return errors.New("终端尺寸超出范围")
	}
	return pty.Setsize(t.file, &pty.Winsize{Cols: cols, Rows: rows})
}

// 只转译单个按键。F2、F8 在列表中会打开保存或设置，映射到流程图的等效查看键。
var keyCodes = map[string]string{
	"ArrowUp": "\x1bOA", "ArrowDown": "\x1bOB", "ArrowLeft": "\x1bOD", "ArrowRight": "\x1bOC",
	"Home": "\x1bOH", "End": "\x1bOF", "PageUp": "\x1b[5~", "PageDown": "\x1b[6~",
	"Enter": "\r", "Escape": "\x1b", "Tab": "\t", "Backspace": "\x7f", "Delete": "\x1b[3~",
	"F1": "\x1bOP", "F2": "d", "F3": "\x1bOR", "F4": "\x1bOS", "F5": "\x1b[15~",
	"F6": "\x1b[17~", "F7": "\x1b[18~", "F8": "C", "F9": "\x1b[20~",
	"s": "\x1b[23~", "t": "\x1b[24~", "T": "\x1b[1;2P",
	"Ctrl+a": "\x01", "Ctrl+b": "\x02", "Ctrl+d": "\x04", "Ctrl+e": "\x05", "Ctrl+f": "\x06",
	"Ctrl+l": "\x0c", "Ctrl+u": "\x15", "Ctrl+w": "\x17",
}

func keyCode(key string) string {
	if len(key) == 1 && strings.Contains(" 0123456789./:+-@_?<>abcdefghijklmnpqruvwxyzACDFHKMQR", key) {
		return key
	}
	return keyCodes[key]
}

func (t *Terminal) Key(key string) error {
	code := keyCode(key)
	if code == "" {
		return errors.New("未允许的终端按键")
	}
	_, err := t.file.WriteString(code)
	return err
}
