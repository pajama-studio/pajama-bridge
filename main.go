package main

import (
	"encoding/json"
	"flag"
	"io"
	"os"
)

func emit(obj any) { json.NewEncoder(os.Stdout).Encode(obj) }
func main() {
	out, err := run(os.Args[1:])
	if err != nil {
		fields, ok := out.(map[string]any)
		if !ok {
			fields = map[string]any{}
		}
		fields["error"] = failure(err)
		emit(fields)
		os.Exit(1)
	}
	if out != nil {
		emit(out)
	}
}
func run(args []string) (any, error) {
	if len(args) == 0 || args[0] == "--help" || args[0] == "help" {
		return map[string]any{"version": version, "commands": []string{
			"init [--listen 127.0.0.1:47821] [--name mac]", "serve", "whoami", "invite --name win", "pair (stdin)", "devices", "revoke --name win",
			"send --to NAME --text TEXT|- [--id ID] [--queue]", "send-file --to NAME --path FILE [--id ID] [--queue]",
			"inbox|history|wait [--after SEQ] [--limit 1..100] [--peer NAME] (wait accepts --timeout 0..120 seconds)",
			"get --seq SEQ --dir DIRECTORY", "sync",
		}}, nil
	}
	op := args[0]
	flags := flag.NewFlagSet(op, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var q query
	var addr, to, id, body, path, folder string
	var queue bool
	switch op {
	case "init":
		flags.StringVar(&addr, "listen", "127.0.0.1:47821", "")
		flags.StringVar(&q.Name, "name", "mac", "")
	case "invite", "revoke":
		flags.StringVar(&q.Name, "name", "", "")
	case "send", "send-file":
		flags.StringVar(&to, "to", "", "")
		flags.StringVar(&id, "id", secret()[:32], "")
		flags.BoolVar(&queue, "queue", false, "")
		if op == "send" {
			flags.StringVar(&body, "text", "", "")
		} else {
			flags.StringVar(&path, "path", "", "")
		}
	case "inbox", "history", "wait":
		flags.Uint64Var(&q.After, "after", 0, "")
		flags.IntVar(&q.Limit, "limit", 50, "")
		flags.StringVar(&q.Peer, "peer", "", "")
		if op == "wait" {
			flags.IntVar(&q.Timeout, "timeout", 30, "")
		}
	case "get":
		flags.Uint64Var(&q.Seq, "seq", 0, "")
		flags.StringVar(&folder, "dir", "", "")
	case "pair", "serve", "devices", "whoami", "sync":
	default:
		return nil, code("invalid_command")
	}
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 {
		return nil, code("invalid_arguments")
	}
	dir, err := statePath()
	if err != nil {
		return nil, err
	}
	var v identity
	switch op {
	case "init":
		v, err = initHost(dir, addr, q.Name)
	case "pair":
		v, err = pair(dir)
	default:
		v, err = loadIdentity(dir)
	}
	if err != nil {
		return nil, err
	}
	c := newClient(dir, v)
	switch op {
	case "init", "pair", "whoami":
		return map[string]any{"name": v.Name, "address": v.Address, "host": len(v.Key) > 0}, nil
	case "serve":
		return nil, start(dir, v)
	case "invite":
		return c.invite(q.Name)
	case "get":
		if folder == "" || q.Seq == 0 {
			return nil, code("invalid_arguments")
		}
		return c.get(q.Seq, folder)
	case "send", "send-file":
		p, closeFile, err := buildPayload(to, id, body, path, op == "send-file")
		defer closeFile()
		if err != nil {
			return nil, err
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
	case "sync":
		return c.flush()
	default:
		var result json.RawMessage
		if err := c.call(op, q, &result); err != nil {
			return nil, err
		}
		return result, nil
	}
}
