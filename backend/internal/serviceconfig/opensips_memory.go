package serviceconfig

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"openvos/internal/validation"
)

const opensipsDefaults = "/etc/default/opensips"

type OpenSIPSMemory struct {
	SharedMB  int    `json:"sharedMB"`
	PackageMB int    `json:"packageMB"`
	Revision  string `json:"revision"`
}

type OpenSIPSMemoryEditor struct {
	file   *ConfigEditor
	node   *ConfigEditor
	target func(context.Context) error
}

func (e *OpenSIPSMemoryEditor) Read() (OpenSIPSMemory, error) {
	_, _, memory, err := e.read()
	return memory.values, err
}

func (e *OpenSIPSMemoryEditor) Save(ctx context.Context, draft OpenSIPSMemory) (OpenSIPSMemory, error) {
	if draft.SharedMB < 1 || draft.PackageMB < 1 || draft.SharedMB > math.MaxInt32 || draft.PackageMB > math.MaxInt32 {
		return OpenSIPSMemory{}, validation.Error("共享内存和每进程私有内存都须为 1 至 2147483647 MiB 的整数")
	}
	// 与 node.cfg 的发布共用锁，避免另一次操作正在重启时写入启动参数。
	if !e.node.mu.TryLock() {
		return OpenSIPSMemory{}, ErrConfigBusy
	}
	defer e.node.mu.Unlock()
	if err := e.target(ctx); err != nil {
		return OpenSIPSMemory{}, err
	}
	content, info, memory, err := e.read()
	if err != nil {
		return OpenSIPSMemory{}, err
	}
	if memory.values.Revision != draft.Revision {
		return OpenSIPSMemory{}, ErrRevision
	}
	if memory.values == draft {
		return memory.values, nil
	}
	updated := memory.replace(content, draft)
	if err := ctx.Err(); err != nil {
		return OpenSIPSMemory{}, err
	}
	if err := e.file.backup(content); err != nil {
		return OpenSIPSMemory{}, err
	}
	latest, latestInfo, err := e.file.load(e.file.file, e.file.limit)
	if err != nil {
		return OpenSIPSMemory{}, err
	}
	if string(latest) != content || info.Mode() != latestInfo.Mode() {
		return OpenSIPSMemory{}, ErrRevision
	}
	if err := e.file.replace(updated, latestInfo); err != nil {
		return OpenSIPSMemory{}, err
	}
	e.node.tested = nil
	draft.Revision = memoryRevision(updated)
	return draft, nil
}

func (e *OpenSIPSMemoryEditor) read() (string, fs.FileInfo, memoryFile, error) {
	data, info, err := e.file.load(e.file.file, e.file.limit)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil, memoryFile{}, validation.Error("未找到 /etc/default/opensips，请检查 OpenSIPS 软件包配置")
	}
	if err != nil {
		return "", nil, memoryFile{}, err
	}
	text := string(data)
	memory, err := parseMemoryFile(text)
	return text, info, memory, err
}

type memoryField struct{ start, end, value int }

type memoryFile struct {
	shared, pkg memoryField
	values      OpenSIPSMemory
}

var memoryValue = regexp.MustCompile(`^[\t ]*(?:([0-9]+)|"([0-9]+)"|'([0-9]+)')[\t ]*\r?$`)

func parseMemoryFile(content string) (memoryFile, error) {
	var result memoryFile
	for offset := 0; offset < len(content); {
		line, _, _ := strings.Cut(content[offset:], "\n")
		rawKey, _, assignment := strings.Cut(line, "=")
		key := strings.TrimSpace(rawKey)
		if !assignment || strings.HasPrefix(key, "#") || strings.HasPrefix(key, ";") {
			offset += len(line) + 1
			continue
		}
		start := offset + len(rawKey) + 1
		end := start + environmentValueLength(content[start:])
		var field *memoryField
		switch key {
		case "S_MEMORY":
			field = &result.shared
		case "P_MEMORY":
			field = &result.pkg
		}
		if field != nil {
			if field.end != 0 {
				return memoryFile{}, validation.Error(key + " 有重复定义，请先在服务器上合并为一项")
			}
			match := memoryValue.FindStringSubmatchIndex(strings.TrimSuffix(content[start:end], "\n"))
			if match == nil {
				return memoryFile{}, validation.Error(key + " 须在 /etc/default/opensips 中配置为单行正整数")
			}
			for i := 2; i < len(match); i += 2 {
				if match[i] < 0 {
					continue
				}
				from, to := start+match[i], start+match[i+1]
				value, err := strconv.ParseUint(content[from:to], 10, 31)
				if err != nil || value == 0 {
					return memoryFile{}, validation.Error(key + " 超出可编辑的正整数范围")
				}
				*field = memoryField{start: from, end: to, value: int(value)}
				break
			}
		}
		offset = end
	}
	if result.shared.end == 0 || result.pkg.end == 0 {
		return memoryFile{}, validation.Error("/etc/default/opensips 须各有一项 S_MEMORY 和 P_MEMORY")
	}
	result.values = OpenSIPSMemory{SharedMB: result.shared.value, PackageMB: result.pkg.value, Revision: memoryRevision(content)}
	return result, nil
}

// 跳过 EnvironmentFile 中的多行引号和续行，避免把其他变量值里的文字识别成独立赋值。
func environmentValueLength(value string) int {
	start := len(value) - len(strings.TrimLeft(value, " \t"))
	var quote byte
	if start < len(value) && (value[start] == '"' || value[start] == '\'') {
		quote = value[start]
		start++
	}
	for i := start; i < len(value); i++ {
		switch {
		case value[i] == '\\' && quote != '\'':
			i++
			if i+1 < len(value) && value[i] == '\r' && value[i+1] == '\n' {
				i++
			}
		case quote != 0 && value[i] == quote:
			quote = 0
		case quote == 0 && value[i] == '\n':
			return i + 1
		}
	}
	return len(value)
}

func memoryRevision(content string) string {
	hash := sha256.Sum256([]byte(content))
	return hex.EncodeToString(hash[:])
}

func (m memoryFile) replace(content string, draft OpenSIPSMemory) string {
	type change struct {
		memoryField
		next int
	}
	updates := []change{{m.shared, draft.SharedMB}, {m.pkg, draft.PackageMB}}
	// 从文件后向前替换，保持较早字段的字节位置不变。
	slices.SortFunc(updates, func(a, b change) int { return b.start - a.start })
	for _, update := range updates {
		if update.value != update.next {
			content = content[:update.start] + strconv.Itoa(update.next) + content[update.end:]
		}
	}
	return content
}
