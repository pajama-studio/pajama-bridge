package main

import (
	"bytes"
	"crypto/subtle"
	"encoding/binary"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"time"

	bolt "go.etcd.io/bbolt"
)

var (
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
	ID   string `json:"id"`
	To   string `json:"to"`
	File string `json:"file,omitempty"`
	Size int64  `json:"size"`
	SHA  string `json:"sha256"`
}

func (m metadata) check() error {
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

// Data is fully received and checked before starting a writer transaction.
// Binding the request ID, metadata and file chunks in one commit makes a lost
// acknowledgement safe to retry even after a process restart.
func commit(tx *bolt.Tx, a auth, m metadata, text string, file *os.File) (message, error) {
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
	d, err := getDevice(tx, m.To)
	if err != nil || d.Revoked {
		return out, code("unknown_device")
	}
	seq, err := tx.Bucket(messages).NextSequence()
	if err != nil {
		return out, err
	}
	out = message{metadata: m, Seq: seq, From: a.name, At: time.Now().UTC(), Text: text}
	if file != nil {
		for pos := int64(0); pos < m.Size; pos += chunkSize {
			buf := make([]byte, min(int64(chunkSize), m.Size-pos))
			if _, err := file.ReadAt(buf, pos); err != nil {
				return out, err
			}
			if err := tx.Bucket(blobs).Put(chunkKey(seq, pos), buf); err != nil {
				return out, err
			}
		}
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
func list(tx *bolt.Tx, a auth, inbox bool, peer string, after uint64, limit int) ([]message, error) {
	if err := a.verify(tx, false); err != nil {
		return nil, err
	}
	result := []message{}
	c := tx.Bucket(messages).Cursor()
	if after == ^uint64(0) {
		return result, nil
	}
	for k, v := c.Seek(key(after + 1)); k != nil && len(result) < limit; k, v = c.Next() {
		var m message
		if err := json.Unmarshal(v, &m); err != nil {
			return nil, err
		}
		incoming := m.To == a.name && (peer == "" || m.From == peer)
		outgoing := m.From == a.name && (peer == "" || m.To == peer)
		if incoming || (!inbox && outgoing) {
			result = append(result, m)
		}
	}
	return result, nil
}
