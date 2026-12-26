package main

import (
	"fmt"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/term"
)

const startupBanner = `░█▀█░█▀█░█▀▀░█▀█░█░█░█▀█░█▀▀
░█░█░█▀▀░█▀▀░█░█░▀▄▀░█░█░▀▀█
░▀▀▀░▀░░░▀▀▀░▀░▀░░▀░░▀▀▀░▀▀▀`

func showStartupBanner(out *os.File) {
	lines := strings.Split(startupBanner, "\n")
	width := utf8.RuneCountInString(lines[0])
	fd := out.Fd()
	cols, rows, err := term.GetSize(int(fd))
	// 部分中文终端将块字符显示为双列，折行后无法原位刷新。
	if err != nil || cols <= 2*width || rows <= len(lines) ||
		os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" || !supportsBannerANSI(fd) {
		fmt.Fprintln(out, startupBanner)
		return
	}

	ticker := time.NewTicker(18 * time.Millisecond)
	defer ticker.Stop()
	rewind := fmt.Sprintf("\x1b[%dA", len(lines))
	for step := 0; ; step++ {
		frame, done := bannerFrame(lines, step)
		if step > 0 {
			frame = rewind + frame
		}
		if _, err := out.WriteString(frame); err != nil || done {
			return
		}
		<-ticker.C
	}
}

func bannerFrame(lines []string, step int) (string, bool) {
	// 高光斜向扫过后停在青绿色。只在颜色切换处写入控制码。
	colors := [...]int{23, 30, 43, 122, 195, 158, 85, 43, 36}
	var frame strings.Builder
	done := true
	for row, line := range lines {
		frame.WriteByte('\r')
		last := -1
		column := 0
		for _, ch := range line {
			index := min(max(step-column-row, 0), len(colors)-1)
			if index < len(colors)-1 {
				done = false
			}
			if index != last {
				fmt.Fprintf(&frame, "\x1b[38;5;%dm", colors[index])
				last = index
			}
			frame.WriteRune(ch)
			column++
		}
		frame.WriteString("\x1b[0m\n")
	}
	return frame.String(), done
}
