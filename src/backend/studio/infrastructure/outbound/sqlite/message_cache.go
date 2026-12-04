package sqlite

import (
	"container/list"
	"context"
	"database/sql"
	"encoding/json"
	"sync"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

// Keep live output available across HTTP refreshes without inserting the body
// or a reconstructable copy of its deltas in SQLite or its WAL.
type liveMessages struct {
	mu      sync.Mutex
	entries map[string]*list.Element
	queue   list.List
	size    int
}

type liveMessage struct {
	id   string
	seq  int64
	data []byte
}

// Readers may see the new row as soon as Commit returns. Hold the cache lock
// across that boundary so they also see its live body before returning it.
func (c *liveMessages) commit(tx *sql.Tx, messages []chatroom.RoomMessage) error {
	if len(messages) == 0 {
		return tx.Commit()
	}
	entries := make([]liveMessage, 0, len(messages))
	for _, m := range messages {
		data, err := json.Marshal(m)
		if err != nil {
			return err
		}
		entries = append(entries, liveMessage{m.ID, m.Seq, data})
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, entry := range entries {
		c.putLocked(entry)
	}
	return nil
}

func (c *liveMessages) putLocked(entry liveMessage) {
	const maxBytes = 32 << 20
	if c.entries == nil {
		c.entries = make(map[string]*list.Element)
	}
	if old := c.entries[entry.id]; old != nil {
		if old.Value.(liveMessage).seq > entry.seq {
			return
		}
		c.remove(old)
	}
	if len(entry.data) > maxBytes {
		return
	}
	for c.size+len(entry.data) > maxBytes || c.queue.Len() >= 512 {
		c.remove(c.queue.Front())
	}
	c.entries[entry.id] = c.queue.PushBack(entry)
	c.size += len(entry.data)
}
func (c *liveMessages) remove(el *list.Element) {
	v := el.Value.(liveMessage)
	delete(c.entries, v.id)
	c.queue.Remove(el)
	c.size -= len(v.data)
}

func (c *liveMessages) restore(m *chatroom.RoomMessage) {
	if m.SenderKind != "agent" || m.ContentMarkdown != "" {
		return
	}
	c.mu.Lock()
	el := c.entries[m.ID]
	var data []byte
	if el != nil {
		data = el.Value.(liveMessage).data
	}
	c.mu.Unlock()
	var live chatroom.RoomMessage
	if len(data) > 0 && json.Unmarshal(data, &live) == nil && live.Seq == m.Seq && live.Status == m.Status {
		*m = live
	}
}

func messageForDisk(ctx context.Context, tx *sql.Tx, v chatroom.RoomMessage) (chatroom.RoomMessage, bool, error) {
	if v.SenderKind != "agent" {
		return v, false, nil
	}
	var session string
	if err := tx.QueryRowContext(ctx, "SELECT active_session_id FROM rooms WHERE id=?", v.RoomID).Scan(&session); err != nil {
		return v, false, err
	}
	if !chatroom.IsFileSession(session) {
		return v, false, nil
	}
	v.ContentMarkdown = ""
	v.GitDiffStat = ""
	events := make([]agentruntime.NormalizedStreamEvent, 0, len(v.TraceSteps))
	for _, e := range v.TraceSteps {
		if e.Type == agentruntime.TextDelta {
			continue
		}
		events = append(events, agentruntime.NormalizedStreamEvent{Type: e.Type, ProviderSessionID: e.ProviderSessionID, CapabilityKind: e.CapabilityKind, UsageKind: e.UsageKind, TouchedFiles: e.TouchedFiles})
	}
	v.TraceSteps = events
	return v, true, nil
}
