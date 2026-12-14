package bridge

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

func TestReadCursorAndPinnedSession(t *testing.T) {
	home := t.TempDir()
	t.Setenv("PAJAMA_BRIDGE_HOME", home)
	dir := filepath.Join(home, "v1")
	v, err := initHost(dir, "127.0.0.1:47821", "host")
	if err != nil {
		t.Fatal(err)
	}
	c := newClient(dir, v)
	defer c.http.CloseIdleConnections()
	path := filepath.Join(c.dir, "cursor.db")
	check := func(ack, want uint64) {
		t.Helper()
		out, err := c.cursor(ack)
		if err != nil || out.(map[string]any)["after"] != want {
			t.Fatalf("ack %d: %v, %v", ack, out, err)
		}
	}
	check(0, 0)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("reading a new cursor wrote to disk")
	}
	check(7, 7)
	check(0, 7)
	check(3, 7)
	check(0, 7)
	cmd := command{shared: c}
	if _, err := cmd.run([]string{"whoami"}); err != nil {
		t.Fatal(err)
	}
	c.Token = secret()
	if _, err := cmd.run([]string{"whoami"}); err != code("identity_changed") {
		t.Fatal(err)
	}
}

func TestReplyIndexUpgrade(t *testing.T) {
	b, v, _ := fixture(t)
	a := auth{v.Name, hash([]byte(v.Token))}
	// The old binary appends a reply without advancing the routing watermark.
	appendLegacy := func(seq uint64) {
		t.Helper()
		err := b.db.Update(func(tx *bolt.Tx) error {
			bucket := tx.Bucket(messages)
			if err := bucket.SetSequence(seq); err != nil {
				return err
			}
			m := message{metadata: metadata{Kind: "reply", To: v.Name, ReplyTo: 255}, From: "other", Seq: seq}
			return put(bucket, key(seq), m)
		})
		if err != nil {
			t.Fatal(err)
		}
		if err = prepare(b.db, b.dir); err != nil {
			t.Fatal(err)
		}
	}
	appendLegacy(256)
	appendLegacy(257)
	if err := prepare(b.db, b.dir); err != nil {
		t.Fatal(err)
	}
	err := b.db.View(func(tx *bolt.Tx) error {
		for _, tc := range []struct {
			peer      string
			after, id uint64
			latest    bool
			want      uint64
		}{
			{"", 0, 255, false, 256}, {"other", 0, 255, true, 257}, {"", 256, 255, false, 257}, {"", 257, 255, false, 0}, {"", 0, 256, false, 0}, {"third", 0, 255, false, 0},
		} {
			ms, err := list(tx, a, true, query{Peer: tc.peer, After: tc.after, Limit: 1, Latest: tc.latest, ReplyTo: tc.id})
			if err != nil {
				return err
			}
			if tc.want == 0 && len(ms) != 0 || tc.want != 0 && (len(ms) != 1 || ms[0].Seq != tc.want) {
				t.Errorf("unexpected result for %+v", tc)
			}
		}
		if tx.Bucket(routing).Sequence() != 257 {
			t.Error("stale routing watermark")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestMixedGroupRollsBackAndIsolatesRejection(t *testing.T) {
	b, _, _ := fixture(t)
	// Hold the writer until both calls have joined exactly the same transaction.
	b.flush.Lock()
	results := make(chan error, 2)
	for _, reject := range []bool{false, true} {
		go func() {
			results <- b.writeText(func(tx *bolt.Tx) error {
				if reject {
					return code("invalid_reply")
				}
				_, err := tx.Bucket(invites).NextSequence()
				return err
			})
		}()
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		b.mu.Lock()
		ready := b.pending != nil && len(b.pending.writes) == 2
		b.mu.Unlock()
		if ready {
			break
		}
		if time.Now().After(deadline) {
			b.flush.Unlock()
			t.Fatal("writers did not join")
		}
		time.Sleep(time.Millisecond)
	}
	b.flush.Unlock()
	ok, denied := 0, 0
	for range 2 {
		switch err := <-results; err {
		case nil:
			ok++
		case code("invalid_reply"):
			denied++
		default:
			t.Fatal(err)
		}
	}
	if ok != 1 || denied != 1 {
		t.Fatal(ok, denied)
	}
	if err := b.db.View(func(tx *bolt.Tx) error {
		if tx.Bucket(invites).Sequence() != 1 {
			t.Error("duplicate or missing write")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestWaiterRoutingAndCleanup(t *testing.T) {
	b, v, _ := fixture(t)
	other := make(chan struct{}, 1)
	b.waiters[other] = "other"
	b.notify(v.Name)
	if len(other) != 0 {
		t.Fatal("woke an unrelated waiter")
	}
	b.notify("other")
	b.notify("other")
	if len(other) != 1 {
		t.Fatal("missing wakeup")
	}
	delete(b.waiters, other)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := b.poll(ctx, auth{v.Name, hash([]byte(v.Token))}, "wait", query{Timeout: 20, Limit: 1}); err != code("cancelled") {
		t.Fatal(err)
	}
	if len(b.waiters) != 0 {
		t.Fatal("leaked waiter")
	}
}
