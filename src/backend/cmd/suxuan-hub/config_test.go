package main

import "testing"

func TestHubRejectsInvalidBrowserOriginBeforeStartingServices(t *testing.T) {
	for _, origin := range []string{"https://remote.example", "http://user:password@localhost:5173", "http://localhost:5173/", "http://localhost:5173?secret=value", "*"} {
		cfg := config{dbPath: "hub.db", ipcPath: "hub.sock", httpAddress: "127.0.0.1:9090", apiToken: "private-token", allowedOrigin: origin}
		if err := validateConfig(cfg); err == nil {
			t.Errorf("accepted browser origin %q", origin)
		}
	}
	for _, origin := range []string{"", "http://localhost:5173", "http://[::1]:5173"} {
		cfg := config{dbPath: "hub.db", ipcPath: "hub.sock", httpAddress: "127.0.0.1:9090", apiToken: "private-token", allowedOrigin: origin}
		if err := validateConfig(cfg); err != nil {
			t.Errorf("rejected browser origin %q: %v", origin, err)
		}
	}
}
