package bridge

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	bolt "go.etcd.io/bbolt"
)

const prefix = "/v1/"
const metaHeader = "Bridge-Meta"

type query struct {
	ReplyTo uint64 `json:"reply_to,omitempty"`
	Latest  bool   `json:"latest,omitempty"`
	Name    string `json:"name,omitempty"`
	Secret  string `json:"secret,omitempty"`
	Peer    string `json:"peer,omitempty"`
	Before  uint64 `json:"before,omitempty"`
	After   uint64 `json:"after,omitempty"`
	Limit   int    `json:"limit,omitempty"`
	Timeout int    `json:"timeout,omitempty"`
	Seq     uint64 `json:"seq,omitempty"`
}
type mailbox struct {
	db      *bolt.DB
	pending *textBatch
	flush   sync.Mutex
	dir     string
	uploads chan struct{}
	mu      sync.Mutex
	waiters map[chan struct{}]string
}

// A buffered signal covers the interval between the read snapshot and
// select. Multiple commits can be satisfied by one fresh snapshot.
func (b *mailbox) notify(recipient string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for signal, name := range b.waiters {
		if name == recipient {
			select {
			case signal <- struct{}{}:
			default:
			}
		}
	}
}
func start(dir string, v identity) error {
	if len(v.Key) != ed25519.PrivateKeySize || hash(v.Cert) != v.Pin {
		return code("not_host")
	}
	db, err := openStore(dir, false)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := db.View(func(tx *bolt.Tx) error { return (auth{v.Name, hash([]byte(v.Token))}).verify(tx, true) }); err != nil {
		return err
	}
	b, err := newMailbox(db, dir)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp4", v.Address)
	if err != nil {
		return code("listen_failed")
	}
	return serve(b, v, ln)
}
func newMailbox(db *bolt.DB, dir string) (*mailbox, error) {
	stage := filepath.Join(dir, "objects")
	if err := prepare(db, stage); err != nil {
		return nil, err
	}
	db.MaxBatchDelay = 3 * time.Millisecond
	b := &mailbox{db: db, dir: stage, uploads: make(chan struct{}, 3), waiters: make(map[chan struct{}]string)}
	return b, nil
}
func hostTLS(v identity) *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{{Certificate: [][]byte{v.Cert}, PrivateKey: ed25519.PrivateKey(v.Key)}}}
}
func serve(b *mailbox, v identity, ln net.Listener) error {
	cfg := hostTLS(v)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	srv := &http.Server{Handler: b, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 2 * time.Minute, WriteTimeout: 4 * time.Minute, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 8192, ErrorLog: log.New(io.Discard, "", 0), BaseContext: func(net.Listener) context.Context { return ctx }}
	stopped := make(chan struct{})
	go func() {
		<-ctx.Done()
		timeout, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if srv.Shutdown(timeout) != nil {
			srv.Close()
		}
		close(stopped)
	}()
	emit(map[string]any{"ready": true, "address": v.Address, "name": v.Name})
	err := srv.Serve(tls.NewListener(ln, cfg))
	stop()
	<-stopped
	if err != http.ErrServerClosed {
		return code("server_error")
	}
	return nil
}
func (b *mailbox) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	obj, err := b.handle(w, r)
	if err != nil {
		c := failure(err)
		status := http.StatusBadRequest
		switch c {
		case "unauthorized", "invalid_invite":
			status = 401
		case "forbidden":
			status = 403
		case "not_found":
			status = 404
		case "id_conflict", "name_taken":
			status = 409
		case "too_large":
			status = 413
		case "busy":
			status = 429
		case "storage_error":
			status = 500
		}
		w.WriteHeader(status)
		obj = map[string]any{"error": c}
	}
	if obj != nil {
		data, err := json.Marshal(obj)
		if err == nil {
			w.Write(append(data, '\n'))
		}
	}
}
func (b *mailbox) handle(w http.ResponseWriter, r *http.Request) (any, error) {
	if r.Method != "POST" || r.TLS == nil || !strings.HasPrefix(r.URL.Path, prefix) {
		return nil, code("invalid_request")
	}
	op := strings.TrimPrefix(r.URL.Path, prefix)
	name := r.Header.Get("Bridge-Device")
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !namePattern.MatchString(name) || !shaPattern.MatchString(token) {
		return nil, code("unauthorized")
	}
	a := auth{name, hash([]byte(token))}
	if op != "pair" {
		if err := b.db.View(func(tx *bolt.Tx) error { return a.verify(tx, false) }); err != nil {
			return nil, err
		}
	}
	if op == "send" {
		return b.receive(a, r)
	}
	var q query
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2048))
	if err != nil || json.Unmarshal(data, &q) != nil {
		return nil, code("invalid_request")
	}
	var out any
	switch op {
	case "pair":
		err = b.db.Update(func(tx *bolt.Tx) error { return redeem(tx, a, q.Secret) })
		out = map[string]any{"name": a.name}
	case "invite", "revoke", "devices":
		fn := b.db.Update
		if op == "devices" {
			fn = b.db.View
		}
		err = fn(func(tx *bolt.Tx) error {
			var e error
			out, e = manage(tx, a, op, q.Name, secret())
			return e
		})
		if err == nil && op == "revoke" {
			b.notify(q.Name)
		}
	case "inbox", "history", "wait":
		return b.poll(r.Context(), a, op, q)
	case "get":
		return b.download(w, a, q.Seq)
	default:
		return nil, code("invalid_request")
	}
	return out, err
}
func (b *mailbox) poll(ctx context.Context, a auth, op string, q query) (any, error) {
	if q.Before != 0 && op != "history" {
		return nil, code("invalid_query")
	}
	if q.Limit < 1 || q.Limit > 100 || q.Timeout < 0 || q.Timeout > 120 || q.Peer != "" && !namePattern.MatchString(q.Peer) {
		return nil, code("invalid_query")
	}
	var signal chan struct{}
	var deadline <-chan time.Time
	if op == "wait" && q.Timeout > 0 {
		signal = make(chan struct{}, 1)
		b.mu.Lock()
		if len(b.waiters) >= 64 {
			b.mu.Unlock()
			return nil, code("busy")
		}
		b.waiters[signal] = a.name
		b.mu.Unlock()
		defer func() {
			b.mu.Lock()
			delete(b.waiters, signal)
			b.mu.Unlock()
		}()
		timer := time.NewTimer(time.Duration(q.Timeout) * time.Second)
		defer timer.Stop()
		deadline = timer.C
	}
	for {
		var rows []message
		err := b.db.View(func(tx *bolt.Tx) error {
			var err error
			rows, err = list(tx, a, op != "history", q)
			return err
		})
		if err != nil {
			return nil, err
		}
		if len(rows) > 0 || deadline == nil {
			next := q.After
			if len(rows) > 0 {
				next = rows[len(rows)-1].Seq
			}
			page := map[string]any{"messages": rows, "next": next}
			if q.Before != 0 {
				// Old hosts ignore unknown query fields. Echo the cursor so
				// clients can reject an unrelated page instead of looping.
				page["before"] = q.Before
			}
			return page, nil
		}
		select {
		case <-signal:
		case <-deadline:
			deadline = nil
		case <-ctx.Done():
			return nil, code("cancelled")
		}
	}
}
func encodeMeta(m metadata) string {
	data, _ := json.Marshal(m)
	return base64.RawURLEncoding.EncodeToString(data)
}
func decodeMeta(s string) (metadata, error) {
	var m metadata
	data, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || len(data) > 2048 || !utf8.Valid(data) || json.Unmarshal(data, &m) != nil {
		return m, code("invalid_request")
	}
	return m, m.check()
}
func verifyCopy(dst io.Writer, src io.Reader, m metadata) error {
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, h), io.LimitReader(src, m.Size+1))
	if err != nil || n != m.Size || hex.EncodeToString(h.Sum(nil)) != m.SHA {
		return code("integrity_error")
	}
	return nil
}

// Text arriving during a durable commit joins the next transaction. The
// first sender starts immediately. No timer or background goroutine is needed.
type textBatch struct {
	writes []func(*bolt.Tx) error
	done   chan struct{}
	err    error
	split  bool
}

func (b *mailbox) writeText(fn func(*bolt.Tx) error) error {
	b.mu.Lock()
	group := b.pending
	leader := group == nil
	if leader {
		group = &textBatch{done: make(chan struct{})}
		b.pending = group
	}
	group.writes = append(group.writes, fn)
	if len(group.writes) == 64 {
		b.pending = nil
	}
	b.mu.Unlock()

	if leader {
		b.flush.Lock()
		b.mu.Lock()
		if b.pending == group {
			b.pending = nil
		}
		b.mu.Unlock()
		group.err = b.db.Update(func(tx *bolt.Tx) error {
			for _, write := range group.writes {
				if err := write(tx); err != nil {
					// Abort this group, then let bbolt isolate a bad request.
					group.split = len(group.writes) > 1
					return err
				}
			}
			return nil
		})
		b.flush.Unlock()
		close(group.done)
	} else {
		<-group.done
	}
	if group.split {
		return b.db.Batch(fn)
	}
	return group.err
}

func (b *mailbox) receive(a auth, r *http.Request) (any, error) {
	m, err := decodeMeta(r.Header.Get(metaHeader))
	if err != nil {
		return nil, err
	}
	if r.ContentLength != m.Size {
		return nil, code("size_mismatch")
	}
	var object string
	var keep bool
	var buf bytes.Buffer
	if m.File == "" {
		if err := verifyCopy(&buf, r.Body, m); err != nil {
			return nil, err
		}
		if !utf8.Valid(buf.Bytes()) || len(bytes.TrimSpace(buf.Bytes())) == 0 {
			return nil, code("invalid_text")
		}
	} else {
		select {
		case b.uploads <- struct{}{}:
			defer func() { <-b.uploads }()
		default:
			return nil, code("busy")
		}
		object = secret() + ".blob"
		path := filepath.Join(b.dir, object)
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return nil, err
		}
		defer func() {
			if !keep {
				os.Remove(path)
			}
		}()
		err = verifyCopy(file, r.Body, m)
		if err == nil {
			err = file.Sync()
		}
		if e := file.Close(); err == nil {
			err = e
		}
		if err != nil {
			return nil, err
		}
		if err := syncDirectory(b.dir); err != nil {
			return nil, err
		}
	}
	var out message
	write := b.db.Update
	if m.File == "" {
		write = b.writeText
	}
	err = write(func(tx *bolt.Tx) error {
		var e error
		out, e = commit(tx, a, m, buf.String(), object)
		if e == nil && object != "" {
			keep = string(tx.Bucket(blobs).Get(key(out.Seq))) == object
		}
		return e
	})
	if err == nil {
		b.notify(m.To)
	}
	return out, err
}
func (b *mailbox) download(w http.ResponseWriter, a auth, n uint64) (any, error) {
	var m message
	var object string
	err := b.db.View(func(tx *bolt.Tx) error {
		if err := a.verify(tx, false); err != nil {
			return err
		}
		var e error
		m, e = findMessage(tx, n)
		object = string(tx.Bucket(blobs).Get(key(n)))
		if e != nil || m.File == "" || m.From != a.name && m.To != a.name {
			return code("not_found")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	var f *os.File
	if object != "" {
		if !validObject(object) {
			return nil, code("corrupt_data")
		}
		f, err = os.Open(filepath.Join(b.dir, object))
		if err != nil {
			return nil, code("corrupt_data")
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || info.Size() != m.Size {
			return nil, code("corrupt_data")
		}
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", fmt.Sprint(m.Size))
	w.Header().Set(metaHeader, encodeMeta(m.metadata))
	w.WriteHeader(200)
	buf := make([]byte, chunkSize)
	for pos := int64(0); pos < m.Size; pos += chunkSize {
		if f != nil {
			if b.db.View(func(tx *bolt.Tx) error { return a.verify(tx, false) }) != nil {
				panic(http.ErrAbortHandler)
			}
			part := buf[:min(int64(chunkSize), m.Size-pos)]
			if _, err := io.ReadFull(f, part); err != nil {
				panic(http.ErrAbortHandler)
			}
			if _, err := w.Write(part); err != nil {
				panic(http.ErrAbortHandler)
			}
		} else if err := readChunk(b.db, a, n, pos, w); err != nil {
			panic(http.ErrAbortHandler)
		}
	}
	return nil, nil
}
