package bridge

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Opt-in inspection of an explicitly selected local binary. Never execute
// PATH candidates during discovery or send a prompt to check capabilities.
func probe(provider, path string, desktop bool) (any, error) {
	var err error
	if desktop {
		if provider != "antigravity" {
			return nil, code("invalid_provider")
		}
		path, err = apiPath(path)
	} else {
		var found installation
		found, err = discover(provider, path, "")
		if err == nil && len(found.CLIs) == 1 && path != "" {
			path = found.CLIs[0]
		} else {
			return nil, code("select_cli")
		}
	}
	if err != nil {
		return nil, err
	}
	home, err := os.MkdirTemp("", "pb-probe-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(home)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	run := func(args ...string) (string, bool) {
		command := exec.CommandContext
		if desktop {
			command = agentCommand
		}
		cmd := command(ctx, path, args...)
		cmd.Dir = home
		cmd.Env = []string{"HOME=" + home, "CODEX_HOME=" + home, "USERPROFILE=" + home, "LOCALAPPDATA=" + home, "APPDATA=" + home, "TMPDIR=" + home, "TEMP=" + home, "TMP=" + home, "PATH=" + os.Getenv("PATH"), "SYSTEMROOT=" + os.Getenv("SYSTEMROOT")}
		var out boundedOutput
		cmd.Stdout = &out
		err := cmd.Run()
		return strings.TrimSpace(string(out.buf)), err == nil
	}
	result := object{"provider": provider}
	if desktop {
		for _, op := range []string{"send-message", "get-conversation-metadata"} {
			text, ok := run(op, "--help")
			result[op] = ok && strings.Contains(text, op)
		}
		return result, nil
	}
	version, ok := run("--version")
	if !ok {
		return nil, code("probe_failed")
	}
	result["version"] = strings.SplitN(version, "\n", 2)[0]
	if provider == "antigravity" {
		help, ok := run("acp", "--help")
		result["acp"] = ok && strings.Contains(help, "acp")
		result["sandbox"] = ok && strings.Contains(help, "--sandbox")
		return result, nil
	}
	for _, kind := range []string{"stable", "experimental"} {
		dir := filepath.Join(home, kind)
		if err := os.Mkdir(dir, 0700); err != nil {
			return nil, err
		}
		args := []string{"app-server", "generate-json-schema", "--out", dir}
		if kind == "experimental" {
			args = append(args, "--experimental")
		}
		if _, ok = run(args...); !ok {
			result[kind] = "unavailable"
			continue
		}
		caps := object{}
		for _, op := range []string{"ThreadRead", "ThreadResume", "ThreadStart", "TurnStart", "ThreadQueueAdd"} {
			_, err = os.Stat(filepath.Join(dir, "v2", op+"Params.json"))
			caps[op] = err == nil
		}
		result[kind] = caps
	}
	return result, nil
}
