package sqlite

import (
	"container/list"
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
	pending map[string]chan struct{}
}

type liveMessage struct {
	id   string
	seq  int64
	data []byte
}

// Readers of the affected messages wait for publication across the SQLite
// commit boundary. Other readers continue without holding a lock across I/O.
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
	done := make(chan struct{})
	for _, entry := range entries {
		c.mu.Lock()
		for c.pending[entry.id] != nil {
			previous := c.pending[entry.id]
			c.mu.Unlock()
			<-previous
			c.mu.Lock()
		}
		if c.pending == nil {
			c.pending = make(map[string]chan struct{})
		}
		c.pending[entry.id] = done
		c.mu.Unlock()
	}
	err := tx.Commit()
	c.mu.Lock()
	for _, entry := range entries {
		if err == nil {
			c.putLocked(entry)
		}
		delete(c.pending, entry.id)
	}
	close(done)
	c.mu.Unlock()
	return err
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
	for c.pending[m.ID] != nil {
		done := c.pending[m.ID]
		c.mu.Unlock()
		<-done
		c.mu.Lock()
	}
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

func messageForDisk(v chatroom.RoomMessage) (chatroom.RoomMessage, bool) {
	if v.SenderKind != "agent" {
		return v, false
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
	return v, true
}
