package main

import (
	"github.com/dushparra/kpo-2026/hw4/internal/platform"
	gateway "github.com/dushparra/kpo-2026/hw4/services/gateway/internal"
)

func main() { platform.Main("gateway", gateway.Run) }
