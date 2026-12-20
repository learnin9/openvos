package serviceconfig

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const stockMedia = `[rtpengine]
table = 0
interface = any
listen-ng = localhost:2223
listen-http = localhost:2225
listen-cli = localhost:2224
timeout = 60
silent-timeout = 3600
tos = 184
port-min = 30000
port-max = 40000
recording-dir = /var/spool/rtpengine
recording-method = proc

[rtpengine-testing]
table = -1
interface = 10.15.20.121
listen-ng = 2223
foreground = true
log-stderr = true
log-level = 7
`

func TestMediaConfigValidation(t *testing.T) {
	if err := checkMedia(stockMedia, "127.0.0.1:2223"); err != nil {
		t.Fatal(err)
	}
	if err := checkMedia(strings.Replace(stockMedia, "interface = any", "interface = private/127.0.0.1!203.0.113.10", 1), "127.0.0.1:2223"); err != nil {
		t.Fatal(err)
	}
	for name, draft := range map[string]string{
		"duplicate":         strings.Replace(stockMedia, "table = 0", "table = 0\ntable = -1", 1),
		"range":             strings.Replace(stockMedia, "port-min = 30000", "port-min = 50000", 1),
		"remote control":    strings.Replace(stockMedia, "localhost:2223", "203.0.113.10:2223", 1),
		"control port":      strings.Replace(stockMedia, "localhost:2223", "localhost:3333", 1),
		"unknown interface": strings.Replace(stockMedia, "interface = any", "interface = nonexistent-openvos-media-nic", 1),
		"unsupported key":   strings.Replace(stockMedia, "table = 0", "config-file = /other.conf", 1),
	} {
		t.Run(name, func(t *testing.T) {
			if err := checkMedia(draft, "127.0.0.1:2223"); err == nil {
				t.Fatal("invalid configuration passed")
			}
		})
	}
}

func TestMediaConfigUsesStandaloneDraft(t *testing.T) {
	e := &ConfigEditor{dir: t.TempDir(), file: mediaFile, group: -1, limit: MaxMediaSize,
		meta: func(os.FileInfo) (int, bool) { return -1, true }, target: func(context.Context) error { return nil },
		validate: func(content string) error { return checkMedia(content, "127.0.0.1:2223") }}
	live := filepath.Join(e.dir, mediaFile)
	if err := os.WriteFile(live, []byte(stockMedia), 0644); err != nil {
		t.Fatal(err)
	}
	draft := strings.Replace(stockMedia, "port-max = 40000", "port-max = 41000", 1)
	e.check = func(_ context.Context, staged string) error {
		expectConfig(t, staged, draft)
		expectConfig(t, live, stockMedia)
		return nil
	}
	e.restart = func(context.Context, bool) error {
		expectConfig(t, live, draft)
		return nil
	}
	config, err := e.Read()
	if err != nil {
		t.Fatal(err)
	}
	token, err := e.Test(t.Context(), "session", File{Content: draft, Revision: config.Revision})
	if err != nil {
		t.Fatal(err)
	}
	expectConfig(t, live, stockMedia)
	result, err := e.Publish(t.Context(), "session", token)
	if err != nil || result.Content != draft {
		t.Fatalf("publish result = %+v, err = %v", result, err)
	}
	expectConfig(t, filepath.Join(e.dir, e.backupName()), stockMedia)
}
