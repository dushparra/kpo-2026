package main

import (
	"github.com/dushparra/kpo-2026/hw4/internal/platform"
	"github.com/dushparra/kpo-2026/hw4/services/orders/internal/bootstrap"
)

func main() { platform.Main("orders", bootstrap.Run) }
