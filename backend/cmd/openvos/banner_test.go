package main

import (
	"io"
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestStartupBannerRedirected(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	showStartupBanner(w)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != startupBanner+"\n" {
		t.Fatalf("重定向时应仅打印一次静态字符画，实际为 %q", got)
	}
}

func TestStartupBannerFrames(t *testing.T) {
	lines := strings.Split(startupBanner, "\n")
	color := regexp.MustCompile(`\x1b\[[0-9;]+m`)
	var first string
	for step := 0; step < 60; step++ {
		frame, done := bannerFrame(lines, step)
		plain := strings.ReplaceAll(color.ReplaceAllString(frame, ""), "\r", "")
		if plain != startupBanner+"\n" || strings.Count(frame, "\x1b[0m\n") != len(lines) {
			t.Fatalf("第 %d 帧字符画或颜色复位异常，实际为 %q", step, frame)
		}
		if step == 0 {
			first = frame
		}
		if done {
			if frame == first || strings.Count(frame, "\x1b[38;5;") != len(lines) {
				t.Fatal("扫亮后应停留在统一的终态颜色")
			}
			return
		}
	}
	t.Fatal("动画未按预期结束")
}
