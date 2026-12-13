package bridge

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	bolt "go.etcd.io/bbolt"
)

const labThread = "11111111-1111-4111-8111-111111111111"

func TestDesktopOnlyBindsOriginalMainConversation(t *testing.T) {
	home, e := canonical(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	r := agentRoute{Workspace: home, Session: labThread, Desktop: true}
	ev := toolEvent{
		ConversationID: labThread, RootConversationID: labThread, Cwd: home,
		WorkspacePaths:        []string{home},
		ArtifactDirectoryPath: filepath.Join(home, ".gemini", "antigravity", "brain", labThread),
	}
	ev.ToolCall.ID = "take-1"
	if !ev.matches(r) {
		t.Fatal("expected the exact App conversation")
	}
	for _, alter := range []func(*toolEvent){
		func(v *toolEvent) { v.RootConversationID = "" },
		func(v *toolEvent) { v.ConversationID = "child" },
		func(v *toolEvent) { v.ToolCall.ID = "" },
		func(v *toolEvent) { v.ArtifactDirectoryPath = "" },
		func(v *toolEvent) { v.Cwd = filepath.Dir(home) },
		func(v *toolEvent) { v.WorkspacePaths = []string{home, home} },
	} {
		other := ev
		alter(&other)
		if other.matches(r) {
			t.Fatal("accepted an unconfirmed target")
		}
	}
}

func TestDispatchBindsOneSourceAcrossConcurrentHandles(t *testing.T) {
	c := client{dir: t.TempDir()}
	type answer struct {
		source string
		err    error
	}
	ch := make(chan answer, 4)
	var wg sync.WaitGroup
	for _, source := range []string{"one", "two", "three", "four"} {
		wg.Go(func() {
			_, err := c.outgoing("task", source, &dispatchRecord{Source: source, To: "peer", Action: "route-review", SHA: "sample", Seq: 9})
			ch <- answer{source, err}
		})
	}
	wg.Wait()
	close(ch)
	var winner string
	for a := range ch {
		if a.err == nil {
			if winner != "" {
				t.Fatal("two sources claimed the same request")
			}
			winner = a.source
		} else if !errors.Is(a.err, code("wrong_source")) {
			t.Fatal(a.err)
		}
	}
	if record, err := c.outgoing("task", winner, nil); winner == "" || err != nil || record.Seq != 9 {
		t.Fatal("missing original source")
	}
}

func TestCodexCannotCompleteOnWrongTurn(t *testing.T) {
	dir, err := canonical(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var stream, commands bytes.Buffer
	frames := json.NewEncoder(&stream)
	result := func(id int, r object) {
		if e := frames.Encode(object{"id": id, "result": r}); e != nil {
			t.Fatal(e)
		}
	}
	result(1, object{"userAgent": "test"})
	result(2, object{"requiresOpenaiAuth": false})
	thread := object{"thread": object{"cwd": dir, "id": labThread, "status": object{"type": "idle"}}}
	result(3, thread)
	result(4, thread)
	result(5, object{"turn": object{"status": "inProgress", "id": "ours"}})
	for _, event := range []string{"item/completed", "turn/completed"} {
		if err := frames.Encode(object{"method": event, "params": object{"threadId": labThread, "turnId": "other", "item": object{"type": "agentMessage", "text": "foreign"}, "turn": object{"status": "completed", "id": "other"}}}); err != nil {
			t.Fatal(err)
		}
	}
	p := providerRPC{input: json.NewEncoder(&commands), output: bufio.NewScanner(&stream)}
	var d delivery
	answer, err := p.codex(context.Background(), agentRoute{Workspace: dir, Session: labThread}, "sample", &d, func() error { return nil })
	if !errors.Is(err, code("provider_disconnected")) || answer != "" || d.RunRef != hash([]byte("ours"))[:24] {
		t.Fatal("foreign turn counted as completion")
	}
	if strings.Contains(commands.String(), "thread/start") {
		t.Fatal("silently substituted a fresh thread")
	}
}

func TestBriefResultIsValidUTF8(t *testing.T) {
	var d delivery
	d.output(strings.Repeat("文", 1800))
	if !d.Truncated || !utf8.ValidString(d.Summary) || len(d.Summary) > 4096 {
		t.Fatal("invalid summary boundary")
	}
}

func TestAgentLauncher(t *testing.T) {
	path := "C:\\Test App\\resources\\bin\\language_server.exe"
	valid := "@echo off\r\n\"" + path + "\" agentapi %*\r\n"
	if got, err := launcherTarget(valid); err != nil || got != path {
		t.Fatal(got, err)
	}
	for _, invalid := range []string{"", valid + "other", strings.Replace(valid, "%*", "%1", 1), strings.Replace(valid, path, "%VAR%", 1), strings.Replace(valid, path, "", 1), strings.Replace(valid, path, "x\" & other \"y", 1)} {
		if _, err := launcherTarget(invalid); err == nil {
			t.Error("accepted nonstandard launcher")
		}
	}
}

func TestPickupLockContention(t *testing.T) {
	c := &client{dir: t.TempDir()}
	ticket := secret()
	if err := c.updatePickup(func(p *pickup) error {
		p.Stage, p.Ticket, p.M.Seq = "take", ticket, 7
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	hold := func(t *testing.T, readOnly bool) {
		t.Helper()
		db, err := bolt.Open(filepath.Join(c.dir, "pickup.db"), 0600, &bolt.Options{ReadOnly: readOnly})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
	}
	t.Run("concurrent readers", func(t *testing.T) {
		hold(t, true)
		if p, err := c.readPickup(); err != nil || p.Ticket != ticket {
			t.Fatalf("cannot share a read snapshot: %v", err)
		}
	})
	t.Run("writer in progress", func(t *testing.T) {
		hold(t, false)
		if p, err := c.pollPickup(7); err != nil || p != (pickup{}) {
			t.Fatalf("busy poll must yield no result: %v", err)
		}
	})
	if p, err := c.pollPickup(7); err != nil || p.Stage != "take" || p.Ticket != ticket {
		t.Fatalf("lost active pickup after contention: %v", err)
	}
	if _, err := c.pollPickup(8); err != code("pickup_storage") {
		t.Fatal("accepted an unrelated request")
	}
}
