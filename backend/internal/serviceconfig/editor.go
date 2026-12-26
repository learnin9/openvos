package serviceconfig

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"openvos/internal/validation"
)

const (
	nodeConfig  = "node.cfg"
	entryConfig = "opensips.cfg"
	maxNodeSize = 4 << 10
)

var (
	ErrConfigBusy = errors.New("正在测试或发布配置，请稍后再试")
	ErrRevision   = errors.New("服务器上的配置已改变，请重新加载后再编辑")
	ErrTestNeeded = errors.New("请重新测试当前草稿，再确认应用并重启")
	ErrRestored   = errors.New("新配置启动失败，已恢复上一版配置，服务已通过健康检查")
	ErrRestore    = errors.New("新配置启动失败，已恢复上一版文件，但服务尚未通过健康检查")
	ErrRecovery   = errors.New("新配置启动失败，未能自动恢复文件，请检查服务状态和上一版备份")

	nodeInclude = regexp.MustCompile(`(?m)^[\t ]*include_file[\t ]+"(?:/etc/opensips/)?node\.cfg"[\t ]*(?:#[^\r\n]*)?\r?$`)
	socketValue = regexp.MustCompile(`^(?:udp|tcp):(?:\[[0-9A-Fa-f:.]+\]|[A-Za-z0-9][A-Za-z0-9.-]*):[0-9]+(?:[\t ]+as[\t ]+(?:\[[0-9A-Fa-f:.]+\]|[A-Za-z0-9][A-Za-z0-9.-]*):[0-9]+)?$`)
	logName     = regexp.MustCompile(`^"[a-zA-Z0-9_.-]{1,48}"$`)
)

type ConfigEditor struct {
	dir      string
	file     string
	limit    int64
	group    int
	meta     func(os.FileInfo) (int, bool)
	validate func(string) error
	check    func(context.Context, string) error
	target   func(context.Context) error
	restart  func(context.Context, bool) error

	mu     sync.Mutex
	tested *testedConfig
}

type File struct {
	Content  string `json:"content"`
	Revision string `json:"revision"`
}

type testedConfig struct {
	token, session, content, revision string
	expires                           time.Time
}

func (e *ConfigEditor) Read() (File, error) {
	data, _, err := e.load(e.file, e.limit)
	if err != nil {
		return File{}, err
	}
	if err := e.validate(string(data)); err != nil {
		return File{}, fmt.Errorf("现有 %s 超出网页编辑范围，%w", e.file, err)
	}
	hash := sha256.New()
	hash.Write(data)
	hash.Write([]byte{0})
	if e.file == nodeConfig {
		entry, err := e.loadEntry()
		if err != nil {
			return File{}, err
		}
		hash.Write(entry)
	}
	return File{Content: string(data), Revision: hex.EncodeToString(hash.Sum(nil))}, nil
}

func (e *ConfigEditor) Test(ctx context.Context, session string, draft File) (string, error) {
	if !e.mu.TryLock() {
		return "", ErrConfigBusy
	}
	defer e.mu.Unlock()
	if err := e.validate(draft.Content); err != nil {
		return "", err
	}
	current, err := e.Read()
	if err != nil {
		return "", err
	}
	if current.Revision != draft.Revision {
		return "", ErrRevision
	}
	if err := e.checkDraft(ctx, draft.Content); err != nil {
		return "", err
	}
	token := rand.Text()
	e.tested = &testedConfig{token: token, session: session, content: draft.Content,
		revision: current.Revision, expires: time.Now().Add(15 * time.Minute)}
	return token, nil
}

func (e *ConfigEditor) Publish(ctx context.Context, session, token string) (File, error) {
	if !e.mu.TryLock() {
		return File{}, ErrConfigBusy
	}
	defer e.mu.Unlock()
	tested := e.tested
	if tested == nil || tested.session != session || tested.token != token || time.Now().After(tested.expires) {
		return File{}, ErrTestNeeded
	}
	e.tested = nil
	current, err := e.Read()
	if err != nil {
		return File{}, err
	}
	if current.Revision != tested.revision {
		return File{}, ErrRevision
	}
	if current.Content == tested.content {
		return File{}, validation.Error("草稿与当前配置相同")
	}
	if err := e.target(ctx); err != nil {
		return File{}, err
	}
	if err := e.checkDraft(ctx, tested.content); err != nil {
		return File{}, err
	}
	if err := ctx.Err(); err != nil {
		return File{}, err
	}
	latest, err := e.Read()
	if err != nil {
		return File{}, err
	}
	if latest.Revision != current.Revision {
		return File{}, ErrRevision
	}
	_, mode, err := e.load(e.file, e.limit)
	if err != nil {
		return File{}, err
	}
	if err := e.backup(current.Content); err != nil {
		return File{}, err
	}
	if err := e.replace(tested.content, mode); err != nil {
		return File{}, err
	}
	// 浏览器断开后仍需完成重启、健康检查和必要的回退。
	ctx = context.WithoutCancel(ctx)
	if e.restart(ctx, false) == nil {
		return e.Read()
	}
	data, _, err := e.load(e.file, e.limit)
	if err != nil || string(data) != tested.content || e.replace(current.Content, mode) != nil {
		return File{}, ErrRecovery
	}
	if e.restart(ctx, true) != nil {
		return File{}, ErrRestore
	}
	return File{}, ErrRestored
}

func (e *ConfigEditor) backupName() string {
	return ".openvos-" + e.file + ".previous"
}

func (e *ConfigEditor) backup(content string) error {
	path, err := e.saveTemp("backup", content, 0600, -1)
	if err != nil {
		return err
	}
	defer os.Remove(path)
	return os.Rename(path, filepath.Join(e.dir, e.backupName()))
}

func (e *ConfigEditor) loadEntry() ([]byte, error) {
	entry, _, err := e.load(entryConfig, 64<<10)
	if err != nil {
		return nil, err
	}
	if len(nodeInclude.FindAllIndex(entry, 2)) != 1 {
		return nil, errors.New("OpenSIPS 入口须直接包含一个 node.cfg")
	}
	return entry, nil
}

func (e *ConfigEditor) checkDraft(ctx context.Context, content string) error {
	node, err := e.saveTemp("node", content, 0640, e.group)
	if err != nil {
		return err
	}
	defer os.Remove(node)
	if e.file != nodeConfig {
		return e.check(ctx, node)
	}
	entry, err := e.loadEntry()
	if err != nil {
		return err
	}
	match := nodeInclude.FindIndex(entry)
	staged := string(entry[:match[0]]) + `include_file "` + filepath.Base(node) + `"` + string(entry[match[1]:])
	path, err := e.saveTemp("entry", staged, 0640, e.group)
	if err != nil {
		return err
	}
	defer os.Remove(path)
	return e.check(ctx, path)
}

func (e *ConfigEditor) load(name string, limit int64) ([]byte, os.FileInfo, error) {
	path := filepath.Join(e.dir, name)
	info, err := os.Lstat(path)
	if err != nil {
		return nil, nil, err
	}
	if _, ok := e.meta(info); !ok || !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("%s 须为 root 所有且仅 root 可写的普通文件", name)
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, nil, ErrRevision
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err == nil && int64(len(data)) > limit {
		return nil, nil, fmt.Errorf("%s 超出网页编辑支持的大小", name)
	}
	return data, info, err
}

func (e *ConfigEditor) saveTemp(kind, content string, mode os.FileMode, gid int) (string, error) {
	file, err := os.CreateTemp(e.dir, ".openvos-"+kind+"-*.cfg")
	if err != nil {
		return "", err
	}
	path := file.Name()
	if _, err = io.Copy(file, strings.NewReader(content)); err == nil && gid != -1 {
		err = file.Chown(-1, gid)
	}
	if err == nil {
		err = file.Chmod(mode)
	}
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(path)
	}
	return path, err
}

func (e *ConfigEditor) replace(content string, info os.FileInfo) error {
	gid, _ := e.meta(info)
	path, err := e.saveTemp("publish", content, info.Mode().Perm(), gid)
	if err != nil {
		return err
	}
	defer os.Remove(path)
	return os.Rename(path, filepath.Join(e.dir, e.file))
}

func checkNode(content string) error {
	if len(content) > maxNodeSize || !utf8.ValidString(content) {
		return validation.Error("配置须为不超过 4 KiB 的 UTF-8 文本")
	}
	hasSocket := false
	for i, line := range strings.Split(content, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if strings.ContainsFunc(line, func(r rune) bool { return r != '\t' && (unicode.IsControl(r) || unicode.In(r, unicode.Cf)) }) || strings.ContainsRune(line, '\\') {
			return validation.Error(fmt.Sprintf("第 %d 行含有不支持的字符", i+1))
		}
		line = strings.Trim(line, " \t")
		value, comment, hasComment := strings.Cut(line, "#")
		if hasComment && strings.HasPrefix(comment, "!") {
			return validation.Error(fmt.Sprintf("第 %d 行不能包含预处理指令", i+1))
		}
		if strings.TrimSpace(value) == "" {
			continue
		}
		key, value, _ := strings.Cut(value, "=")
		key, value = strings.Trim(key, " \t"), strings.Trim(value, " \t")
		if !nodeValueAllowed(key, value) {
			return validation.Error(fmt.Sprintf("第 %d 行的配置项或值超出网页编辑范围", i+1))
		}
		hasSocket = hasSocket || key == "socket"
	}
	if !hasSocket {
		return validation.Error("至少需要一条 UDP 或 TCP 的 socket 监听配置")
	}
	return nil
}

func nodeValueAllowed(key, value string) bool {
	switch key {
	case "socket":
		if !socketValue.MatchString(value) {
			return false
		}
		fields := strings.Fields(value)
		for i := 0; i < len(fields); i += 2 {
			address := fields[i]
			if i == 0 {
				_, address, _ = strings.Cut(address, ":")
			}
			host, port, _ := strings.Cut(address, "]:")
			if host != address {
				if addr, err := netip.ParseAddr(strings.TrimPrefix(host, "[")); err != nil || !addr.Is6() {
					return false
				}
			} else {
				_, port, _ = strings.Cut(address, ":")
			}
			n, err := strconv.ParseUint(port, 10, 16)
			if err != nil || n == 0 {
				return false
			}
		}
		return true
	case "log_level", "xlog_level":
		n, err := strconv.ParseInt(value, 10, 8)
		return err == nil && n >= -3 && n <= 4
	case "udp_workers", "tcp_workers":
		n, err := strconv.ParseUint(value, 10, 8)
		return err == nil && n >= 1 && n <= 64
	case "syslog_enabled", "stderror_enabled":
		return value == "yes" || value == "no"
	case "syslog_facility":
		return len(value) == len("LOG_LOCAL0") && strings.HasPrefix(value, "LOG_LOCAL") && value[len(value)-1] >= '0' && value[len(value)-1] <= '7'
	case "syslog_name":
		return logName.MatchString(value)
	case "mpath":
		return value == `"/usr/lib/x86_64-linux-gnu/opensips/modules/"`
	}
	return false
}
