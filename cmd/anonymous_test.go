package cmd

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
)

func TestNoAuthScope(t *testing.T) {
	for _, name := range []string{"get", "search", "batch-get", "answer-query", "create-api-key"} {
		cmd, _, err := rootCmd.Find([]string{name})
		if err != nil || cmd.Name() != name {
			t.Fatalf("find %q: %v", name, err)
		}
		want := name != "answer-query" && name != "create-api-key"
		if flag := cmd.Flags().Lookup("no-auth"); (flag != nil) != want || (want && flag.DefValue != "false") {
			t.Errorf("%s --no-auth flag: %v", name, flag)
		}
	}
}

func TestReadClientNoAuth(t *testing.T) {
	t.Setenv("DEVELOPERKNOWLEDGE_API_KEY", "unused-key")
	t.Setenv("GOOGLE_API_KEY", "other-key")
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", "missing.json")
	calls := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		calls++
		if req.Header.Get("Authorization") != "" || req.Header.Get("X-Goog-Api-Key") != "" || req.Header.Get("X-Goog-User-Project") != "" {
			t.Error("sent credentials")
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer s.Close()
	old, oldVerbose := searchBaseURL, verbose
	searchBaseURL, verbose = s.URL, true
	defer func() { searchBaseURL, verbose = old, oldVerbose }()

	for _, name := range []string{"search", "get", "batch-get"} {
		var log bytes.Buffer
		cmd := &cobra.Command{Use: name}
		cmd.SetContext(t.Context())
		cmd.SetErr(&log)
		cmd.Flags().Bool("no-auth", false, noAuthUsage)
		for _, value := range []string{"false", "true"} {
			if err := cmd.Flags().Set("no-auth", value); err != nil {
				t.Fatal(err)
			}
			client, err := newReadClient(cmd)
			if err != nil {
				t.Fatal(err)
			}
			if value == "false" {
				if client.apiKey != "unused-key" || client.limiter != apiLimiter {
					t.Fatal("--no-auth=false changed authenticated defaults")
				}
				continue
			}
			quota, ok := client.limiter.(*anonymousQuota)
			if !ok || client.apiKey != "" || !strings.Contains(log.String(), "ignoring") || strings.Contains(log.String(), "unused-key") {
				t.Fatalf("unexpected anonymous configuration for %s", name)
			}
			minute, day := 60, 1000
			if name == "search" {
				minute, day = 10, 100
			}
			if quota.minute != minute || quota.day != day {
				t.Fatalf("%s quota: %d/%d", name, quota.minute, quota.day)
			}
			if _, err := client.doGet(s.URL); err == nil || len(quota.used) != 1 {
				t.Errorf("expected one failed attempt: %v", err)
			}
		}
	}
	if calls != 3 {
		t.Fatalf("calls = %d, want no fallback", calls)
	}
}

func TestAnonymousRollingQuota(t *testing.T) {
	q := &anonymousQuota{minute: 60, day: 100}
	start := time.Unix(100, 0)
	for _, step := range []struct {
		at     time.Duration
		n      int
		wait   time.Duration
		reject bool
	}{
		{0, 20, 0, false}, {10 * time.Second, 20, 0, false}, {20 * time.Second, 20, 0, false},
		{59 * time.Second, 20, time.Second, false},
		{time.Minute, 1, 0, false},
		{time.Minute, 20, 10 * time.Second, false},
		{70 * time.Second, 20, 0, false}, {90 * time.Second, 19, 0, false},
		{2 * time.Minute, 1, 0, true}, {24 * time.Hour, 20, 0, false},
	} {
		got, err := q.take(start.Add(step.at), step.n)
		if got != step.wait || (err != nil) != step.reject {
			t.Fatalf("%+v: got wait=%s err=%v", step, got, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := q.Wait(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled request: %v", err)
	}
}
