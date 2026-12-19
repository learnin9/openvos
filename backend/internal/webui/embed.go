//go:build web

package webui

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var assets embed.FS

func init() {
	var err error
	Files, err = fs.Sub(assets, "dist")
	if err != nil {
		panic(err)
	}
}
