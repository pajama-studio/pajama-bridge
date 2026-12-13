package bridge

import (
	"encoding/json"
	"path/filepath"
	"strconv"
	"time"

	bolt "go.etcd.io/bbolt"
)

// Persist the return address before sending, including during a lost send ACK.
// Never derive the destination of a reply from its text or foreground window.
type dispatchRecord struct {
	Source, To, Action, SHA string
	Seq                     uint64
}

func (c *client) outgoing(id, source string, request *dispatchRecord) (dispatchRecord, error) {
	var record dispatchRecord
	db, err := bolt.Open(filepath.Join(c.dir, "outgoing.db"), 0600, &bolt.Options{Timeout: 2 * time.Second})
	if err != nil {
		return record, err
	}
	defer db.Close()
	err = db.Update(func(tx *bolt.Tx) error {
		b, e := tx.CreateBucketIfNotExists([]byte("outgoing"))
		if e != nil {
			return e
		}
		k := []byte(id)
		data := b.Get(k)
		if data != nil {
			if e = json.Unmarshal(data, &record); e != nil {
				return e
			}
			if record.Source != source {
				return code("wrong_source")
			}
		}
		if request == nil {
			if record.Seq == 0 {
				return code("request_not_confirmed")
			}
			return nil
		}
		if data != nil {
			if record.To != request.To || record.Action != request.Action || record.SHA != request.SHA || record.Seq != 0 && request.Seq != 0 && record.Seq != request.Seq {
				return code("id_conflict")
			}
			if record.Seq != 0 {
				return nil
			}
		}
		record = *request
		return put(b, k, record)
	})
	return record, err
}

func (c *client) exchange(op, source, id, to, route, body string, timeout int) (any, error) {
	if !idPattern.MatchString(id) || !idPattern.MatchString(source) || timeout < 0 || timeout > 120 {
		return nil, code("invalid_arguments")
	}
	var record dispatchRecord
	var err error
	if op == "dispatch" {
		if !validRouteName(route) || !namePattern.MatchString(to) || to == c.Name {
			return nil, code("invalid_route")
		}
		p, closeBody, e := buildPayload(to, id, body, "", false)
		if e != nil {
			return nil, e
		}
		defer closeBody()
		p.Kind = "request"
		p.Action = routePrefix + route
		proposal := dispatchRecord{Source: source, To: to, Action: p.Action, SHA: p.SHA}
		record, err = c.outgoing(id, source, &proposal)
		if err == nil && record.Seq == 0 {
			row, e := c.send(p)
			if e != nil {
				return map[string]any{"id": id}, e
			}
			proposal.Seq = row.Seq
			record, err = c.outgoing(id, source, &proposal)
		}
	} else {
		record, err = c.outgoing(id, source, nil)
	}
	if err != nil {
		return nil, err
	}
	result := map[string]any{"id": id, "seq": record.Seq, "source": source, "to": record.To, "status": "pending"}
	var response struct{ Messages []message }
	q := query{Peer: record.To, After: record.Seq, ReplyTo: record.Seq, Limit: 1, Timeout: timeout}
	if err = c.call("wait", q, &response); err != nil {
		return result, err
	}
	if len(response.Messages) == 0 {
		return result, nil
	}
	reply := response.Messages[0]
	var receipt delivery
	if reply.Kind != "reply" || reply.To != c.Name || reply.From != record.To || reply.ReplyTo != record.Seq || reply.ID != replyID(record.Seq) ||
		json.Unmarshal([]byte(reply.Text), &receipt) != nil || receipt.RequestID != id || receipt.Version != 1 || receipt.Status == "" {
		return result, code("invalid_receipt")
	}
	result["status"] = receipt.Status
	result["reply_seq"] = reply.Seq
	result["receipt"] = receipt
	return result, nil
}
func replyID(seq uint64) string { return "delivery-" + strconv.FormatUint(seq, 10) }
