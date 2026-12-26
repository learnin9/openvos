//go:build !windows

package main

import "os"

func supportsBannerANSI(_ uintptr) bool {
	term := os.Getenv("TERM")
	return term != "" && term != "unknown"
}
