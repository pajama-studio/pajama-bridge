package bridge

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
)

func desktopBinary(path string) (string, error) {
	p, err := canonical(path)
	if err != nil || p != path {
		return "", code("invalid_app")
	}
	switch runtime.GOOS {
	case "darwin":
		if filepath.Base(p) == "Antigravity.app" {
			return filepath.Join(p, "Contents", "MacOS", "Antigravity"), nil
		}
	case "windows":
		if strings.EqualFold(filepath.Base(p), "Antigravity.exe") {
			return p, nil
		}
	}
	return "", code("invalid_app")
}

// This optional login process starts only the pinned application. It never
// submits a prompt or advances the receiver cursor. Only the App owns agentapi.
func (c *client) wakeApp(m message) (bool, error) {
	if m.Kind != "request" || !routed(m.Action) {
		return false, nil
	}
	r, err := c.loadRoute(strings.TrimPrefix(m.Action, routePrefix))
	if err != nil || !r.Desktop || r.App == "" || r.From != m.From || m.Seq <= r.After {
		return false, nil
	}
	program, err := desktopBinary(r.App)
	if err != nil {
		return false, err
	}
	running, err := appRunning(r.App)
	if err != nil || running {
		return false, err
	}
	// A live receiver already owns the journal. Never launch on a stale
	// notification after the Sidecar has already committed its receipt.
	if _, e := os.Stat(filepath.Join(c.dir, "receiver.db")); e == nil {
		journal, e := bolt.Open(filepath.Join(c.dir, "receiver.db"), 0600, &bolt.Options{ReadOnly: true, Timeout: 100 * time.Millisecond})
		if e == bolt.ErrTimeout {
			return false, nil
		}
		if e != nil {
			return false, e
		}
		var s receiverState
		e = journal.View(func(tx *bolt.Tx) error {
			if b := tx.Bucket([]byte("receiver")); b != nil {
				return json.Unmarshal(b.Get([]byte("state")), &s)
			}
			return nil
		})
		journal.Close()
		if e != nil || s.After >= m.Seq {
			return false, e
		}
	} else if !os.IsNotExist(e) {
		return false, e
	}
	if e := c.trusted(r, m); e != nil {
		if failure(e) == "sender_revoked" || failure(e) == "route_changed" {
			return false, nil
		}
		return false, e
	}
	h, e := fingerprint(program)
	if e != nil || h != r.AppSHA {
		return false, code("app_changed")
	}
	cmd := exec.Command(program)
	if runtime.GOOS == "darwin" {
		cmd = exec.Command("/usr/bin/open", "-g", r.App)
	}
	cmd.Env = agentEnv()
	if e = cmd.Start(); e != nil {
		return false, code("app_launch_failed")
	}
	if runtime.GOOS == "darwin" {
		if e = cmd.Wait(); e != nil {
			return false, code("app_launch_failed")
		}
	} else {
		cmd.Process.Release()
	}
	return true, nil
}

func (c *client) wake(once bool) (any, error) {
	db, e := bolt.Open(filepath.Join(c.dir, "wake.db"), 0600, &bolt.Options{Timeout: 300 * time.Millisecond})
	if e != nil {
		return nil, code("wake_unavailable")
	}
	defer db.Close()
	var after uint64
	bucket, pos := []byte("wake"), []byte("after")
	e = db.Update(func(tx *bolt.Tx) error {
		b, e := tx.CreateBucketIfNotExists(bucket)
		if e != nil {
			return e
		}
		if v := b.Get(pos); v != nil {
			return json.Unmarshal(v, &after)
		}
		return nil
	})
	if e != nil {
		return nil, e
	}
	last := time.Time{}
	for {
		var page struct{ Messages []message }
		q := query{After: after, Limit: 32, Timeout: 15}
		if once {
			q.Timeout = 0
		}
		e = c.call("wait", q, &page)
		if e == nil {
			for _, m := range page.Messages {
				if time.Since(last) > 15*time.Second {
					started, err := c.wakeApp(m)
					if err != nil {
						e = err
						break
					}
					if started {
						last = time.Now()
					}
				}
				after = m.Seq
			}
		}
		if e != nil {
			if once || !retryable(e) {
				return nil, e
			}
			time.Sleep(3 * time.Second)
			continue
		}
		if len(page.Messages) > 0 {
			if e = db.Update(func(tx *bolt.Tx) error { return put(tx.Bucket(bucket), pos, after) }); e != nil {
				return nil, e
			}
		}
		if once && len(page.Messages) < q.Limit {
			return object{"after": after, "launch_requested": !last.IsZero()}, nil
		}
	}
}
