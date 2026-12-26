package serviceconfig

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"openvos/internal/validation"
)

func NewOpenSIPSMemory(node *ConfigEditor) (*OpenSIPSMemoryEditor, error) {
	dir := filepath.Dir(opensipsDefaults)
	if err := checkDirectory(dir); err != nil {
		return nil, err
	}
	return &OpenSIPSMemoryEditor{
		file: &ConfigEditor{dir: dir, file: filepath.Base(opensipsDefaults), limit: 32 << 10, meta: configOwner},
		node: node, target: checkMemoryUnit,
	}, nil
}

func checkMemoryUnit(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, systemctl, "show",
		"--property=ExecStart", "--property=EnvironmentFiles", "--property=UnsetEnvironment", unit).Output()
	if err != nil {
		return validation.Error("无法确认 opensips.service 的启动参数，请检查 systemd 服务")
	}
	return validateMemoryUnit(string(output))
}

func validateMemoryUnit(output string) error {
	properties := make(map[string]string, 3)
	for line := range strings.SplitSeq(output, "\n") {
		key, value, ok := strings.Cut(line, "=")
		if ok {
			properties[key] = value
		}
	}
	// systemd 可逐行列出 EnvironmentFiles。最后加载本文件，两个参数才不会被后续文件覆盖。
	files := strings.Fields(properties["EnvironmentFiles"])
	if len(files) < 2 || files[len(files)-2] != opensipsDefaults {
		return validation.Error("opensips.service 须以 /etc/default/opensips 为最后加载的环境文件")
	}
	for _, env := range strings.Fields(properties["UnsetEnvironment"]) {
		name, _, _ := strings.Cut(strings.Trim(env, `"'`), "=")
		if name == "S_MEMORY" || name == "P_MEMORY" {
			return validation.Error("opensips.service 取消了启动内存环境变量，请检查服务配置")
		}
	}
	args := openSIPSExecArgs(properties["ExecStart"])
	for _, param := range []struct{ flag, name string }{{"-m", "S_MEMORY"}, {"-M", "P_MEMORY"}} {
		found := false
		for i, arg := range args {
			if !strings.HasPrefix(arg, param.flag) {
				continue
			}
			if found || arg != param.flag || i+1 >= len(args) ||
				(args[i+1] != "$"+param.name && args[i+1] != "${"+param.name+"}") {
				return validation.Error("opensips.service 的 " + param.flag + " 参数须由 " + param.name + " 提供")
			}
			found = true
		}
		if !found {
			return validation.Error("opensips.service 未使用 " + param.name + " 作为启动内存参数")
		}
	}
	return nil
}
