package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"testing"
	"time"
)

// A green smoke check must mean the response contract actually matched.
func TestProbeRejectsBrokenResponses(t *testing.T) {
	for _, tc := range []struct {
		name, body, cache string
		status            int
		valid             bool
	}{
		{"healthy", `{"status":"ready"}`, "no-store", 200, true},
		{"HTTP error", `{"status":"ready"}`, "no-store", 503, false},
		{"wrong payload", `{"status":"ok"}`, "no-store", 200, false},
		{"missing cache header", `{"status":"ready"}`, "", 200, false},
		{"invalid JSON", `not JSON`, "no-store", 200, false},
		{"extra field", `{"status":"ready","extra":true}`, "no-store", 200, false},
		{"trailing JSON", `{"status":"ready"}{}`, "no-store", 200, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Cache-Control", tc.cache)
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			a := &application{baseURL: server.URL, r: &runner{ctx: context.Background(), client: server.Client()}}
			if err := a.probe("/ready", 200, "ready"); (err == nil) != tc.valid {
				t.Fatalf("probe error = %v, valid = %v", err, tc.valid)
			}
		})
	}
}

func TestWaitReadyRejectsExitedProcess(t *testing.T) {
	// An unrelated process serving this port must not hide the API exiting.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(`{"status":"ready"}`))
	}))
	defer server.Close()
	done := make(chan struct{})
	close(done)
	a := &application{baseURL: server.URL, cmd: &exec.Cmd{}, done: done,
		r: &runner{ctx: context.Background(), client: server.Client()}}
	start := time.Now()
	if err := a.waitReady(); err == nil {
		t.Fatal("exited API passed readiness")
	}
	if time.Since(start) > time.Second {
		t.Fatal("waited for startup deadline after process exit")
	}
}
