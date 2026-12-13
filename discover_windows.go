package main

import (
	"golang.org/x/sys/windows/registry"
	"os"
	"path/filepath"
)

func localApplications(provider string) []string {
	names := []string{"Codex", "ChatGPT"}
	if provider == "antigravity" {
		names = []string{"Antigravity", "Antigravity IDE"}
	}
	var paths []string
	for _, name := range names {
		for _, root := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
			key, err := registry.OpenKey(root, "Software\\Microsoft\\Windows\\CurrentVersion\\App Paths\\"+name+".exe", registry.QUERY_VALUE)
			if err != nil {
				continue
			}
			path, _, _ := key.GetStringValue("")
			key.Close()
			paths = append(paths, path)
		}
		for _, base := range []string{os.Getenv("ProgramFiles"), filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs")} {
			paths = append(paths, filepath.Join(base, name, name+".exe"))
		}
	}
	return paths
}
