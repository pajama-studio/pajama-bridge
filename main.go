package main

import (
	_ "embed"
	"os"

	"github.com/pajama-studio/pajama-bridge/internal/bridge"
)

//go:embed PROMPT.md
var agentGuide string

func main() {
	os.Exit(bridge.Run(os.Args[1:], agentGuide))
}
