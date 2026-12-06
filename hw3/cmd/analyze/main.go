package main

import (
	"log"

	"github.com/dushparra/kpo-2026/hw3/internal/analyze"
	"github.com/dushparra/kpo-2026/hw3/internal/httpx"
)

func main() {
	handler, err := analyze.New(httpx.Env("DATA_DIR", "data/analyze"), httpx.Env("STORE_URL", "http://localhost:8081"))
	if err != nil {
		log.Fatal(err)
	}
	if err := httpx.Run("analyze", handler); err != nil {
		log.Fatal(err)
	}
}
