package main

import (
	"github.com/dushparra/kpo-2026/hw4/internal/platform"
	"github.com/dushparra/kpo-2026/hw4/services/payments/internal/bootstrap"
)

func main() { platform.Main("payments", bootstrap.Run) }
