package application

import (
	"context"
	"sync"
)

type sessionWriterKey struct{ project, session string }
type sessionWriter struct {
	users      int
	unlock     func() error
	transition chan struct{}
}
type sessionWriters struct {
	mu   sync.Mutex
	held map[sessionWriterKey]*sessionWriter
}

// Members of a session share its OS lease. Opening and closing the descriptor
// happen outside the registry lock, so unrelated projects always make progress.
func (w *sessionWriters) acquire(ctx context.Context, files SessionFiles, project, session string) (func() error, error) {
	key := sessionWriterKey{project, session}
	for {
		w.mu.Lock()
		writer := w.held[key]
		if writer == nil {
			writer = &sessionWriter{transition: make(chan struct{})}
			if w.held == nil {
				w.held = make(map[sessionWriterKey]*sessionWriter)
			}
			w.held[key] = writer
			w.mu.Unlock()
			unlock, err := files.LockDispatch(project, session)
			w.mu.Lock()
			close(writer.transition)
			writer.transition = nil
			if err != nil {
				delete(w.held, key)
				w.mu.Unlock()
				return nil, err
			}
			writer.unlock = unlock
		} else if transition := writer.transition; transition != nil {
			w.mu.Unlock()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-transition:
				continue
			}
		}
		writer.users++
		w.mu.Unlock()
		return func() error { return w.release(key, writer) }, nil
	}
}
func (w *sessionWriters) release(key sessionWriterKey, writer *sessionWriter) error {
	w.mu.Lock()
	writer.users--
	if writer.users > 0 {
		w.mu.Unlock()
		return nil
	}
	writer.transition = make(chan struct{})
	w.mu.Unlock()
	err := writer.unlock()
	w.mu.Lock()
	delete(w.held, key)
	close(writer.transition)
	w.mu.Unlock()
	return err
}
