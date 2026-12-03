package restapi

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestHubRESTShutdownClosesConnectionsButJoinsHandlerCleanupAfterDeadline(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	entered, cancelled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer close(release)
	var cleaned atomic.Bool
	server := &Server{handler: http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
		close(entered)
		<-request.Context().Done()
		close(cancelled)
		<-release
		cleaned.Store(true)
	})}
	done := make(chan error, 1)
	go func() { done <- server.serveHTTP(ctx, listener) }()
	requestDone := make(chan error, 1)
	go func() {
		response, err := http.Get("http://" + listener.Addr().String())
		if response != nil {
			_ = response.Body.Close()
		}
		requestDone <- err
	}()
	waitHubRESTSignal(t, entered)
	cancel()
	waitHubRESTSignal(t, cancelled)
	select {
	case err := <-requestDone:
		if err == nil {
			t.Fatal("HTTP connection remained open after forced Close")
		}
	case <-time.After(7 * time.Second):
		t.Fatal("HTTP shutdown deadline did not force-close the connection")
	}
	select {
	case err := <-done:
		t.Fatalf("Serve returned before handler cleanup completed: %v", err)
	default:
	}
	release <- struct{}{}
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) || !cleaned.Load() {
			t.Fatalf("cleanup or shutdown error was lost: cleaned=%t err=%v", cleaned.Load(), err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not join the released handler")
	}
}

func TestHubRESTClosingAdmissionRejectsLateRequestsWithoutEnteringHandler(t *testing.T) {
	lifecycle := new(requestLifecycle)
	entered, release, joined := make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer close(release)
	var calls atomic.Int32
	handler := lifecycle.handler(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		calls.Add(1)
		close(entered)
		<-release
	}))
	go handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	waitHubRESTSignal(t, entered)
	lifecycle.close()
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/late", nil))
	if response.Code != http.StatusServiceUnavailable || calls.Load() != 1 {
		t.Fatalf("closing admission reached the resource handler: status=%d calls=%d", response.Code, calls.Load())
	}
	go func() { lifecycle.closeAndWait(); close(joined) }()
	select {
	case <-joined:
		t.Fatal("admission join ignored an active handler")
	case <-time.After(20 * time.Millisecond):
	}
	release <- struct{}{}
	waitHubRESTSignal(t, joined)
}

func waitHubRESTSignal(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(5 * time.Second):
		t.Fatal("controlled HTTP lifecycle boundary was not reached")
	}
}
