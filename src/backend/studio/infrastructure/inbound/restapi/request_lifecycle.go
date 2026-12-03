package restapi

import (
	"net/http"
	"sync"
)

// requestLifecycle seals admission before waiting. A late connection therefore
// cannot add a handler after shutdown has begun joining existing requests.
type requestLifecycle struct {
	mu      sync.Mutex
	closing bool
	active  sync.WaitGroup
}

func (l *requestLifecycle) enter() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closing {
		return false
	}
	l.active.Add(1)
	return true
}
func (l *requestLifecycle) close()        { l.mu.Lock(); l.closing = true; l.mu.Unlock() }
func (l *requestLifecycle) closeAndWait() { l.close(); l.active.Wait() }
func (l *requestLifecycle) handler(next http.Handler, reject http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !l.enter() {
			reject(w, r)
			return
		}
		defer l.active.Done()
		next.ServeHTTP(w, r)
	})
}
