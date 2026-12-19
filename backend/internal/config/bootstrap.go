package config

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

//go:embed openvos.example.toml
var example []byte

// LoadOrCreate 在首次启动时写入配置模板，等待用户填写后重新启动。
func LoadOrCreate(path string) (Config, error) {
	cfg, err := Load(path)
	if !errors.Is(err, os.ErrNotExist) {
		return cfg, err
	}

	// 只新建文件，避免覆盖同时启动的进程或用户刚写入的配置。
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return cfg, fmt.Errorf("无法创建配置文件，%w", err)
	}
	_, writeErr := file.Write(example)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return cfg, fmt.Errorf("写入配置模板 %q 失败，%w", path, err)
	}
	displayPath, err := filepath.Abs(path)
	if err != nil {
		displayPath = path
	}
	return cfg, fmt.Errorf("已生成配置文件 %q，请填写 [database] 的 password 后重新启动", displayPath)
}
