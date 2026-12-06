package main

import (
	"log"

	"github.com/dushparra/kpo-2026/hw3/internal/gateway"
	"github.com/dushparra/kpo-2026/hw3/internal/httpx"
)

func main() {
	handler, err := gateway.New(
		httpx.Env("DATA_DIR", "data/gateway"),
		httpx.Env("STORE_URL", "http://localhost:8081"),
		httpx.Env("ANALYZE_URL", "http://localhost:8082"),
	)
	if err != nil {
		log.Fatal(err)
	}
	if err := httpx.Run("gateway", handler); err != nil {
		log.Fatal(err)
	}
}
