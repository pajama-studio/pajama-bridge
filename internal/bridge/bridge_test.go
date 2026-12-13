package bridge

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

func TestBoundaries(t *testing.T) {
	for _, s := range []string{"", "..", "CON.txt", "nul", "c:foo", "COM¹", "aux .a", "Lpt9.foo", "a/b", "a\\b", ".profile", " x", "x.", "x ", "a\u202eb", "a\x00b", strings.Repeat("a", 221)} {
		if validFile(s) {
			t.Errorf("accepted %q", s)
		}
	}
	if !validFile("样品 02.bin") {
		t.Fatal("unicode")
	}
	for _, s := range []string{"0.0.0.0:5", "[::]:80", "example.com:443", "8.8.8.8:80", "127.0.0.1:0"} {
		if validAddr(s) {
			t.Fatal(s)
		}
	}
}
func TestLoopback(t *testing.T) {
	if _, err := selfTest(); err != nil {
		t.Fatal(err)
	}
}
func fixture(t *testing.T) (*mailbox, identity, *client) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "host")
	v, err := initHost(dir, ln.Addr().String(), "host")
	if err != nil {
		t.Fatal(err)
	}
	db, err := openStore(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	b, err := newMailbox(db, dir)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: b, ReadHeaderTimeout: time.Second, ErrorLog: log.New(io.Discard, "", 0)}
	go srv.Serve(tls.NewListener(ln, hostTLS(v)))
	t.Cleanup(func() { srv.Close() })
	c := newClient(dir, v)
	t.Cleanup(c.http.CloseIdleConnections)
	return b, v, c
}
func TestAdversarialInput(t *testing.T) {
	b, v, c := fixture(t)
	expired := secret()
	err := b.db.Update(func(tx *bolt.Tx) error {
		return put(tx.Bucket(invites), []byte("peer"), invitation{"peer", time.Now().Unix() - 1, hash([]byte(expired))})
	})
	if err != nil {
		t.Fatal(err)
	}
	peer := newClient(c.dir, identity{Address: v.Address, Name: "peer", Token: secret(), Pin: v.Pin})
	defer peer.http.CloseIdleConnections()
	var result any
	if peer.call("pair", query{Secret: expired}, &result) != code("invalid_invite") {
		t.Fatal("expired invite accepted")
	}
	if peer.call("devices", query{}, &result) != code("unauthorized") {
		t.Fatal("bad token")
	}
	bad := v
	bad.Token = secret()
	invalid := newClient(c.dir, bad)
	defer invalid.http.CloseIdleConnections()
	if invalid.call("devices", query{}, &result) != code("unauthorized") {
		t.Fatal("forged known device")
	}
	plain := httptest.NewRequest("POST", "http://localhost/v1/inbox", nil)
	if _, err := b.handle(httptest.NewRecorder(), plain); err == nil {
		t.Fatal("plaintext")
	}
	for _, input := range []string{"bad", "ab", "abcdef"} {
		m := metadata{ID: "abc", To: v.Name, File: "a.txt", SHA: hash([]byte("abc")), Size: 3}
		r := httptest.NewRequest("POST", "https://localhost/v1/send", strings.NewReader(input))
		r.ContentLength = 3
		r.Header.Set(metaHeader, encodeMeta(m))
		if _, err := b.receive(auth{v.Name, hash([]byte(v.Token))}, r); err != code("integrity_error") {
			t.Fatal(err)
		}
	}
	files, _ := os.ReadDir(b.dir)
	if len(files) != 0 {
		t.Fatal("partial objects")
	}
	var page struct{ Messages []message }
	if c.call("history", query{Limit: 1}, &page) != nil || len(page.Messages) > 0 {
		t.Fatal("ghost message")
	}
	p := payload{metadata{ID: "request", To: "host", File: "x.bin", Size: 3, SHA: hash([]byte("abc"))}, strings.NewReader("abc")}
	m, err := c.send(p)
	if err != nil {
		t.Fatal(err)
	}
	files, _ = os.ReadDir(b.dir)
	if err := os.WriteFile(filepath.Join(b.dir, files[0].Name()), []byte("bad"), 0600); err != nil {
		t.Fatal(err)
	}
	dst := t.TempDir()
	if _, err := c.get(m.Seq, dst); err != code("integrity_error") {
		t.Fatal("bad download", err)
	}
	files, _ = os.ReadDir(dst)
	if len(files) != 0 {
		t.Fatal("partial download")
	}
}
func TestOrphansAndPermissions(t *testing.T) {
	b, _, c := fixture(t)
	orphan := filepath.Join(b.dir, secret()+".blob")
	if err := os.WriteFile(orphan, []byte("unfinished"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := prepare(b.db, b.dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Fatal("orphan not collected")
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(c.dir, 0755); err != nil {
			t.Fatal(err)
		}
		if _, err := loadIdentity(c.dir); err != code("insecure_home") {
			t.Fatal("unsafe directory")
		}
	}
}

// Set BRIDGE_SOAK_SECONDS to opt into an extended resource test. Measure
// after quiescence and GC, including both the HTTPS clients and the mailbox.
func TestSoak(t *testing.T) {
	seconds, _ := strconv.Atoi(os.Getenv("BRIDGE_SOAK_SECONDS"))
	if seconds <= 0 {
		t.Skip("set BRIDGE_SOAK_SECONDS")
	}
	b, v, c := fixture(t)
	start := time.Now()
	data := bytes.Repeat([]byte("x"), 262145)
	var total, files int
	for round := 0; round == 0 || time.Since(start) < time.Duration(seconds)*time.Second; round++ {
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				client := newClient(c.dir, v)
				defer client.http.CloseIdleConnections()
				for k := 0; k < 20; k++ {
					p := payload{metadata{ID: secret(), To: "host", Size: 2, SHA: hash([]byte("ok"))}, strings.NewReader("ok")}
					if i == 0 && k == 0 {
						p = payload{metadata{ID: secret(), To: "host", File: "sample.bin", Size: int64(len(data)), SHA: hash(data)}, bytes.NewReader(data)}
					}
					m, err := client.send(p)
					if err != nil {
						t.Error(err)
						return
					}
					if m.File != "" {
						dst := t.TempDir()
						if _, err := client.get(m.Seq, dst); err != nil {
							t.Error(err)
							return
						}
						os.Remove(filepath.Join(dst, m.File))
					}
					var page json.RawMessage
					if err := client.call("inbox", query{Limit: 1, Latest: true}, &page); err != nil {
						t.Error(err)
						return
					}
				}
			}(i)
		}
		wg.Wait()
		if t.Failed() {
			return
		}
		total += 160
		files++
		time.Sleep(80 * time.Millisecond)
		runtime.GC()
		var mem runtime.MemStats
		runtime.ReadMemStats(&mem)
		fd, _ := os.ReadDir("/dev/fd")
		t.Logf("elapsed=%.1f messages=%d files=%d heap=%d goroutines=%d fd=%d readers=%d", time.Since(start).Seconds(), total, files, mem.HeapAlloc, runtime.NumGoroutine(), len(fd), b.db.Stats().OpenTxN)
	}
}
