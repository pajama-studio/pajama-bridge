// Package bridge implements the Pajama Bridge command line and stdio MCP server.
package bridge

import (
	"encoding/json"
	"flag"
	"io"
	"os"
	"path/filepath"
)

// MCP tools reuse the local command dispatcher and the pinned client.
type command struct {
	agent  string
	guide  string
	shared *client
}

func (cmd command) instructions() string {
	if cmd.agent == "" {
		return cmd.guide
	}
	return "本机 Bridge 身份为 " + cmd.agent + "。CLI 前缀是 `bridge --agent " + cmd.agent + "`。\n\n" + cmd.guide
}

func emit(obj any) { json.NewEncoder(os.Stdout).Encode(obj) }

// Run handles one CLI invocation and returns its process exit code.
func Run(args []string, guide string) int {
	out, err := runCLI(args, guide)
	if err != nil {
		fields, ok := out.(map[string]any)
		if !ok {
			fields = map[string]any{}
		}
		fields["error"] = failure(err)
		emit(fields)
		return 1
	}
	if prompt, ok := out.(string); ok {
		_, _ = io.WriteString(os.Stdout, prompt)
	} else if out != nil {
		emit(out)
	}
	return 0
}

func runCLI(args []string, guide string) (any, error) {
	// Sidecars and project hooks need the same isolated profile, even
	// when the host does not forward custom environment variables.
	if len(args) > 0 && args[0] == "--home" {
		if len(args) < 3 || !filepath.IsAbs(args[1]) {
			return nil, code("home_must_be_absolute")
		}
		if err := os.Setenv("PAJAMA_BRIDGE_HOME", filepath.Clean(args[1])); err != nil {
			return nil, code("invalid_config")
		}
		args = args[2:]
	}
	agent := ""
	if len(args) > 0 && args[0] == "--agent" {
		if len(args) < 3 || !namePattern.MatchString(args[1]) {
			return nil, code("invalid_agent")
		}
		agent = args[1]
		args = args[2:]
	}
	return command{agent: agent, guide: guide}.run(args)
}

func (cmd command) run(args []string) (any, error) {
	agent := cmd.agent
	if len(args) == 0 || args[0] == "--help" || args[0] == "help" {
		return map[string]any{"version": version, "commands": []string{
			"[--home ABSOLUTE_DIRECTORY] [--agent NAME] COMMAND", "[--agent NAME] prompt (plain text)", "discover [--provider codex|antigravity]", "probe --provider NAME --cli PATH [--desktop]", "--agent NAME route-add|route-show|route-remove|receiver|wake|dispatch|collect (docs/RECEIVER.md)",
			"init [--listen 127.0.0.1:47821] [--name mac]", "serve", "whoami", "invite --name win", "pair (stdin)", "devices", "revoke --name win",
			"send --to NAME --text TEXT|- [--id ID] [--queue]", "send-file --to NAME --path FILE [--id ID] [--queue]",
			"history --before SEQ [--limit 1..100] (previous page, ascending)",
			"inbox|history|wait [--after SEQ] [--limit 1..100] [--peer NAME] (wait accepts --timeout 0..120 seconds)",
			"get --seq SEQ --dir DIRECTORY", "sync", "watch [--sync] [--after SEQ] [--peer NAME] [--timeout SECONDS]", "version", "self-test",
			"agent-add --name AGENT", "--agent NAME pair|mcp|cursor|ack --seq N",
			"request --to NAME --text TEXT [--action NAME]", "reply --to NAME --seq N --text TEXT", "result --seq N [--timeout S]",
			"--agent NAME allow|disallow|worker (see docs/AGENTS.md)",
		}}, nil
	}
	op := args[0]
	if op == "prompt" {
		if len(args) != 1 {
			return nil, code("invalid_arguments")
		}
		if agent != "" {
			if _, err := cmd.run([]string{"whoami"}); err != nil {
				return nil, err
			}
		}
		return cmd.instructions(), nil
	}
	switch op {
	case "probe", "wake", "antigravity-hook", "discover", "route-add", "route-show", "route-remove", "receiver", "dispatch", "collect":
		return routeCommand(agent, args)
	}
	flags := flag.NewFlagSet(op, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var q query
	var addr, to, id, body, path, folder string
	var queue, autoSync bool
	var action, source string
	var desktop bool
	var consent, once bool
	var rule grant
	var params stringsFlag
	switch op {
	case "init":
		flags.StringVar(&addr, "listen", "127.0.0.1:47821", "")
		flags.StringVar(&q.Name, "name", "mac", "")
	case "allow", "disallow":
		flags.StringVar(&action, "action", "", "")
		if op == "allow" {
			flags.StringVar(&rule.From, "from", "", "")
			flags.StringVar(&rule.Program, "program", "", "")
			flags.StringVar(&rule.Dir, "cwd", "", "")
			flags.Var(&params, "arg", "")
			flags.IntVar(&rule.Timeout, "timeout", 10, "")
			flags.BoolVar(&consent, "confirm-local-action", false, "")
		}
	case "worker":
		flags.BoolVar(&consent, "enable-actions", false, "")
		flags.BoolVar(&once, "once", false, "")
	case "mcp":
		flags.StringVar(&folder, "files", "", "")
		flags.StringVar(&source, "source", "", "")
		flags.BoolVar(&desktop, "desktop", false, "")
	case "cursor":
	case "ack":
		flags.Uint64Var(&q.Seq, "seq", 0, "")
	case "result":
		flags.Uint64Var(&q.ReplyTo, "seq", 0, "")
		flags.IntVar(&q.Timeout, "timeout", 0, "")
		flags.Uint64Var(&q.After, "after", 0, "")
		q.Limit = 50
	case "invite", "revoke", "agent-add":
		flags.StringVar(&q.Name, "name", "", "")
	case "send", "send-file", "request", "reply":
		flags.StringVar(&to, "to", "", "")
		flags.StringVar(&id, "id", secret()[:32], "")
		flags.BoolVar(&queue, "queue", false, "")
		if op == "request" {
			flags.StringVar(&action, "action", "", "")
		}
		if op == "reply" {
			flags.Uint64Var(&q.Seq, "seq", 0, "")
		}
		if op != "send-file" {
			flags.StringVar(&body, "text", "", "")
		} else {
			flags.StringVar(&path, "path", "", "")
		}
	case "inbox", "history", "wait", "watch":
		if op == "watch" {
			flags.BoolVar(&autoSync, "sync", false, "")
			flags.IntVar(&q.Timeout, "timeout", 10, "")
		}
		if op == "history" {
			flags.Uint64Var(&q.Before, "before", 0, "")
		}
		if op == "history" || op == "inbox" {
			flags.BoolVar(&q.Latest, "latest", false, "")
		}
		flags.Uint64Var(&q.After, "after", 0, "")
		flags.IntVar(&q.Limit, "limit", 50, "")
		flags.StringVar(&q.Peer, "peer", "", "")
		if op == "wait" {
			flags.IntVar(&q.Timeout, "timeout", 30, "")
		}
	case "get":
		flags.Uint64Var(&q.Seq, "seq", 0, "")
		flags.StringVar(&folder, "dir", "", "")
	case "pair", "serve", "devices", "whoami", "sync", "self-test", "version", "--version":
	default:
		return nil, code("invalid_command")
	}
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 {
		return nil, code("invalid_arguments")
	}
	if op == "self-test" {
		return selfTest()
	}
	if op == "version" || op == "--version" {
		return map[string]any{"version": version, "client": "full"}, nil
	}
	dir, err := statePath()
	if err != nil {
		return nil, err
	}
	if agent != "" {
		if op == "init" || op == "agent-add" {
			return nil, code("invalid_command")
		}
		dir = agentDir(dir, agent)
	} else if op == "mcp" || op == "allow" || op == "disallow" || op == "worker" {
		return nil, code("agent_required")
	}
	var v identity
	switch op {
	case "init":
		v, err = initHost(dir, addr, q.Name)
	case "pair":
		v, err = pair(dir, agent, "")
	default:
		v, err = loadIdentity(dir)
	}
	if err != nil {
		return nil, err
	}
	if agent != "" && v.Name != agent {
		return nil, code("wrong_agent")
	}
	// Scope transport reuse to a single stdio session. Recheck local
	// permissions and identity on every call, including after re-pairing.
	c := cmd.shared
	if c == nil {
		c = newClient(dir, v)
		defer c.http.CloseIdleConnections()
	} else if c.dir != dir || c.Address != v.Address || c.Pin != v.Pin || c.Name != v.Name || c.Token != v.Token {
		return nil, code("identity_changed")
	}
	switch op {
	case "init", "pair", "whoami":
		return map[string]any{"name": v.Name, "address": v.Address, "host": len(v.Key) > 0}, nil
	case "agent-add":
		if !namePattern.MatchString(q.Name) {
			return nil, code("invalid_name")
		}
		home := agentDir(dir, q.Name)
		if _, e := os.Stat(home); e == nil {
			return nil, code("already_configured")
		}
		invite, err := c.invite(q.Name)
		if err != nil {
			return nil, err
		}
		if _, err = pair(home, q.Name, invite.(map[string]any)["invite"].(string)); err != nil {
			return nil, err
		}
		return map[string]any{"agent": q.Name}, nil
	case "cursor", "ack":
		if op == "ack" && q.Seq == 0 {
			return nil, code("invalid_arguments")
		}
		return c.cursor(q.Seq)
	case "result":
		if q.ReplyTo == 0 {
			return nil, code("invalid_arguments")
		}
		var result json.RawMessage
		if err := c.call("wait", q, &result); err != nil {
			return nil, err
		}
		return result, nil
	case "mcp":
		return nil, c.mcp(folder, source, desktop, cmd.instructions())
	case "allow", "disallow":
		rule.Args = params
		return c.authorize(action, rule, op == "allow", consent)
	case "worker":
		return c.worker(once, consent)
	case "serve":
		return nil, start(dir, v)
	case "invite":
		return c.invite(q.Name)
	case "get":
		if folder == "" || q.Seq == 0 {
			return nil, code("invalid_arguments")
		}
		return c.get(q.Seq, folder)
	case "send", "send-file", "request", "reply":
		p, closeFile, err := buildPayload(to, id, body, path, op == "send-file")
		defer closeFile()
		if err != nil {
			return nil, err
		}
		if op == "request" || op == "reply" {
			p.Kind = op
			p.ReplyTo = q.Seq
			p.Action = action
			if err := p.check(); err != nil {
				return nil, err
			}
		}
		var out any
		if queue {
			out, err = c.enqueue(p)
		} else {
			out, err = c.send(p)
		}
		if err != nil {
			return map[string]any{"id": p.ID}, err
		}
		return out, nil
	case "watch":
		return nil, c.watch(q, autoSync)
	case "sync":
		return c.flush()
	default:
		var result json.RawMessage
		if err := c.call(op, q, &result); err != nil {
			return nil, err
		}
		if q.Before != 0 {
			var page query
			if json.Unmarshal(result, &page) != nil || page.Before != q.Before {
				return nil, code("upgrade_host")
			}
		}
		return result, nil
	}
}

func agentDir(base, agent string) string {
	return filepath.Join(filepath.Dir(base), "agents", "agent-"+agent, "v1")
}
