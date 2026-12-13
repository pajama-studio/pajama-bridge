package bridge

import (
	"encoding/json"
	"path/filepath"
	"time"

	bolt "go.etcd.io/bbolt"
)

// Only a random pickup ticket crosses the agentapi command line. The body is
// released by the private MCP adapter after a matching PreToolUse callback.
type pickup struct {
	R                                           agentRoute
	M                                           message
	Deadline                                    time.Time
	Ticket, Proof, Call, Stage, Summary, Status string
	ProofUntil                                  time.Time
}

func loadPickup(tx *bolt.Tx) (p pickup, err error) {
	if b := tx.Bucket([]byte("desktop")); b != nil {
		if data := b.Get([]byte("pending")); data != nil {
			err = json.Unmarshal(data, &p)
		}
	}
	return p, err
}

// The receiver and MCP inspect the ticket in parallel. Do not create a
// write transaction (or a missing database) for a status check.
func (c *client) readPickup() (p pickup, err error) {
	db, err := bolt.Open(filepath.Join(c.dir, "pickup.db"), 0600, &bolt.Options{
		ReadOnly: true, Timeout: 500 * time.Millisecond,
	})
	if err != nil {
		return p, err
	}
	defer db.Close()
	err = db.View(func(tx *bolt.Tx) error {
		p, err = loadPickup(tx)
		return err
	})
	return p, err
}

// Only the sidecar monitor can skip a poll while a hook holds the writer
// lock. Tool calls still require a complete, matching snapshot.
func (c *client) pollPickup(seq uint64) (pickup, error) {
	p, err := c.readPickup()
	if err == bolt.ErrTimeout {
		return pickup{}, nil
	}
	if err != nil || p.M.Seq != seq {
		return pickup{}, code("pickup_storage")
	}
	return p, nil
}

func (c *client) updatePickup(update func(*pickup) error) error {
	db, err := bolt.Open(filepath.Join(c.dir, "pickup.db"), 0600, &bolt.Options{Timeout: 500 * time.Millisecond})
	if err != nil {
		return err
	}
	defer db.Close()
	return db.Update(func(tx *bolt.Tx) error {
		p, err := loadPickup(tx)
		if err != nil {
			return err
		}
		before := p
		if err = update(&p); err != nil || before == p {
			return err
		}
		b, err := tx.CreateBucketIfNotExists([]byte("desktop"))
		if err != nil {
			return err
		}
		k := []byte("pending")
		if p.Stage == "" {
			return b.Delete(k)
		}
		return put(b, k, p)
	})
}
