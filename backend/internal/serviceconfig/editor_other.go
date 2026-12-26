//go:build !linux

package serviceconfig

import (
	"context"
	"errors"
)

func NewOpenSIPS(func(context.Context) bool) (*ConfigEditor, error) {
	return nil, errors.New("OpenSIPS 配置管理仅在 Debian 节点上可用")
}

func NewOpenSIPSMemory(*ConfigEditor) (*OpenSIPSMemoryEditor, error) {
	return nil, errors.New("OpenSIPS 启动内存设置仅在 Debian 节点上可用")
}

func NewRTPengine(func(context.Context) bool, string) (*ConfigEditor, error) {
	return nil, errors.New("RTPengine 配置管理仅在 Debian 节点上可用")
}
