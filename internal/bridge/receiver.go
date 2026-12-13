package bridge

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
)

type milestone struct {
	Stage string    `json:"stage"`
	At    time.Time `json:"at"`
}
type delivery struct {
	Version    int         `json:"version"`
	RequestID  string      `json:"request_id"`
	Transport  string      `json:"transport"`
	Delivery   string      `json:"delivery"`
	SessionRef string      `json:"session_ref,omitempty"`
	RunRef     string      `json:"run_ref,omitempty"`
	Events     []milestone `json:"events"`
	Status     string      `json:"status"`
	Error      code        `json:"error_code,omitempty"`
	Summary    string      `json:"summary,omitempty"`
	Truncated  bool        `json:"truncated,omitempty"`
}

func (d *delivery) stage(s string) { d.Events = append(d.Events, milestone{s, time.Now().UTC()}) }
func (d *delivery) finish(status string, reason code) {
	d.Status = status
	d.Error = reason
	d.stage(status)
}
func (d *delivery) output(s string) {
	var b boundedOutput
	b.Write([]byte(s))
	d.Summary = strings.ToValidUTF8(string(b.buf), "")
	d.Truncated = d.Truncated || b.truncated
}
func (d *delivery) confirm(session, run string) {
	d.SessionRef = hash([]byte(session))[:24]
	d.RunRef = hash([]byte(run))[:24]
	d.stage("accepted")
}

func (c *client) trusted(r agentRoute, m message) error {
	if r.From != m.From || r.From == c.Name || m.To != c.Name || m.Seq <= r.After || m.Action != routePrefix+r.Name {
		return code("not_authorized")
	}
	current, err := c.loadRoute(r.Name)
	if err != nil || current != r {
		return code("route_changed")
	}
	path, err := canonical(r.Workspace)
	if err != nil || path != r.Workspace {
		return code("workspace_mismatch")
	}
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return code("workspace_mismatch")
	}
	var list struct{ Devices []device }
	// A stalled authorization check must not inherit a file-transfer timeout.
	check := *c
	check.http = &http.Client{Timeout: min(4*time.Second, c.http.Timeout), Transport: c.http.Transport, CheckRedirect: c.http.CheckRedirect}
	if err = check.call("devices", query{}, &list); err != nil {
		return err
	}
	for _, dev := range list.Devices {
		if dev.Name == m.From && !dev.Revoked {
			return nil
		}
	}
	return code("sender_revoked")
}

func (c *client) deliver(m message, d *delivery, sidecar bool) error {
	r, err := c.loadRoute(strings.TrimPrefix(m.Action, routePrefix))
	if err == nil {
		err = c.trusted(r, m)
	}
	if err != nil {
		if retryable(err) {
			return err
		}
		d.finish("denied", failure(err))
		return nil
	}
	switch {
	case r.Session == "manual":
		d.Delivery = "manual"
		d.finish("pending_manual", "local_pickup_required")
	case sidecar != r.Desktop:
		d.finish("pending_manual", "wrong_receiver_mode")
	case r.Desktop:
		c.sendDesktop(r, m, d)
	default:
		h, e := fingerprint(r.CLI)
		if e != nil || h != r.SHA {
			d.finish("denied", "cli_changed")
			return nil
		}
		c.runAgent(r, m, d)
	}
	return nil
}

func retryable(err error) bool {
	switch failure(err) {
	case "network_error", "busy", "bad_response":
		return true
	}
	return false
}

// One receiver per local Agent address. Commit a claim before any external
// effect, and the exact final receipt before attempting network delivery.
type receiverState struct {
	After   uint64
	Claimed uint64
	Receipt delivery
}

func (s *receiverState) save(db *bolt.DB) error {
	return db.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists([]byte("receiver"))
		if err != nil {
			return err
		}
		return put(b, []byte("state"), s)
	})
}
func (s *receiverState) process(c *client, db *bolt.DB, m message, sidecar bool) error {
	if m.Kind != "request" || !routed(m.Action) {
		return nil
	}
	if _, e := os.Lstat(c.policy(m.Action)); !os.IsNotExist(e) {
		return nil
	}
	if s.Claimed == 0 {
		s.Claimed = m.Seq
		s.Receipt = delivery{Version: 1, RequestID: m.ID, Transport: "bridge", Delivery: "none", Events: []milestone{{"stored", m.At}}}
		s.Receipt.stage("received")
		if err := s.save(db); err != nil {
			return err
		}
		if err := c.deliver(m, &s.Receipt, sidecar); err != nil {
			// Only preflight network failures can release the claim for retry.
			s.Claimed = 0
			if e := s.save(db); e != nil {
				return e
			}
			return err
		}
	} else if s.Claimed != m.Seq || s.Receipt.RequestID != m.ID {
		return code("journal_mismatch")
	} else if s.Receipt.Status == "" {
		s.Receipt.finish("uncertain", "interrupted")
	}
	if err := s.save(db); err != nil {
		return err
	}
	raw, err := json.Marshal(s.Receipt)
	if err != nil {
		return err
	}
	p, done, err := buildPayload(m.From, replyID(m.Seq), string(raw), "", false)
	if err != nil {
		return err
	}
	defer done()
	p.Kind = "reply"
	p.ReplyTo = m.Seq
	_, err = c.send(p)
	if err != nil && !errors.Is(err, code("unknown_device")) {
		return err
	}
	s.Claimed = 0
	s.Receipt = delivery{}
	s.After = m.Seq
	return s.save(db)
}

func (c *client) receive(once, sidecar bool) (any, error) {
	db, err := bolt.Open(filepath.Join(c.dir, "receiver.db"), 0600, &bolt.Options{Timeout: 300 * time.Millisecond})
	if err != nil {
		return nil, code("receiver_unavailable")
	}
	defer db.Close()
	// A killed Sidecar may leave a ticket on disk. Invalidate it before
	// replaying an uncertain receipt or accepting any further deliveries.
	if _, e := os.Stat(filepath.Join(c.dir, "pickup.db")); e == nil {
		if e = c.updatePickup(func(p *pickup) error { *p = pickup{}; return nil }); e != nil {
			return nil, e
		}
	}
	var s receiverState
	if err = db.View(func(tx *bolt.Tx) error {
		if b := tx.Bucket([]byte("receiver")); b != nil {
			return json.Unmarshal(b.Get([]byte("state")), &s)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	count := 0
	backoff := time.Second
	for {
		var page struct{ Messages []message }
		q := query{Limit: 32, After: s.After, Timeout: 15}
		if once {
			q.Timeout = 0
		}
		err = c.call("wait", q, &page)
		if err == nil {
			for _, m := range page.Messages {
				if err = s.process(c, db, m, sidecar); err != nil {
					break
				}
				s.After = m.Seq
				if m.Kind == "request" && routed(m.Action) {
					count++
				}
			}
		}
		if err != nil {
			if once || !retryable(err) {
				return nil, err
			}
			time.Sleep(backoff)
			backoff = min(backoff*2, 15*time.Second)
			continue
		}
		backoff = time.Second
		if len(page.Messages) > 0 {
			if err = s.save(db); err != nil {
				return nil, err
			}
		}
		if once && len(page.Messages) < q.Limit {
			return map[string]any{"processed": count, "after": s.After}, nil
		}
	}
}
