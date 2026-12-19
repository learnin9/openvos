package webui

import "io/fs"

// 纯 API 开发和单元测试无需先构建前端。
var Files fs.FS
