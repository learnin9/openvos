package serviceconfig

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"openvos/internal/validation"
)

const (
	configDir  = "/etc/opensips"
	binaryPath = "/usr/sbin/opensips"
	systemctl  = "/usr/bin/systemctl"
	unit       = "opensips.service"
)

var (
	versionLine = regexp.MustCompile(`(?m)^version: opensips (4\.[0-9]+\.[0-9]+)[^\r\n]*`)
	checkLine   = regexp.MustCompile(`(?im)\.openvos-node-[0-9]+\.cfg(?::|, line )([0-9]+)`)
)

func NewOpenSIPS(ready func(context.Context) bool) (*ConfigEditor, error) {
	if err := checkDirectory(configDir); err != nil {
		return nil, err
	}
	group, err := user.LookupGroup("opensips")
	if err != nil {
		return nil, errors.New("未找到 opensips 系统组")
	}
	gid, err := strconv.Atoi(group.Gid)
	if err != nil {
		return nil, errors.New("opensips 系统组无效")
	}
	return &ConfigEditor{dir: configDir, file: nodeConfig, limit: maxNodeSize, group: gid, meta: configOwner, validate: checkNode,
		check: checkConfig, target: checkUnit, restart: func(ctx context.Context, recovering bool) error {
			return restartUnit(ctx, unit, ready, recovering)
		}}, nil
}

func checkDirectory(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || os.Geteuid() != 0 {
		return fmt.Errorf("配置管理需要标准 Debian 部署和 root 运行身份，请检查 %s", dir)
	}
	if _, ok := configOwner(info); !ok {
		return fmt.Errorf("%s 须由 root 所有且仅 root 可写", dir)
	}
	return nil
}

func configOwner(info os.FileInfo) (int, bool) {
	stat := info.Sys().(*syscall.Stat_t)
	return int(stat.Gid), stat.Uid == 0 && info.Mode().Perm()&0022 == 0
}

func checkConfig(ctx context.Context, path string) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	version, err := exec.CommandContext(ctx, binaryPath, "-V").Output()
	if err != nil || !versionLine.Match(version) {
		return errors.New("配置测试需要 OpenSIPS 4.x，请检查目标节点的软件包")
	}
	cmd := exec.CommandContext(ctx, "/usr/sbin/runuser", "-u", "opensips", "--", binaryPath, "-C", "-f", path)
	cmd.Dir = configDir
	var output checkOutput
	cmd.Stdout, cmd.Stderr = &output, &output
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return errors.New("OpenSIPS 配置测试超时，请检查节点状态")
		}
		// 原始诊断可能回显数据库连接串，仅返回草稿行号。
		if match := checkLine.FindSubmatch(output.Bytes()); match != nil {
			return validation.Error(fmt.Sprintf("OpenSIPS 配置测试失败，请检查 node.cfg 第 %s 行", match[1]))
		}
		return validation.Error("OpenSIPS 未通过完整配置测试，请核对草稿及服务器上的模块和包含文件")
	}
	return nil
}

type checkOutput struct{ bytes.Buffer }

func (b *checkOutput) Write(p []byte) (int, error) {
	if remain := (32 << 10) - b.Len(); remain > 0 {
		_, _ = b.Buffer.Write(p[:min(remain, len(p))])
	}
	return len(p), nil
}

func checkUnit(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, systemctl, "show", "--property=ExecStart", "--value", unit).Output()
	if err != nil {
		return errors.New("无法读取 opensips.service 的启动配置")
	}
	fields := openSIPSExecArgs(string(output))
	if fields == nil {
		return errors.New("opensips.service 未使用受支持的 OpenSIPS 启动方式")
	}
	configArgs := 0
	for i := 1; i < len(fields); i++ {
		arg := fields[i]
		switch arg {
		case "$OPTIONS":
			if err := checkDefaultOptions(); err != nil {
				return err
			}
			continue
		case "$S_MEMORY", "$P_MEMORY":
			continue
		}
		if strings.ContainsAny(arg, "$\\\"'") ||
			(strings.HasPrefix(arg, "-f") && (arg != "-f" || i+1 >= len(fields) || fields[i+1] != configDir+"/"+entryConfig)) {
			return errors.New("opensips.service 须直接使用标准的 /etc/opensips/opensips.cfg 入口")
		}
		if arg == "-f" {
			configArgs++
		}
	}
	if configArgs != 1 {
		return errors.New("opensips.service 须显式指定一个 /etc/opensips/opensips.cfg 入口")
	}
	return nil
}

func openSIPSExecArgs(value string) []string {
	_, argv, found := strings.Cut(value, "argv[]=")
	args, _, terminated := strings.Cut(argv, " ;")
	fields := strings.Fields(args)
	if !found || !terminated || strings.Count(value, "argv[]=") != 1 || len(fields) == 0 || fields[0] != binaryPath {
		return nil
	}
	return fields
}

func checkDefaultOptions() error {
	data, err := os.ReadFile(opensipsDefaults)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return errors.New("无法读取 /etc/default/opensips 的启动参数")
	}
	for _, line := range strings.Split(string(data), "\n") {
		key, value, _ := strings.Cut(line, "=")
		if strings.TrimSpace(key) != "OPTIONS" {
			continue
		}
		switch strings.TrimSpace(value) {
		case "", "\"\"", "''":
		default:
			return errors.New("网页发布要求 /etc/default/opensips 的 OPTIONS 为空")
		}
	}
	return nil
}

func restartUnit(ctx context.Context, unit string, ready func(context.Context) bool, recovering bool) error {
	verb := "restart"
	if recovering {
		// 等待前一次重启的进程退出，避免 systemd 合并两次重启任务。
		if err := runUnit(ctx, unit, "stop"); err != nil {
			return err
		}
		verb = "start"
	}
	if err := runUnit(ctx, unit, verb); err != nil {
		return err
	}
	probe, stop := context.WithTimeout(ctx, 8*time.Second)
	defer stop()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		attempt, cancel := context.WithTimeout(probe, time.Second)
		ok := exec.CommandContext(attempt, systemctl, "--quiet", "is-active", unit).Run() == nil && ready(attempt)
		cancel()
		if ok {
			return nil
		}
		select {
		case <-probe.Done():
			return probe.Err()
		case <-ticker.C:
		}
	}
}

func runUnit(ctx context.Context, unit, verb string) error {
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, systemctl, verb, unit).Run()
}
