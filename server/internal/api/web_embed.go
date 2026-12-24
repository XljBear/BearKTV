package api

import (
	"embed"
	"io/fs"
)

// webDist 由构建流程从 web/dist 同步而来，直接编译进 Go 二进制，
// 运行时无需挂载或拷贝任何前端静态文件。
//
//go:embed all:dist
var webDist embed.FS

// WebFS 返回内嵌的三端网页文件系统（根目录为 dist，包含 index.html / admin.html / tv.html / assets）
func WebFS() fs.FS {
	sub, err := fs.Sub(webDist, "dist")
	if err != nil {
		panic("embedded web dist invalid: " + err.Error())
	}
	return sub
}
