package application

import "sync"

type sessionWriterKey struct{ project, session string }

type sessionWriter struct {
	users  int
	unlock func() error
}

// Members can operate in different directories concurrently. One OS lease covers
// all writers to this session in this process, including downstream dispatches.
type sessionWriters struct {
	mu   sync.Mutex
	held map[sessionWriterKey]*sessionWriter
}

func (w *sessionWriters) acquire(files SessionFiles, project, session string) (func() error, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	key := sessionWriterKey{project, session}
	writer := w.held[key]
	if writer == nil {
		unlock, err := files.LockDispatch(project, session)
		if err != nil {
			return nil, err
		}
		writer = &sessionWriter{unlock: unlock}
		if w.held == nil {
			w.held = make(map[sessionWriterKey]*sessionWriter)
		}
		w.held[key] = writer
	}
	writer.users++
	return func() error {
		w.mu.Lock()
		defer w.mu.Unlock()
		writer.users--
		if writer.users > 0 {
			return nil
		}
		delete(w.held, key)
		return writer.unlock()
	}, nil
}
