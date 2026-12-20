package sngrep

import (
	"os"
	"os/exec"
	"syscall"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

func Available() bool {
	return trusted(executable) && trusted(limiter)
}

func trusted(path string) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 || info.Mode().Perm()&0001 == 0 {
		return false
	}
	return info.Sys().(*syscall.Stat_t).Uid == 0 && info.Mode()&(os.ModeSetuid|os.ModeSetgid) == 0
}

func launch(cmd *exec.Cmd) (*Terminal, error) {
	// s、t、T 在列表中会触发文件保存或列设置。只为流程图的同名快捷键
	// 添加独立绑定，配置随进程提供，不读取系统或用户的 sngreprc。
	fd, err := unix.MemfdCreate("sngrep-keys", unix.MFD_CLOEXEC)
	if err != nil {
		return nil, err
	}
	keys := os.NewFile(uintptr(fd), "sngrep-keys")
	defer keys.Close()
	if _, err := keys.WriteString("bind compress F11\nbind rawpreview F12\nbind resetrawpreview F13\n"); err != nil {
		return nil, err
	}
	cmd.ExtraFiles = []*os.File{keys}

	// Debian 的 nobody/nogroup，无附加组。仅给此子进程抓取报文所需的能力。
	cmd.SysProcAttr = &syscall.SysProcAttr{AmbientCaps: []uintptr{unix.CAP_NET_RAW}}
	if os.Geteuid() == 0 {
		cmd.SysProcAttr.Credential = &syscall.Credential{Uid: 65534, Gid: 65534}
	}
	file, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: 120, Rows: 32})
	if err != nil {
		return nil, err
	}
	return &Terminal{file: file, cmd: cmd}, nil
}
