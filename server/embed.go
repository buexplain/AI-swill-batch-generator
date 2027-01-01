// Package main — 前端静态资源嵌入与 SPA 托管。
// webdist 由 `npm run build:embed`（web 目录）从 web/dist 拷贝而来，已加入 .gitignore。
package main

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

//go:embed all:webdist
var webDist embed.FS

// newRootHandler 组合最终 HTTP 处理器：
//   - "/" 与 "/assets/*" 由嵌入的前端产物托管（HashRouter 只需 index.html）；
//   - 其余路径全部交给 zchttp 引擎（业务 API / WS / OpenAPI / 导出下载）。
func newRootHandler(api http.Handler) http.Handler {
	sub, err := fs.Sub(webDist, "webdist")
	if err != nil {
		panic(err) // 编译期嵌入的目录，运行期不可能失败
	}
	files := http.FileServerFS(sub)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if p == "/" || p == "/index.html" {
			data, err := fs.ReadFile(sub, "index.html")
			if err != nil {
				http.Error(w, "前端产物缺失：请先执行 web 目录下的 npm run build:embed", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(data)
			return
		}
		if strings.HasPrefix(p, "/assets/") {
			files.ServeHTTP(w, r)
			return
		}
		api.ServeHTTP(w, r)
	})
}
