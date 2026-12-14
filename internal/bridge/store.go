package bridge

import (
	"bytes"
	"crypto/subtle"
	"encoding/binary"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	bolt "go.etcd.io/bbolt"
)

var (
	routing  = []byte("routing-v1")
	devices  = []byte("devices")
	invites  = []byte("invites")
	messages = []byte("messages")
	dedup    = []byte("dedup")
	blobs    = []byte("blobs")
)

type device struct {
	Name    string `json:"name"`
	Admin   bool   `json:"admin"`
	Revoked bool   `json:"revoked"`
	Digest  string `json:"digest,omitempty"`
}
type invitation struct {
	Name    string `json:"name"`
	Expires int64  `json:"expires"`
	Digest  string `json:"digest"`
}
type metadata struct {
	Kind    string `json:"kind,omitempty"`
	ReplyTo uint64 `json:"reply_to,omitempty"`
	Action  string `json:"action,omitempty"`
	ID      string `json:"id"`
	To      string `json:"to"`
	File    string `json:"file,omitempty"`
	Size    int64  `json:"size"`
	SHA     string `json:"sha256"`
}

func (m metadata) check() error {
	switch m.Kind {
	case "", "request", "reply":
	default:
		return code("invalid_request")
	}
	if m.Action != "" && (m.Kind != "request" || !namePattern.MatchString(m.Action)) {
		return code("invalid_request")
	}
	if (m.ReplyTo != 0) != (m.Kind == "reply") || m.Kind != "" && m.File != "" {
		return code("invalid_request")
	}
	if !idPattern.MatchString(m.ID) || !namePattern.MatchString(m.To) || !shaPattern.MatchString(m.SHA) || m.Size < 0 {
		return code("invalid_request")
	}
	if m.File != "" && !validFile(m.File) {
		return code("unsafe_filename")
	}
	if m.Size > maxFile || m.File == "" && m.Size > maxText {
		return code("too_large")
	}
	return nil
}

type message struct {
	metadata
	Seq  uint64    `json:"seq"`
	From string    `json:"from"`
	At   time.Time `json:"at"`
	Text string    `json:"text,omitempty"`
}

func key(n uint64) []byte { return binary.BigEndian.AppendUint64(nil, n) }
func put(b *bolt.Bucket, k []byte, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return b.Put(k, raw)
}
func openStore(dir string, create bool) (*bolt.DB, error) {
	file := filepath.Join(dir, "mailbox.db")
	if !create {
		if _, err := os.Stat(file); err != nil {
			return nil, err
		}
	}
	db, err := bolt.Open(file, 0600, &bolt.Options{Timeout: 500 * time.Millisecond})
	if err == bolt.ErrTimeout {
		return nil, code("already_running")
	}
	return db, err
}
func createStore(dir string, v identity) error {
	db, err := openStore(dir, true)
	if err != nil {
		return err
	}
	defer db.Close()
	return db.Update(func(tx *bolt.Tx) error {
		for _, name := range [][]byte{devices, invites, messages, dedup, blobs} {
			if _, err := tx.CreateBucket(name); err != nil {
				return err
			}
		}
		return put(tx.Bucket(devices), []byte(v.Name), device{Name: v.Name, Admin: true, Digest: hash([]byte(v.Token))})
	})
}
func getDevice(tx *bolt.Tx, name string) (device, error) {
	var d device
	b := tx.Bucket(devices)
	if b == nil {
		return d, code("invalid_database")
	}
	raw := b.Get([]byte(name))
	if raw == nil {
		return d, code("unknown_device")
	}
	return d, json.Unmarshal(raw, &d)
}

type auth struct{ name, digest string }

func (a auth) verify(tx *bolt.Tx, admin bool) error {
	d, err := getDevice(tx, a.name)
	if err != nil || d.Revoked || subtle.ConstantTimeCompare([]byte(a.digest), []byte(d.Digest)) != 1 {
		return code("unauthorized")
	}
	if admin && !d.Admin {
		return code("forbidden")
	}
	return nil
}
func manage(tx *bolt.Tx, a auth, op, name, token string) (any, error) {
	if err := a.verify(tx, op != "devices"); err != nil {
		return nil, err
	}
	if op == "devices" {
		out := []device{}
		err := tx.Bucket(devices).ForEach(func(_, v []byte) error {
			var d device
			if err := json.Unmarshal(v, &d); err != nil {
				return err
			}
			d.Digest = ""
			out = append(out, d)
			return nil
		})
		return map[string]any{"devices": out}, err
	}
	if !namePattern.MatchString(name) {
		return nil, code("invalid_name")
	}
	k := []byte(name)
	if op == "invite" {
		if tx.Bucket(devices).Get(k) != nil {
			return nil, code("name_taken")
		}
		i := invitation{Name: name, Expires: time.Now().Unix() + 600, Digest: hash([]byte(token))}
		return map[string]any{"expires": i.Expires, "secret": token}, put(tx.Bucket(invites), k, i)
	}
	d, err := getDevice(tx, name)
	if err != nil {
		return nil, err
	}
	if d.Admin {
		return nil, code("cannot_revoke_host")
	}
	d.Revoked = true
	d.Digest = ""
	return map[string]any{"revoked": name}, put(tx.Bucket(devices), k, d)
}
func redeem(tx *bolt.Tx, a auth, token string) error {
	k := []byte(a.name)
	var i invitation
	b := tx.Bucket(invites)
	digest := hash([]byte(token))
	if json.Unmarshal(b.Get(k), &i) != nil || time.Now().Unix() >= i.Expires || subtle.ConstantTimeCompare([]byte(i.Digest), []byte(digest)) != 1 || tx.Bucket(devices).Get(k) != nil {
		return code("invalid_invite")
	}
	if err := b.Delete(k); err != nil {
		return err
	}
	return put(tx.Bucket(devices), k, device{Name: a.name, Digest: a.digest})
}

func findMessage(tx *bolt.Tx, n uint64) (message, error) {
	var m message
	raw := tx.Bucket(messages).Get(key(n))
	if raw == nil {
		return m, code("not_found")
	}
	return m, json.Unmarshal(raw, &m)
}

// Verified objects are durable before a writer transaction starts.
// Binding the request ID, metadata and object reference in one commit makes a lost
// acknowledgement safe to retry even after a process restart.
func commit(tx *bolt.Tx, a auth, m metadata, text, object string) (message, error) {
	var out message
	if err := a.verify(tx, false); err != nil {
		return out, err
	}
	request := []byte(a.name + "/" + m.ID)
	if prev := tx.Bucket(dedup).Get(request); prev != nil {
		saved, err := findMessage(tx, binary.BigEndian.Uint64(prev))
		if err != nil {
			return out, err
		}
		if saved.metadata != m {
			return out, code("id_conflict")
		}
		return saved, nil
	}
	if m.ReplyTo != 0 {
		original, err := findMessage(tx, m.ReplyTo)
		if err != nil || original.Kind != "request" || original.From != m.To || original.To != a.name {
			return out, code("invalid_reply")
		}
	}
	d, err := getDevice(tx, m.To)
	if err != nil || d.Revoked {
		return out, code("unknown_device")
	}
	seq, err := tx.Bucket(messages).NextSequence()
	if err != nil {
		return out, err
	}
	out = message{metadata: m, Seq: seq, From: a.name, At: time.Now().UTC(), Text: text}
	if object != "" {
		if err := tx.Bucket(blobs).Put(key(seq), []byte(object)); err != nil {
			return out, err
		}
	}
	if err := indexMessage(tx, out); err != nil {
		return out, err
	}
	if err := put(tx.Bucket(messages), key(seq), out); err != nil {
		return out, err
	}
	return out, tx.Bucket(dedup).Put(request, key(seq))
}
func chunkKey(seq uint64, pos int64) []byte {
	return binary.BigEndian.AppendUint64(key(seq), uint64(pos))
}
func readChunk(db *bolt.DB, a auth, seq uint64, pos int64, w io.Writer) error {
	var buf []byte
	err := db.View(func(tx *bolt.Tx) error {
		if err := a.verify(tx, false); err != nil {
			return err
		}
		buf = bytes.Clone(tx.Bucket(blobs).Get(chunkKey(seq, pos)))
		if len(buf) == 0 {
			return code("corrupt_data")
		}
		return nil
	})
	if err != nil {
		return err
	}
	_, err = w.Write(buf)
	return err
}

// Index the visible sequences only. A history lookup should not deserialize
// other devices' mail. The peer in the value lets us filter before decoding.
func route(kind, name string) []byte { return []byte(kind + name + "\x00") }

// Keep a zero terminator so reverse scans can seek past any request ID,
// including an ID whose last byte is 0xff.
func replies(name string, request uint64) []byte {
	return append(binary.BigEndian.AppendUint64(route("r", name), request), 0)
}
func indexMessage(tx *bolt.Tx, m message) error {
	b := tx.Bucket(routing)
	for _, r := range [][3]string{{"i", m.To, m.From}, {"h", m.To, m.From}, {"h", m.From, m.To}} {
		if err := b.Put(append(route(r[0], r[1]), key(m.Seq)...), []byte(r[2])); err != nil {
			return err
		}
	}
	if m.ReplyTo != 0 {
		if err := b.Put(append(replies(m.To, m.ReplyTo), key(m.Seq)...), []byte(m.From)); err != nil {
			return err
		}
	}
	return b.SetSequence(m.Seq)
}
func list(tx *bolt.Tx, a auth, inbox bool, q query) ([]message, error) {
	if err := a.verify(tx, false); err != nil {
		return nil, err
	}
	result := []message{}
	if q.After == ^uint64(0) {
		return result, nil
	}
	kind := "h"
	if inbox {
		kind = "i"
	}
	prefix := route(kind, a.name)
	if inbox && q.ReplyTo != 0 {
		prefix = replies(a.name, q.ReplyTo)
	}
	c := tx.Bucket(routing).Cursor()
	var k, v []byte
	step := c.Next
	reverse := q.Latest || q.Before != 0
	if reverse {
		end := bytes.Clone(prefix)
		if q.Before != 0 {
			end = append(end, key(q.Before)...)
		} else {
			// The next namespace sorts after every sequence.
			end[len(end)-1]++
		}
		k, _ = c.Seek(end)
		if k == nil {
			k, v = c.Last()
		} else {
			k, v = c.Prev()
		}
		step = c.Prev
	} else {
		k, v = c.Seek(append(bytes.Clone(prefix), key(q.After+1)...))
	}
	for ; bytes.HasPrefix(k, prefix) && len(result) < q.Limit; k, v = step() {
		if binary.BigEndian.Uint64(k[len(prefix):]) <= q.After {
			break
		}
		if q.Peer != "" && string(v) != q.Peer {
			continue
		}
		m, err := findMessage(tx, binary.BigEndian.Uint64(k[len(prefix):]))
		if err != nil {
			return nil, err
		}
		if m.To != a.name && (inbox || m.From != a.name) {
			return nil, code("corrupt_data")
		}
		if q.ReplyTo > 0 && m.ReplyTo != q.ReplyTo {
			continue
		}
		result = append(result, m)
	}
	if reverse {
		slices.Reverse(result)
	}
	return result, nil
}

func validObject(name string) bool {
	return len(name) == 69 && shaPattern.MatchString(name[:64]) && name[64:] == ".blob"
}

// The service owns the database lock during recovery. Older databases have
// inline chunks and no route index. Build the index in a single transaction.
// New blobs have random private names. A crash before the metadata commit
// leaves an unreferenced file, never a visible partial download.
func prepare(db *bolt.DB, dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	used := make(map[string]bool)
	err := db.Update(func(tx *bolt.Tx) error {
		// Previous versions left the routing sequence at zero. Reindex
		// only messages not covered by this version, also after downgrade.
		index, err := tx.CreateBucketIfNotExists(routing)
		if err != nil {
			return err
		}
		rows := tx.Bucket(messages)
		if index.Sequence() < rows.Sequence() {
			cur := rows.Cursor()
			for k, v := cur.Seek(key(index.Sequence() + 1)); k != nil; k, v = cur.Next() {
				var m message
				if err := json.Unmarshal(v, &m); err != nil {
					return err
				}
				if !bytes.Equal(k, key(m.Seq)) {
					return code("corrupt_data")
				}
				if err := indexMessage(tx, m); err != nil {
					return err
				}
			}
		}
		return tx.Bucket(blobs).ForEach(func(k, v []byte) error {
			if len(k) == 8 {
				used[string(v)] = true
			}
			return nil
		})
	})
	if err != nil {
		return err
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, f := range files {
		if validObject(f.Name()) && !used[f.Name()] {
			if err := os.Remove(filepath.Join(dir, f.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}
