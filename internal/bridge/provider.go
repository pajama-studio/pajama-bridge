package bridge

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

type object = map[string]any
type providerEvent struct {
	ID     json.RawMessage
	Method string
	Params json.RawMessage
	Result json.RawMessage
	Error  *struct{ Code int }
}
type providerRPC struct {
	input     *json.Encoder
	output    *bufio.Scanner
	acp       bool
	seq       int
	submitted bool
}

func (p *providerRPC) next() (providerEvent, error) {
	var frame providerEvent
	if !p.output.Scan() {
		return frame, code("provider_disconnected")
	}
	if json.Unmarshal(p.output.Bytes(), &frame) != nil {
		return frame, code("invalid_provider_frame")
	}
	if frame.Method != "" && len(frame.ID) != 0 {
		// No permission grants, client-side file access, auth flows or shell tools.
		return frame, code("local_approval_required")
	}
	return frame, nil
}
func (p *providerRPC) call(method string, args object, result any, event func(providerEvent) error) error {
	p.seq++
	msg := object{"id": p.seq, "method": method, "params": args}
	if p.acp {
		msg["jsonrpc"] = "2.0"
	}
	if err := p.input.Encode(msg); err != nil {
		return code("provider_disconnected")
	}
	for {
		frame, err := p.next()
		if err != nil {
			return err
		}
		if frame.Method != "" {
			if event != nil {
				if err = event(frame); err != nil {
					return err
				}
			}
			continue
		}
		if string(frame.ID) != fmt.Sprint(p.seq) {
			return code("unexpected_provider_reply")
		}
		if frame.Error != nil {
			if p.acp && frame.Error.Code == -32000 {
				return code("login_required")
			}
			if method == "thread/read" || method == "thread/resume" || method == "session/load" {
				return code("session_unavailable")
			}
			if frame.Error.Code == -32601 {
				return code("unsupported_api")
			}
			return code("provider_refused")
		}
		if len(frame.Result) == 0 || string(frame.Result) == "null" || json.Unmarshal(frame.Result, result) != nil {
			return code("invalid_provider_frame")
		}
		return nil
	}
}

func agentEnv() []string {
	// Use the logged-in local profile. Do not forward Bridge settings, IDE
	// connection details, upstream thread ids, inherited API keys or proxies.
	var env []string
	for _, k := range []string{"PATH", "HOME", "USER", "LOGNAME", "LANG", "TMPDIR", "TMP", "TEMP", "SYSTEMROOT", "WINDIR", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "PROGRAMDATA", "PROGRAMFILES", "CODEX_HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME"} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}
func (c *client) runAgent(r agentRoute, m message, d *delivery) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(r.Timeout)*time.Second)
	defer cancel()
	args := []string{"app-server", "--listen", "stdio://"}
	acp := r.Provider == "antigravity"
	if acp {
		args = []string{"acp", "--sandbox"}
	}
	cmd := exec.CommandContext(ctx, r.CLI, args...)
	cmd.Dir = r.Workspace
	cmd.Env = agentEnv()
	in, e := cmd.StdinPipe()
	if e != nil {
		d.finish("failed", "provider_pipe")
		return
	}
	out, e := cmd.StdoutPipe()
	if e != nil {
		in.Close()
		d.finish("failed", "provider_pipe")
		return
	}
	if e = cmd.Start(); e != nil {
		d.finish("failed", "provider_launch_failed")
		return
	}
	d.stage("started")
	stop := context.AfterFunc(ctx, func() { out.Close(); in.Close() })
	defer stop()
	p := providerRPC{input: json.NewEncoder(in), output: bufio.NewScanner(out), acp: acp}
	p.output.Buffer(make([]byte, 8192), 4<<20)
	authorize := func() error {
		if err := c.trusted(r, m); err != nil {
			return err
		}
		if ctx.Err() != nil {
			return code("deadline")
		}
		p.submitted = true
		d.stage("submitted")
		return nil
	}
	var answer string
	if acp {
		answer, e = p.antigravity(r, m.Text, d, authorize)
	} else {
		answer, e = p.codex(ctx, r, m.Text, d, authorize)
	}
	timedOut := ctx.Err() != nil
	in.Close()
	out.Close()
	// A provider may keep a stdio daemon alive after the turn or a denied
	// approval. This process is ours, never the user's running GUI.
	kill := time.AfterFunc(750*time.Millisecond, func() { _ = cmd.Process.Kill() })
	_ = cmd.Wait()
	kill.Stop()
	if e != nil {
		reason := failure(e)
		switch {
		case timedOut:
			d.finish("timeout", "deadline")
		case reason == "login_required" || reason == "session_unavailable" || reason == "unsupported_api" || reason == "session_busy":
			d.finish("pending_manual", reason)
		case reason == "workspace_mismatch" || reason == "session_mismatch" || reason == "sender_revoked" || reason == "route_changed":
			d.finish("denied", reason)
		case p.submitted && reason != "turn_failed" && reason != "provider_refused":
			d.finish("uncertain", reason)
		default:
			d.finish("failed", reason)
		}
		return
	}
	if r.Share {
		d.output(answer)
	}
	d.finish("completed", "")
}

type codexThread struct {
	ID, Cwd string
	Status  struct{ Type string }
}

func checkThread(t codexThread, r agentRoute) error {
	if !sessionID.MatchString(t.ID) || r.Session != "new" && t.ID != r.Session {
		return code("session_mismatch")
	}
	dir, e := canonical(t.Cwd)
	if e != nil || dir != r.Workspace {
		return code("workspace_mismatch")
	}
	switch t.Status.Type {
	case "notLoaded", "idle":
		return nil
	case "active":
		return code("session_busy")
	default:
		return code("session_unavailable")
	}
}

func (p *providerRPC) codex(ctx context.Context, r agentRoute, text string, d *delivery, authorize func() error) (string, error) {
	var init struct{ UserAgent string }
	if e := p.call("initialize", object{"clientInfo": object{"name": "pajama_bridge", "title": "Pajama Bridge", "version": version}}, &init, nil); e != nil {
		return "", e
	}
	if init.UserAgent == "" || p.input.Encode(object{"method": "initialized", "params": object{}}) != nil {
		return "", code("unsupported_api")
	}
	var account struct {
		Account            *object
		RequiresOpenaiAuth *bool
	}
	if e := p.call("account/read", object{"refreshToken": false}, &account, nil); e != nil {
		return "", e
	}
	if account.Account == nil && (account.RequiresOpenaiAuth == nil || *account.RequiresOpenaiAuth) {
		return "", code("login_required")
	}
	opts := object{"sandbox": "read-only", "approvalPolicy": "on-request"}
	method := "thread/start"
	if r.Session == "new" {
		opts["cwd"] = r.Workspace
	} else {
		for {
			var read struct{ Thread codexThread }
			if e := p.call("thread/read", object{"threadId": r.Session}, &read, nil); e != nil {
				return "", e
			}
			e := checkThread(read.Thread, r)
			if e == nil {
				break
			}
			if e != code("session_busy") {
				return "", e
			}
			select {
			case <-ctx.Done():
				return "", e
			case <-time.After(500 * time.Millisecond):
			}
		}
		method = "thread/resume"
		opts["threadId"] = r.Session
		opts["excludeTurns"] = true
	}
	var opened struct{ Thread codexThread }
	if e := p.call(method, opts, &opened, nil); e != nil {
		return "", e
	}
	if e := checkThread(opened.Thread, r); e != nil {
		return "", e
	}
	id := opened.Thread.ID
	if e := authorize(); e != nil {
		return "", e
	}
	var started struct{ Turn struct{ ID, Status string } }
	var answer string
	var early []providerEvent
	collect := func(f providerEvent) error {
		if f.Method == "turn/completed" || f.Method == "item/completed" {
			if len(early) > 64 {
				return code("invalid_provider_frame")
			}
			early = append(early, f)
		}
		return nil
	}
	if e := p.call("turn/start", object{"threadId": id, "input": []object{{"type": "text", "text": text}}}, &started, collect); e != nil {
		return "", e
	}
	turn := started.Turn.ID
	if turn == "" || started.Turn.Status != "inProgress" {
		return "", code("turn_unconfirmed")
	}
	d.confirm(id, turn)
	if r.Session == "new" {
		d.Delivery = "independent_task"
	} else {
		d.Delivery = "codex_thread"
	}
	for {
		var f providerEvent
		var e error
		if len(early) > 0 {
			f = early[0]
			early = early[1:]
		} else if f, e = p.next(); e != nil {
			return "", e
		}
		if f.Method != "item/completed" && f.Method != "turn/completed" {
			continue
		}
		var v struct {
			ThreadID, TurnID string
			Item             struct{ Type, Text, Phase string }
			Turn             struct{ ID, Status string }
		}
		if json.Unmarshal(f.Params, &v) != nil || v.ThreadID != id {
			continue
		}
		if f.Method == "item/completed" && v.TurnID == turn && v.Item.Type == "agentMessage" && (v.Item.Phase == "" || v.Item.Phase == "final_answer") {
			answer = v.Item.Text
		}
		if f.Method == "turn/completed" && v.Turn.ID == turn {
			if v.Turn.Status != "completed" {
				return "", code("turn_failed")
			}
			return answer, nil
		}
	}
}

func (p *providerRPC) antigravity(r agentRoute, text string, d *delivery, authorize func() error) (string, error) {
	var init struct {
		ProtocolVersion   int
		AgentCapabilities struct {
			LoadSession         bool
			SessionCapabilities struct{ List *object }
		}
	}
	if e := p.call("initialize", object{"protocolVersion": 1, "clientCapabilities": object{}}, &init, nil); e != nil {
		return "", e
	}
	if init.ProtocolVersion != 1 {
		return "", code("unsupported_api")
	}
	opts := object{"cwd": r.Workspace, "mcpServers": []any{}}
	method := "session/new"
	if r.Session != "new" {
		if !init.AgentCapabilities.LoadSession || init.AgentCapabilities.SessionCapabilities.List == nil {
			return "", code("unsupported_api")
		}
		if e := p.findSession(r); e != nil {
			return "", e
		}
		method = "session/load"
		opts["sessionId"] = r.Session
	}
	var opened struct{ SessionID string }
	// Do not capture any historical replay events during session/load.
	if e := p.call(method, opts, &opened, nil); e != nil {
		return "", e
	}
	id := opened.SessionID
	if r.Session != "new" && id == "" {
		id = r.Session
	}
	if !sessionID.MatchString(id) || r.Session != "new" && id != r.Session {
		return "", code("session_mismatch")
	}
	if e := authorize(); e != nil {
		return "", e
	}
	var result struct{ StopReason string }
	var answer boundedOutput
	event := func(frame providerEvent) error {
		if frame.Method != "session/update" {
			return nil
		}
		var s struct {
			SessionID string
			Update    struct {
				SessionUpdate string
				Content       struct{ Type, Text string }
			}
		}
		if json.Unmarshal(frame.Params, &s) != nil || s.SessionID != id {
			return code("unexpected_session_event")
		}
		if s.Update.SessionUpdate == "agent_message_chunk" && s.Update.Content.Type == "text" {
			answer.Write([]byte(s.Update.Content.Text))
		}
		return nil
	}
	if e := p.call("session/prompt", object{"sessionId": id, "prompt": []object{{"type": "text", "text": text}}}, &result, event); e != nil {
		return "", e
	}
	if result.StopReason != "end_turn" {
		return "", code("turn_failed")
	}
	d.confirm(id, fmt.Sprintf("%s/%d", d.RequestID, p.seq))
	if r.Session == "new" {
		d.Delivery = "independent_task"
	} else {
		d.Delivery = "antigravity_cli"
	}
	d.Truncated = r.Share && answer.truncated
	return strings.ToValidUTF8(string(answer.buf), ""), nil
}
func (p *providerRPC) findSession(r agentRoute) error {
	query := object{"cwd": r.Workspace}
	for page := 0; page < 32; page++ {
		var v struct {
			Sessions []struct {
				SessionID, Cwd        string
				AdditionalDirectories []string
			}
			NextCursor string
		}
		if e := p.call("session/list", query, &v, nil); e != nil {
			return e
		}
		for _, s := range v.Sessions {
			if s.SessionID != r.Session {
				continue
			}
			dir, e := canonical(s.Cwd)
			if e != nil || dir != r.Workspace || len(s.AdditionalDirectories) != 0 {
				return code("workspace_mismatch")
			}
			return nil
		}
		if v.NextCursor == "" {
			break
		}
		query["cursor"] = v.NextCursor
	}
	return code("session_unavailable")
}
