package restapi

import (
	"net/http"
	"sync"
)

// requestLifecycle makes handler admission atomic against closing and joining.
// Its lock is never held while a request executes or cleanup waits.
type requestLifecycle struct {
	mu      sync.Mutex
	closing bool
	active  sync.WaitGroup
}

func (l *requestLifecycle) handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		l.mu.Lock()
		if l.closing {
			l.mu.Unlock()
			http.Error(w, "Hub is shutting down", http.StatusServiceUnavailable)
			return
		}
		l.active.Add(1)
		l.mu.Unlock()
		defer l.active.Done()
		next.ServeHTTP(w, r)
	})
}

func (l *requestLifecycle) close() {
	l.mu.Lock()
	l.closing = true
	l.mu.Unlock()
}

func (l *requestLifecycle) closeAndWait() {
	l.close()
	l.active.Wait()
}
