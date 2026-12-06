package api

import (
	_ "embed"
	"net/http"
)

//go:embed openapi.yaml
var specification []byte

func Serve(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	_, _ = w.Write(specification)
}
