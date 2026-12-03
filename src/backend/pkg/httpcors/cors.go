// Package httpcors restricts browser access to one exact loopback origin.
package httpcors

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// New returns middleware for a single trusted local UI origin. Requests without
// Origin remain available to native clients; authentication is the caller's job.
func New(allowedOrigin string) (func(http.Handler) http.Handler, error) {
	if err := ValidateOrigin(allowedOrigin); err != nil {
		return nil, err
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Add("Vary", "Origin")
			origin := r.Header.Get("Origin")
			if len(r.Header.Values("Origin")) > 1 {
				http.Error(w, "multiple request origins are not allowed", http.StatusForbidden)
				return
			}
			if origin == "" {
				next.ServeHTTP(w, r)
				return
			}
			if origin != allowedOrigin {
				http.Error(w, "request origin is not allowed", http.StatusForbidden)
				return
			}
			if r.Method == http.MethodOptions && !validPreflight(w, r) {
				return
			}
			w.Header().Set("Access-Control-Allow-Origin", allowedOrigin)
			w.Header().Set("Access-Control-Expose-Headers", "X-Request-ID, ETag, Content-Disposition")
			if r.Method == http.MethodOptions {
				w.Header().Set("Access-Control-Allow-Methods", allowedMethods)
				w.Header().Set("Access-Control-Allow-Headers", allowedHeaders)
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}, nil
}

// ValidateOrigin accepts only complete HTTP(S) loopback origins, without paths,
// credentials or wildcard matching. The original spelling is matched exactly.
func ValidateOrigin(origin string) error {
	u, err := url.Parse(origin)
	if err != nil || u == nil {
		return errors.New("allowed origin must be an HTTP loopback origin")
	}
	local := u.Hostname() == "localhost"
	if ip := net.ParseIP(u.Hostname()); ip != nil {
		local = ip.IsLoopback()
	}
	if !local || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery ||
		u.Fragment != "" || u.Opaque != "" || origin != u.Scheme+"://"+u.Host {
		return errors.New("allowed origin must be an exact HTTP loopback origin")
	}
	return nil
}

const allowedMethods = "GET, HEAD, POST, PUT, PATCH, DELETE, OPTIONS"
const allowedHeaders = "Authorization, Content-Type, Accept, Last-Event-ID, X-Request-ID, Idempotency-Key, If-Match, If-None-Match"

func validPreflight(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Add("Vary", "Access-Control-Request-Method")
	w.Header().Add("Vary", "Access-Control-Request-Headers")
	method := r.Header.Get("Access-Control-Request-Method")
	methods := map[string]bool{"GET": true, "HEAD": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true, "OPTIONS": true}
	if len(r.Header.Values("Access-Control-Request-Method")) != 1 || !methods[method] {
		http.Error(w, "CORS method is not allowed", http.StatusForbidden)
		return false
	}
	allowed := map[string]bool{
		"authorization": true, "content-type": true, "accept": true,
		"last-event-id": true, "x-request-id": true,
		"idempotency-key": true, "if-match": true, "if-none-match": true,
	}
	for _, line := range r.Header.Values("Access-Control-Request-Headers") {
		for _, header := range strings.Split(line, ",") {
			if header = strings.ToLower(strings.TrimSpace(header)); header != "" && !allowed[header] {
				http.Error(w, "CORS header is not allowed", http.StatusForbidden)
				return false
			}
		}
	}
	return true
}
