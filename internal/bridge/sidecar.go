package bridge

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
)

// The Windows App installs a two-line agentapi.bat launcher. Read its
// fixed target as data. Never run cmd.exe or expand batch arguments.
func launcherTarget(data string) (string, error) {
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(data, "\r\n", "\n")), "\n")
	if len(lines) != 2 || !strings.EqualFold(lines[0], "@echo off") {
		return "", code("invalid_agentapi")
	}
	target, ok := strings.CutSuffix(lines[1], "\" agentapi %*")
	if !ok || !strings.HasPrefix(target, "\"") || strings.ContainsAny(target[1:], "\"%\x00\r\n") || len(target) < 2 {
		return "", code("invalid_agentapi")
	}
	return target[1:], nil
}

func apiPath(path string) (string, error) {
	p, err := canonical(path)
	if err != nil {
		return "", code("invalid_agentapi")
	}
	base := "agentapi"
	if runtime.GOOS == "windows" {
		base += ".exe"
		if strings.EqualFold(filepath.Base(p), "agentapi.bat") {
			st, e := os.Stat(p)
			if e != nil || !st.Mode().IsRegular() || st.Size() > 8192 {
				return "", code("invalid_agentapi")
			}
			raw, e := os.ReadFile(p)
			if e != nil {
				return "", code("invalid_agentapi")
			}
			target, e := launcherTarget(string(raw))
			if e != nil {
				return "", e
			}
			p, e = canonical(target)
			if e != nil || !strings.EqualFold(filepath.Base(p), "language_server.exe") {
				return "", code("invalid_agentapi")
			}
		}
		if strings.EqualFold(filepath.Base(p), "language_server.exe") {
			base = "language_server.exe"
		}
	}
	st, err := os.Stat(p)
	if err != nil || !strings.EqualFold(filepath.Base(p), base) || !st.Mode().IsRegular() || runtime.GOOS != "windows" && st.Mode()&0111 == 0 {
		return "", code("invalid_agentapi")
	}
	return p, nil
}

func agentCommand(ctx context.Context, path string, args ...string) *exec.Cmd {
	if runtime.GOOS == "windows" && strings.EqualFold(filepath.Base(path), "language_server.exe") {
		args = append([]string{"agentapi"}, args...)
	}
	return exec.CommandContext(ctx, path, args...)
}

// Only a random pickup ticket crosses the agentapi command line. The body is
// released by the private MCP adapter after a matching PreToolUse callback.
type pickup struct {
	R                                           agentRoute
	M                                           message
	Deadline                                    time.Time
	Ticket, Proof, Call, Stage, Summary, Status string
	ProofUntil                                  time.Time
}

func (c *client) pickup(update func(*pickup) error) error {
	db, err := bolt.Open(filepath.Join(c.dir, "pickup.db"), 0600, &bolt.Options{Timeout: 500 * time.Millisecond})
	if err != nil {
		return err
	}
	defer db.Close()
	return db.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists([]byte("desktop"))
		if err != nil {
			return err
		}
		k := []byte("pending")
		var p pickup
		if data := b.Get(k); data != nil {
			if err = json.Unmarshal(data, &p); err != nil {
				return err
			}
		}
		before := p
		if err = update(&p); err != nil {
			return err
		}
		if before == p {
			return nil
		}
		if p.Stage == "" {
			return b.Delete(k)
		}
		return put(b, k, p)
	})
}

func (c *client) sendDesktop(r agentRoute, m message, d *delivery) {
	d.Delivery = "desktop_pending"
	path, e := exec.LookPath("agentapi")
	api, err := apiPath(path)
	if e != nil || err != nil || api != r.CLI || !filepath.IsAbs(os.Getenv("ANTIGRAVITY_EXECUTABLE_DATA_DIR")) {
		d.finish("pending_manual", "sidecar_required")
		return
	}
	h, err := fingerprint(api)
	if err != nil || h != r.SHA {
		d.finish("denied", "cli_changed")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(r.Timeout)*time.Second)
	defer cancel()
	// The metadata command isn't present in every version. Never fall back
	// to a new conversation, a title match, or a user impersonation flag.
	if agentCommand(ctx, api, "get-conversation-metadata", r.Session).Run() != nil {
		d.finish("pending_manual", "metadata_unavailable")
		return
	}
	if err = c.trusted(r, m); err != nil {
		d.finish("denied", failure(err))
		return
	}
	ticket := secret()
	deadline, _ := ctx.Deadline()
	err = c.pickup(func(p *pickup) error {
		*p = pickup{R: r, M: m, Stage: "take", Ticket: ticket, Deadline: deadline}
		return nil
	})
	if err != nil {
		d.finish("failed", "pickup_storage")
		return
	}
	defer c.pickup(func(p *pickup) error { *p = pickup{}; return nil })
	notice := "Pajama Bridge. Call pajama_bridge / bridge_take with ticket " + ticket + ". Follow local policy. Return the result via bridge_finish with the new ticket, original seq, status (completed, failed or denied) and a short summary. Do not include private information."
	cmd := agentCommand(ctx, api, "send-message", r.Session, notice)
	if cmd.Start() != nil {
		d.finish("pending_manual", "sidecar_launch_failed")
		return
	}
	d.stage("started")
	if cmd.Wait() != nil {
		d.finish("uncertain", "agentapi_unconfirmed")
		return
	}
	d.stage("submitted")
	ticker := time.NewTicker(350 * time.Millisecond)
	defer ticker.Stop()
	accepted := false
	for {
		var p pickup
		if err = c.pickup(func(current *pickup) error { p = *current; return nil }); err != nil || p.M.Seq != m.Seq {
			d.finish("uncertain", "pickup_storage")
			return
		}
		if !accepted && (p.Stage == "finish" || p.Stage == "report" || p.Stage == "done") {
			d.confirm(r.Session, ticket)
			d.Delivery = "desktop_hook"
			accepted = true
		}
		if p.Stage == "done" {
			if r.Share {
				d.output(p.Summary)
			}
			var reason code
			if p.Status != "completed" {
				reason = "target_" + code(p.Status)
			}
			d.finish(p.Status, reason)
			return
		}
		select {
		case <-ctx.Done():
			d.finish("timeout", "no_session_confirmation")
			return
		case <-ticker.C:
			if current, e := c.loadRoute(r.Name); e != nil || current != r {
				d.finish("uncertain", "route_removed")
				return
			}
		}
	}
}

type toolEvent struct {
	ArtifactDirectoryPath, HookEventName, ConversationID, RootConversationID, Cwd, Error string
	WorkspacePaths                                                                       []string
	ToolCall                                                                             struct {
		ID, Name string
		Args     struct {
			ServerName, ToolName, Ticket string
			Arguments                    json.RawMessage
		}
	}
}

func (event toolEvent) matches(r agentRoute) bool {
	if !r.Desktop || event.ConversationID != r.Session || event.RootConversationID != r.Session || event.ToolCall.ID == "" || len(event.WorkspacePaths) != 1 {
		return false
	}
	// The documented App root differs from Antigravity CLI and IDE.
	// Check the surface without opening a transcript or inspecting app data.
	home, e := os.UserHomeDir()
	if e != nil {
		return false
	}
	path := filepath.FromSlash(event.ArtifactDirectoryPath)
	if strings.HasPrefix(path, "~"+string(os.PathSeparator)) {
		path = filepath.Join(home, path[2:])
	}
	expected := filepath.Join(home, ".gemini", "antigravity", "brain", r.Session)
	if filepath.Clean(path) != expected {
		return false
	}
	cwd, err := canonical(event.Cwd)
	dir, e := canonical(event.WorkspacePaths[0])
	return err == nil && e == nil && cwd == r.Workspace && dir == r.Workspace
}

func (c *client) desktopHook() (any, error) {
	var ev toolEvent
	empty := map[string]any{}
	deny := map[string]any{"decision": "deny", "reason": "Bridge route, ticket or session mismatch"}
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
	if err != nil || len(raw) >= 1<<20 || json.Unmarshal(raw, &ev) != nil {
		return empty, nil
	}
	pre := ev.HookEventName == "PreToolUse"
	if !pre && ev.HookEventName != "PostToolUse" {
		return empty, nil
	}
	// An unrelated lazy MCP call can match the same App hook. An empty
	// PreToolUse result blocks it on App 2.39. Continue normal review.
	passthrough := empty
	if pre {
		passthrough = map[string]any{"decision": "allow"}
	}
	call := ev.ToolCall
	lazy := call.Name == "call_mcp_tool"
	name := strings.TrimPrefix(call.Name, "mcp_pajama_bridge_")
	ticket := call.Args.Ticket
	args := map[string]any{}
	var str string
	if lazy {
		if call.Args.ServerName != "pajama_bridge" {
			return passthrough, nil
		}
		name = call.Args.ToolName
		data := call.Args.Arguments
		if json.Unmarshal(data, &str) == nil {
			data = []byte(str)
		}
		if json.Unmarshal(data, &args) != nil {
			if pre {
				return deny, nil
			}
			return passthrough, nil
		}
		ticket, _ = args["ticket"].(string)
	} else if !strings.HasPrefix(call.Name, "mcp_pajama_bridge_") {
		return passthrough, nil
	}
	if name != "bridge_take" && name != "bridge_finish" {
		return passthrough, nil
	}
	var proof string
	err = c.pickup(func(p *pickup) error {
		if !ev.matches(p.R) || time.Now().After(p.Deadline) {
			return code("wrong_session")
		}
		if !pre {
			if p.Stage == "taken" && name == "bridge_take" && ev.Error == "" && call.ID == p.Call {
				p.Stage = "finish"
			}
			if p.Stage == "report" && name == "bridge_finish" && ev.Error == "" && call.ID == p.Call {
				p.Stage = "done"
			}
			return nil
		}
		if name != "bridge_"+p.Stage || ticket == "" || ticket != p.Ticket {
			return code("invalid_ticket")
		}
		proof = secret()
		p.Proof = proof
		p.Call = call.ID
		// The App asks for local consent after PreToolUse. The one-use
		// proof must survive that dialog but never outlive its request.
		p.ProofUntil = time.Now().Add(2 * time.Minute)
		if p.Deadline.Before(p.ProofUntil) {
			p.ProofUntil = p.Deadline
		}
		return nil
	})
	if !pre {
		return empty, nil
	}
	if err != nil {
		return deny, nil
	}
	overwrite := map[string]any{"proof": proof}
	if lazy {
		args["proof"] = proof
		var nested any = args
		if str != "" {
			b, _ := json.Marshal(args)
			nested = string(b)
		}
		overwrite = map[string]any{"Arguments": nested}
	}
	// "allow" continues to the normal approval policy; it never auto-approves.
	return map[string]any{"decision": "allow", "overwrite": overwrite}, nil
}

func desktopCall(agent, op string, args map[string]json.RawMessage) (any, error) {
	dir, err := statePath()
	if err != nil {
		return nil, err
	}
	dir = agentDir(dir, agent)
	v, err := loadIdentity(dir)
	if err != nil || v.Name != agent {
		return nil, code("wrong_agent")
	}
	c := newClient(dir, v)
	defer c.http.CloseIdleConnections()
	c.http.Timeout = 4 * time.Second
	var ticket, proof, summary, status string
	var seq uint64
	if op == "finish" && (json.Unmarshal(args["status"], &status) != nil || status != "completed" && status != "failed" && status != "denied") {
		return nil, code("invalid_status")
	}
	if json.Unmarshal(args["ticket"], &ticket) != nil || json.Unmarshal(args["proof"], &proof) != nil || !shaPattern.MatchString(proof) ||
		(op == "finish" && (json.Unmarshal(args["seq"], &seq) != nil || json.Unmarshal(args["summary"], &summary) != nil || len(summary) > 4096 || strings.TrimSpace(summary) == "")) {
		return nil, code("hook_required")
	}
	// A killed receiver cannot accept a late pickup before its next restart.
	journal, lockErr := bolt.Open(filepath.Join(c.dir, "receiver.db"), 0600, &bolt.Options{ReadOnly: true, Timeout: 60 * time.Millisecond})
	if lockErr != bolt.ErrTimeout {
		if journal != nil {
			journal.Close()
		}
		return nil, code("receiver_unavailable")
	}
	var snap pickup
	err = c.pickup(func(p *pickup) error {
		if p.Stage != op || op == "finish" && p.M.Seq != seq || p.Ticket != ticket || p.Proof != proof || time.Now().After(p.ProofUntil) || time.Now().After(p.Deadline) {
			return code("invalid_ticket")
		}
		snap = *p
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err = c.trusted(snap.R, snap.M); err != nil {
		return nil, err
	}
	var result any
	err = c.pickup(func(p *pickup) error {
		if *p != snap || time.Now().After(p.Deadline) || time.Now().After(p.ProofUntil) {
			return code("invalid_ticket")
		}
		p.Proof = ""
		if op == "take" {
			p.Stage = "taken"
			p.Ticket = secret()
			result = map[string]any{"from": p.M.From, "seq": p.M.Seq, "text": p.M.Text, "ticket": p.Ticket, "share_output": p.R.Share}
		} else {
			p.Stage = "report"
			p.Status = status
			p.Ticket = ""
			if p.R.Share {
				p.Summary = summary
			}
			result = map[string]bool{"submitted": true}
		}
		return nil
	})
	return result, err
}
