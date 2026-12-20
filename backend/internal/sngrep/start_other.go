//go:build !linux

package sngrep

import (
	"errors"
	"os/exec"
)

func Available() bool { return false }

func launch(*exec.Cmd) (*Terminal, error) {
	return nil, errors.New("信令终端仅支持 Linux")
}
