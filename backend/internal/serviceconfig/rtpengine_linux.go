package serviceconfig

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/user"
	"regexp"
	"strconv"
	"strings"
	"time"

	"openvos/internal/validation"
)

const (
	mediaDir  = "/etc/rtpengine"
	mediaBin  = "/usr/bin/rtpengine"
	mediaUnit = "rtpengine-daemon.service"
)

var mediaVersion = regexp.MustCompile(`(?m)^Version: 12\.5\.`)

func NewRTPengine(ready func(context.Context) bool, control string) (*ConfigEditor, error) {
	if err := checkDirectory(mediaDir); err != nil {
		return nil, err
	}
	group, err := user.LookupGroup("rtpengine")
	if err != nil {
		return nil, errors.New("未找到 rtpengine 系统组")
	}
	gid, err := strconv.Atoi(group.Gid)
	if err != nil {
		return nil, errors.New("rtpengine 系统组无效")
	}
	return &ConfigEditor{
		dir: mediaDir, file: mediaFile, limit: MaxMediaSize, group: gid, meta: configOwner,
		validate: func(content string) error { return checkMedia(content, "") },
		check:    func(ctx context.Context, path string) error { return checkMediaDraft(ctx, path, control) },
		target:   checkMediaUnit, restart: func(ctx context.Context, recovering bool) error {
			return restartUnit(ctx, mediaUnit, ready, recovering)
		},
	}, nil
}

func checkMediaDraft(ctx context.Context, path, control string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := checkMedia(string(data), control); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	// Debian 13 的 12.5 在读取配置并解析参数后处理 --version。
	cmd := exec.CommandContext(ctx, "/usr/sbin/runuser", "-u", "rtpengine", "--",
		mediaBin, "--config-file", path, "--config-section", "rtpengine", "--version")
	cmd.Dir = mediaDir
	cmd.WaitDelay = time.Second
	var output checkOutput
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return errors.New("RTPengine 配置测试超时，请检查节点状态")
		}
		return validation.Error("RTPengine 未通过配置解析，请核对草稿和 Debian 13 软件包")
	}
	if !mediaVersion.Match(output.Bytes()) {
		return errors.New("配置测试需要 Debian 13 的 RTPengine 12.5 软件包")
	}
	return nil
}

func checkMediaUnit(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, systemctl, "show", "--property=ExecStart", "--value", mediaUnit).Output()
	if err != nil {
		return errors.New("无法读取 rtpengine-daemon.service 的启动配置")
	}
	_, argv, found := strings.Cut(string(output), "argv[]=")
	args, _, terminated := strings.Cut(argv, " ;")
	fields := strings.Fields(args)
	if !found || !terminated || strings.Count(string(output), "argv[]=") != 1 || len(fields) == 0 || fields[0] != mediaBin {
		return errors.New("rtpengine-daemon.service 未使用受支持的启动方式")
	}
	path := mediaDir + "/" + mediaFile
	configArgs := 0
	for i := 1; i < len(fields); i++ {
		switch arg := fields[i]; {
		case arg == "--config-file" && i+1 < len(fields) && fields[i+1] == path, arg == "--config-file="+path:
			configArgs++
		case strings.HasPrefix(arg, "--config"), strings.ContainsAny(arg, "$\\\"'"):
			return errors.New("rtpengine-daemon.service 须使用标准的配置文件和配置段")
		}
	}
	if configArgs != 1 {
		return errors.New("rtpengine-daemon.service 须使用 /etc/rtpengine/rtpengine.conf")
	}
	return nil
}
