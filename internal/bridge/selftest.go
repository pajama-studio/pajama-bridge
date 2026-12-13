package bridge

import (
	"crypto/tls"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Run a real TLS exchange without opening the user's mailbox or a LAN port.
func selfTest() (any, error) {
	dir, err := os.MkdirTemp("", "bridge-check-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	home := filepath.Join(dir, "host")
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, code("listen_failed")
	}
	defer ln.Close()
	v, err := initHost(home, ln.Addr().String(), "host")
	if err != nil {
		return nil, err
	}
	db, err := openStore(home, false)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	box, err := newMailbox(db, home)
	if err != nil {
		return nil, err
	}
	srv := &http.Server{Handler: box, ReadTimeout: 10 * time.Second, ErrorLog: log.New(io.Discard, "", 0)}
	go srv.Serve(tls.NewListener(ln, hostTLS(v)))
	defer srv.Close()
	host := newClient(home, v)
	defer host.http.CloseIdleConnections()
	var invite struct{ Secret string }
	if err := host.call("invite", query{Name: "peer"}, &invite); err != nil {
		return nil, err
	}
	peer := newClient(dir, identity{Address: v.Address, Pin: v.Pin, Name: "peer", Token: secret()})
	defer peer.http.CloseIdleConnections()
	var result map[string]any
	if err := peer.call("pair", query{Secret: invite.Secret}, &result); err != nil {
		return nil, err
	}
	const data = "Pajama Bridge\x00自检"
	for _, c := range []*client{peer, host} {
		dest := host
		name := "自检.bin"
		if c == host {
			dest = peer
			name = ""
		}
		p := payload{metadata{ID: secret(), To: dest.Name, Size: int64(len(data)), SHA: hash([]byte(data)), File: name}, strings.NewReader(data)}
		m, err := c.send(p)
		if err != nil {
			return nil, err
		}
		var page struct{ Messages []message }
		if err := dest.call("inbox", query{Limit: 1}, &page); err != nil {
			return nil, err
		}
		if len(page.Messages) != 1 || page.Messages[0] != m {
			return nil, code("integrity_error")
		}
		if name != "" {
			if _, err := dest.get(m.Seq, dir); err != nil {
				return nil, err
			}
		}
	}
	return map[string]any{"ok": true, "version": version, "scope": "loopback TLS, pairing, message, file, SHA-256"}, nil
}
