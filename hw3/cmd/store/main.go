package main

import (
	"log"

	"github.com/dushparra/kpo-2026/hw3/internal/httpx"
	"github.com/dushparra/kpo-2026/hw3/internal/store"
)

func main() {
	handler, err := store.New(httpx.Env("DATA_DIR", "data/store"))
	if err != nil {
		log.Fatal(err)
	}
	if err := httpx.Run("store", handler); err != nil {
		log.Fatal(err)
	}
}
