package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func localApplications(provider string) []string {
	names := []string{"Codex.app", "ChatGPT.app"}
	if provider == "antigravity" {
		names = []string{"Antigravity.app", "Antigravity IDE.app"}
	}
	home, _ := os.UserHomeDir()
	var paths []string
	for _, name := range names {
		paths = append(paths, filepath.Join("/Applications", name), filepath.Join(home, "Applications", name))
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		raw, _ := exec.CommandContext(ctx, "/usr/bin/mdfind", "kMDItemFSName == '"+name+"'").Output()
		cancel()
		for _, p := range strings.Split(string(raw), "\n") {
			if filepath.Base(p) == name {
				paths = append(paths, p)
			}
		}
	}
	return paths
}
