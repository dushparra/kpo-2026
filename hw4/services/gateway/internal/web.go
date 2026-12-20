package gateway

import (
	"embed"
	"net/http"
)

//go:embed web/index.html web/styles.css web/app.mjs
var webFiles embed.FS

func registerWeb(mux *http.ServeMux) {
	for _, asset := range []struct{ route, file, contentType string }{
		{"/{$}", "index.html", "text/html; charset=utf-8"},
		{"/assets/styles.css", "styles.css", "text/css; charset=utf-8"},
		{"/assets/app.mjs", "app.mjs", "text/javascript; charset=utf-8"},
	} {
		body, _ := webFiles.ReadFile("web/" + asset.file)
		mux.HandleFunc("GET "+asset.route, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", asset.contentType)
			w.Header().Set("Cache-Control", "no-cache")
			w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
			w.Write(body)
		})
	}
}
