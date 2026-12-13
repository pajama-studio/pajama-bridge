package bridge

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/term"
)

type client struct {
	identity
	http *http.Client
	dir  string
}

func newClient(dir string, v identity) *client {
	tr := &http.Transport{
		TLSClientConfig:     v.clientTLS(),
		DialContext:         (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
		TLSHandshakeTimeout: 5 * time.Second,
		DisableCompression:  true,
	}
	return &client{v, &http.Client{Timeout: 4 * time.Minute, Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, dir}
}
func (c *client) request(op string, src io.Reader, length int64, header string) (*http.Response, error) {
	if length == 0 {
		src = http.NoBody
	}
	req, err := http.NewRequest("POST", "https://"+c.Address+prefix+op, src)
	if err != nil {
		return nil, code("invalid_config")
	}
	req.ContentLength = length
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Bridge-Device", c.Name)
	if header != "" {
		req.Header.Set(metaHeader, header)
	}
	res, err := c.http.Do(req)
	if err != nil {
		if errors.Is(err, code("untrusted_server")) {
			return nil, code("untrusted_server")
		}
		return nil, code("network_error")
	}
	if res.StatusCode != 200 {
		defer res.Body.Close()
		var obj struct{ Error code }
		if json.NewDecoder(io.LimitReader(res.Body, 2048)).Decode(&obj) != nil || !namePattern.MatchString(string(obj.Error)) {
			return nil, code("server_error")
		}
		return nil, obj.Error
	}
	return res, nil
}
func decode(res *http.Response, out any) error {
	defer res.Body.Close()
	if err := json.NewDecoder(io.LimitReader(res.Body, 48<<20)).Decode(out); err != nil {
		return code("bad_response")
	}
	return nil
}
func (c *client) call(op string, q query, out any) error {
	data, _ := json.Marshal(q)
	res, err := c.request(op, bytes.NewReader(data), int64(len(data)), "")
	if err != nil {
		return err
	}
	return decode(res, out)
}
func (c *client) invite(name string) (any, error) {
	var result struct {
		Expires int64
		Secret  string
	}
	if err := c.call("invite", query{Name: name}, &result); err != nil {
		return nil, err
	}
	return map[string]any{"invite": strings.Join([]string{"pb1", c.Address, name, c.Pin, result.Secret}, "/"), "expires": result.Expires}, nil
}
func readInvite() (string, error) {
	fd := int(os.Stdin.Fd())
	var data []byte
	var err error
	if term.IsTerminal(fd) {
		os.Stderr.WriteString("Invitation (hidden): ")
		data, err = term.ReadPassword(fd)
		os.Stderr.WriteString("\n")
	} else {
		data, err = io.ReadAll(io.LimitReader(os.Stdin, 512))
	}
	if err != nil || len(data) >= 512 {
		return "", code("invalid_invite")
	}
	return strings.TrimSpace(string(data)), nil
}
func pair(dir, agent, raw string) (identity, error) {
	return setup(dir, func() (identity, error) {
		var err error
		if raw == "" {
			raw, err = readInvite()
		}
		if err != nil {
			return identity{}, err
		}
		p := strings.Split(raw, "/")
		if len(p) != 5 || agent != "" && p[2] != agent || p[0] != "pb1" || !validAddr(p[1]) || !namePattern.MatchString(p[2]) || !shaPattern.MatchString(p[3]) || !shaPattern.MatchString(p[4]) {
			return identity{}, code("invalid_invite")
		}
		v := identity{Address: p[1], Name: p[2], Pin: p[3], Token: secret()}
		var resp struct{ Name string }
		if err := newClient(dir, v).call("pair", query{Secret: p[4]}, &resp); err != nil {
			return v, err
		}
		if resp.Name != v.Name {
			return v, code("bad_response")
		}
		return v, nil
	})
}

// A payload can be streamed repeatedly without handing ownership of the
// underlying file to net/http.
type payload struct {
	metadata
	source io.ReaderAt
}

func (p payload) reader() io.Reader { return io.NewSectionReader(p.source, 0, p.Size) }
func buildPayload(to, id, text, path string, isFile bool) (payload, func(), error) {
	closeFile := func() {}
	p := payload{metadata: metadata{To: to, ID: id}}
	if !isFile {
		if text == "-" {
			raw, err := io.ReadAll(io.LimitReader(os.Stdin, maxText+1))
			if err != nil {
				return p, closeFile, code("read_failed")
			}
			text = string(raw)
		}
		if len(text) > maxText {
			return p, closeFile, code("too_large")
		}
		if strings.TrimSpace(text) == "" || !utf8.ValidString(text) {
			return p, closeFile, code("invalid_text")
		}
		p.Size = int64(len(text))
		p.SHA = hash([]byte(text))
		p.source = strings.NewReader(text)
	} else {
		p.File = filepath.Base(path)
		if !validFile(p.File) {
			return p, closeFile, code("unsafe_filename")
		}
		st, err := os.Lstat(path)
		if err != nil || !st.Mode().IsRegular() {
			return p, closeFile, code("invalid_file")
		}
		if st.Size() > maxFile {
			return p, closeFile, code("too_large")
		}
		f, err := os.Open(path)
		if err != nil {
			return p, closeFile, code("read_failed")
		}
		closeFile = func() { f.Close() }
		h := sha256.New()
		n, err := io.Copy(h, io.LimitReader(f, maxFile+1))
		if err != nil || n != st.Size() {
			return p, closeFile, code("file_changed")
		}
		p.Size = n
		p.SHA = hex.EncodeToString(h.Sum(nil))
		p.source = f
	}
	return p, closeFile, p.check()
}
func (c *client) send(p payload) (message, error) {
	var m message
	for i := 0; ; i++ {
		res, err := c.request("send", p.reader(), p.Size, encodeMeta(p.metadata))
		if err == code("busy") && i < 6 {
			time.Sleep((50 * time.Millisecond) << i)
			continue
		}
		if err != nil {
			return m, err
		}
		if err := decode(res, &m); err != nil {
			return m, err
		}
		if m.metadata != p.metadata || m.From != c.Name || m.Seq == 0 {
			return m, code("bad_response")
		}
		return m, nil
	}
}
func (c *client) get(seq uint64, dir string) (any, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, code("invalid_directory")
	}
	defer root.Close()
	data, _ := json.Marshal(query{Seq: seq})
	res, err := c.request("get", bytes.NewReader(data), int64(len(data)), "")
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	m, err := decodeMeta(res.Header.Get(metaHeader))
	if err != nil || m.File == "" || m.Size != res.ContentLength {
		return nil, code("bad_response")
	}
	temp := ".bridge-" + secret()
	f, err := root.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	defer root.Remove(temp)
	err = verifyCopy(f, res.Body, m)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return nil, err
	}
	// Link publishes a complete file atomically and never replaces any destination.
	if err := root.Link(temp, m.File); err != nil {
		if os.IsExist(err) {
			return nil, code("file_exists")
		}
		return nil, code("publish_failed")
	}
	return map[string]any{"seq": seq, "file": m.File, "size": m.Size, "sha256": m.SHA}, nil
}
func (c *client) enqueue(p payload) (any, error) {
	path := filepath.Join(c.dir, hash([]byte(p.ID))+".queue")
	f, err := os.CreateTemp(c.dir, "pending-")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(encodeMeta(p.metadata) + "\n")
	if err == nil {
		err = verifyCopy(f, p.reader(), p.metadata)
	}
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return nil, err
	}
	if err := os.Link(f.Name(), path); err != nil {
		if os.IsExist(err) {
			return nil, code("already_queued")
		}
		return nil, err
	}
	if err := syncDirectory(c.dir); err != nil {
		return nil, err
	}
	return map[string]any{"queued": true, "id": p.ID, "to": p.To}, nil
}
func (c *client) flushOne(path string) (message, error) {
	var zero message
	f, err := os.Open(path)
	if err != nil {
		return zero, err
	}
	defer f.Close()
	line, err := bufio.NewReader(f).ReadSlice('\n')
	if err != nil {
		return zero, code("invalid_queue")
	}
	m, err := decodeMeta(string(line[:len(line)-1]))
	st, statErr := f.Stat()
	if err != nil || statErr != nil || st.Size() != int64(len(line))+m.Size || filepath.Base(path) != hash([]byte(m.ID))+".queue" {
		return zero, code("invalid_queue")
	}
	p := payload{m, io.NewSectionReader(f, int64(len(line)), m.Size)}
	if err := verifyCopy(io.Discard, p.reader(), m); err != nil {
		return zero, err
	}
	return c.send(p)
}
func (c *client) flush() (any, error) {
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		return nil, err
	}
	sent := []uint64{}
	failed := map[string]code{}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".queue") {
			continue
		}
		path := filepath.Join(c.dir, e.Name())
		m, err := c.flushOne(path)
		if err == nil {
			sent = append(sent, m.Seq)
			err = os.Remove(path)
		}
		if err != nil && !os.IsNotExist(err) {
			failed[e.Name()] = failure(err)
		}
	}
	report := map[string]any{"sent": sent, "failed": failed}
	if len(failed) > 0 {
		return report, code("sync_incomplete")
	}
	return report, nil
}

// A watch cursor advances only after each successful stdout write. Callers
// persist their own last processed sequence to support at-least-once delivery.
func (c *client) watch(q query, autoSync bool) error {
	if q.Timeout < 1 {
		return code("invalid_query")
	}
	delay := time.Second
	encoder := json.NewEncoder(os.Stdout)
	for {
		if autoSync {
			report, err := c.flush()
			if err != nil && err != code("sync_incomplete") {
				return err
			}
			result := report.(map[string]any)
			if err != nil {
				result["error"] = failure(err)
			}
			if err != nil || len(result["sent"].([]uint64)) > 0 {
				if encoder.Encode(report) != nil {
					return code("output_closed")
				}
			}
		}
		var page struct {
			Messages []message `json:"messages"`
			Next     uint64    `json:"next"`
		}
		if err := c.call("wait", q, &page); err != nil {
			if err != code("busy") && err != code("network_error") && err != code("bad_response") {
				return err
			}
			time.Sleep(delay)
			delay = min(15*time.Second, 2*delay)
			continue
		}
		delay = time.Second
		if len(page.Messages) > 0 {
			if encoder.Encode(page) != nil {
				return code("output_closed")
			}
			q.After = page.Next
		}
	}
}
