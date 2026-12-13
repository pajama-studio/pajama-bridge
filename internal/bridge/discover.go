package bridge

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

type installation struct {
	Running  []string `json:"running_apps"`
	Provider string   `json:"provider"`
	CLIs     []string `json:"cli_paths"`
	Sidecars []string `json:"sidecar_paths,omitempty"`
	Apps     []string `json:"app_paths"`
}

func discover(provider, cli, app string) (installation, error) {
	out := installation{Running: []string{}, Provider: provider, CLIs: []string{}, Apps: []string{}}
	tool := "codex"
	if provider == "antigravity" {
		tool = "agy"
	} else if provider != "codex" {
		return out, code("invalid_provider")
	}
	if runtime.GOOS == "windows" {
		tool += ".exe"
	}
	add := func(list *[]string, path string, dir bool) {
		if path == "" {
			return
		}
		p, e := canonical(path)
		if e != nil || slices.Contains(*list, p) {
			return
		}
		st, e := os.Stat(p)
		if e != nil || st.IsDir() != dir {
			return
		}
		if !dir && (!st.Mode().IsRegular() || (runtime.GOOS != "windows" && st.Mode()&0111 == 0)) {
			return
		}
		if list == &out.CLIs && !strings.EqualFold(filepath.Base(p), tool) {
			return
		}
		*list = append(*list, p)
	}
	apps := localApplications(provider)
	if app != "" {
		apps = []string{app}
	}
	for _, p := range apps {
		if runtime.GOOS == "darwin" && filepath.Ext(p) != ".app" {
			continue
		}
		if runtime.GOOS == "windows" && !strings.EqualFold(filepath.Ext(p), ".exe") {
			continue
		}
		add(&out.Apps, p, runtime.GOOS == "darwin")
	}
	for _, path := range out.Apps {
		if yes, _ := appRunning(path); yes {
			out.Running = append(out.Running, path)
		}
	}
	if app != "" && len(out.Apps) != 1 {
		return out, code("invalid_app")
	}
	if provider == "antigravity" {
		home, _ := os.UserHomeDir()
		api, _ := exec.LookPath("agentapi")
		for _, path := range []string{api, filepath.Join(home, ".gemini", "antigravity", "bin", "agentapi"), filepath.Join(home, ".gemini", "antigravity", "bin", "agentapi.exe"), filepath.Join(home, ".gemini", "antigravity", "bin", "agentapi.bat")} {
			if p, e := apiPath(path); e == nil && !slices.Contains(out.Sidecars, p) {
				out.Sidecars = append(out.Sidecars, p)
			}
		}
	}
	if cli != "" {
		add(&out.CLIs, cli, false)
		if len(out.CLIs) != 1 {
			return out, code("invalid_cli")
		}
		return out, nil
	}
	path, _ := exec.LookPath(tool)
	home, _ := os.UserHomeDir()
	for _, p := range []string{path, filepath.Join(home, ".local", "bin", tool), filepath.Join(home, ".antigravity", "bin", tool), filepath.Join(home, ".cache", "agy", "bin", tool)} {
		add(&out.CLIs, p, false)
	}
	if tool == "codex" && path != "" {
		// npm's PATH entry is a JS launcher. Pin its native companion instead.
		if p, e := canonical(path); e == nil && filepath.Base(p) == "codex.js" {
			matches, _ := filepath.Glob(filepath.Join(filepath.Dir(filepath.Dir(p)), "node_modules", "@openai", "codex-*", "vendor", "*", "bin", "codex"))
			for _, m := range matches {
				add(&out.CLIs, m, false)
			}
		}
	}
	for _, p := range out.Apps {
		if runtime.GOOS == "windows" {
			add(&out.CLIs, filepath.Join(filepath.Dir(p), "resources", tool), false)
			add(&out.CLIs, filepath.Join(filepath.Dir(p), "resources", "bin", tool), false)
		} else {
			resources := filepath.Join(p, "Contents", "Resources")
			add(&out.CLIs, filepath.Join(resources, tool), false)
			add(&out.CLIs, filepath.Join(resources, tool+"-cli", "CodexCLI.app", "Contents", "MacOS", tool), false)
		}
	}
	return out, nil
}
