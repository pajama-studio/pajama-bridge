package bridge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
)

type stringsFlag []string

func (s *stringsFlag) String() string         { return "" }
func (s *stringsFlag) Set(value string) error { *s = append(*s, value); return nil }

type grant struct {
	From    string
	Program string
	Dir     string
	Args    []string
	Timeout int
	After   uint64
	Hash    string
}

func (c *client) policy(action string) string { return filepath.Join(c.dir, "allow-"+action+".json") }
func fingerprint(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", code("invalid_program")
	}
	ext := strings.ToLower(filepath.Ext(path))
	name := strings.ToLower(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
	switch name {
	case "bash", "zsh", "sh", "ksh", "fish", "cmd", "powershell", "pwsh", "wscript", "cscript", "osascript", "mshta", "rundll32", "env":
		return "", code("invalid_program")
	}
	if ext == ".bat" || ext == ".cmd" || ext == ".ps1" {
		return "", code("invalid_program")
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", code("invalid_program")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func (c *client) paired(name string) bool {
	var list struct{ Devices []device }
	if c.call("devices", query{}, &list) != nil {
		return false
	}
	for _, d := range list.Devices {
		if d.Name == name && !d.Revoked {
			return true
		}
	}
	return false
}
func (c *client) authorize(action string, r grant, enable, consent bool) (any, error) {
	if !namePattern.MatchString(action) {
		return nil, code("invalid_action")
	}
	path := c.policy(action)
	if !enable {
		if err := os.Remove(path); err != nil {
			return nil, code("not_registered")
		}
		return map[string]any{"removed": action}, syncDirectory(c.dir)
	}
	if routed(action) {
		return nil, code("reserved_action")
	}
	if !consent {
		return nil, code("explicit_consent_required")
	}
	if !namePattern.MatchString(r.From) || r.From == c.Name || !c.paired(r.From) {
		return nil, code("unknown_device")
	}
	if r.Timeout < 1 || r.Timeout > 60 || !filepath.IsAbs(r.Dir) {
		return nil, code("invalid_policy")
	}
	di, err := os.Lstat(r.Dir)
	if err != nil || !di.IsDir() {
		return nil, code("invalid_directory")
	}
	r.Hash, err = fingerprint(r.Program)
	if err != nil {
		return nil, err
	}
	// A newly granted capability never applies to old requests.
	var latest struct{ Next uint64 }
	if err := c.call("history", query{Latest: true, Limit: 1}, &latest); err != nil {
		return nil, err
	}
	r.After = latest.Next
	data, _ := json.Marshal(r)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if os.IsExist(err) {
		return nil, code("already_registered")
	}
	if err != nil {
		return nil, err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		os.Remove(path)
		return nil, err
	}
	return map[string]any{"allowed": action, "from": r.From, "after": r.After, "timeout": r.Timeout}, syncDirectory(c.dir)
}

type boundedOutput struct {
	buf       []byte
	truncated bool
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	n := min(len(p), 4096-len(b.buf))
	b.buf = append(b.buf, p[:n]...)
	b.truncated = b.truncated || n < len(p)
	return len(p), nil
}

type outcome struct {
	Status    string `json:"status"`
	Output    string `json:"output,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}

func (c *client) execute(m message) outcome {
	denied := outcome{Status: "denied"}
	if m.Kind != "request" || !namePattern.MatchString(m.Action) || m.To != c.Name {
		return denied
	}
	path := c.policy(m.Action)
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() {
		return denied
	}
	raw, err := os.ReadFile(path)
	var r grant
	if err != nil || json.Unmarshal(raw, &r) != nil || r.From != m.From || r.Timeout < 1 || r.Timeout > 60 || m.Seq <= r.After || !filepath.IsAbs(r.Dir) {
		return denied
	}
	h, err := fingerprint(r.Program)
	if err != nil || h != r.Hash || !c.paired(m.From) {
		return denied
	}
	if current, err := os.Stat(path); err != nil || !os.SameFile(st, current) {
		return denied
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(r.Timeout)*time.Second)
	defer cancel()
	// No field of m supplies a program, argument, environment, cwd or stdin.
	cmd := exec.CommandContext(ctx, r.Program, r.Args...)
	cmd.Dir = r.Dir
	cmd.Env = []string{}
	cmd.WaitDelay = time.Second
	var output boundedOutput
	cmd.Stdout = &output
	err = cmd.Run()
	status := "completed"
	if ctx.Err() != nil {
		status = "timeout"
	} else if err != nil {
		status = "failed"
	}
	return outcome{status, strings.ToValidUTF8(string(output.buf), "�"), output.truncated}
}

// Exclusive journal. The claim is durable before invocation. After a crash
// an unfinished claim returns "uncertain" rather than re-running a process.
func (c *client) worker(once, consent bool) (any, error) {
	if !consent {
		return nil, code("explicit_consent_required")
	}
	db, err := bolt.Open(filepath.Join(c.dir, "worker.db"), 0600, &bolt.Options{Timeout: time.Second})
	if err != nil {
		return nil, code("worker_unavailable")
	}
	defer db.Close()
	var after uint64
	bucket := []byte("worker")
	pos := []byte("after")
	err = db.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists(bucket)
		if err == nil {
			json.Unmarshal(b.Get(pos), &after)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	handled := 0
receive:
	for {
		var page struct{ Messages []message }
		q := query{After: after, Timeout: 15, Limit: 50}
		if once {
			q.Timeout = 0
		}
		if err := c.call("wait", q, &page); err != nil {
			if !once && retryable(err) {
				time.Sleep(3 * time.Second)
				continue
			}
			return nil, err
		}
		for _, m := range page.Messages {
			if m.Kind == "request" && m.Action != "" {
				if routed(m.Action) {
					// Never acquire a routed job. Preserve explicitly registered legacy grants.
					if _, e := os.Lstat(c.policy(m.Action)); os.IsNotExist(e) {
						after = m.Seq
						continue
					}
				}
				var result outcome
				fresh := false
				err := db.Update(func(tx *bolt.Tx) error {
					b := tx.Bucket(bucket)
					if data := b.Get(key(m.Seq)); data != nil {
						return json.Unmarshal(data, &result)
					}
					fresh = true
					return put(b, key(m.Seq), outcome{Status: "uncertain"})
				})
				if err != nil {
					return nil, err
				}
				if fresh {
					result = c.execute(m)
					if err := db.Update(func(tx *bolt.Tx) error { return put(tx.Bucket(bucket), key(m.Seq), result) }); err != nil {
						return nil, err
					}
				}
				raw, _ := json.Marshal(result)
				p, closeFile, err := buildPayload(m.From, "action-"+strconv.FormatUint(m.Seq, 10), string(raw), "", false)
				if err != nil {
					return nil, err
				}
				p.Kind = "reply"
				p.ReplyTo = m.Seq
				_, err = c.send(p)
				closeFile()
				if err != nil && err != code("unknown_device") {
					// Leave the cursor before this request. The next pass
					// reuses its journaled outcome and stable reply ID.
					if !once && retryable(err) {
						time.Sleep(3 * time.Second)
						continue receive
					}
					return nil, err
				}
				handled++
			}
			after = m.Seq
		}
		if len(page.Messages) > 0 {
			if err := db.Update(func(tx *bolt.Tx) error { return put(tx.Bucket(bucket), pos, after) }); err != nil {
				return nil, err
			}
		}
		if once && len(page.Messages) < q.Limit {
			return map[string]any{"processed": handled, "after": after}, nil
		}
	}
}
