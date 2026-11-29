package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func run(t *testing.T, args ...string) (string, error) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root := newRoot()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), err
}

func TestChatAgainstCompatServer(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"pong"},"finish_reason":"stop"}]}`))
	}))
	defer ts.Close()
	out, err := run(t, "chat", "--driver", "openai-compatible", "--base-url", ts.URL, "-m", "m", "--no-stream", "ping")
	if err != nil || strings.TrimSpace(out) != "pong" {
		t.Errorf("out %q, err %v", out, err)
	}
}

func TestSpec(t *testing.T) {
	out, err := run(t, "spec", "--driver", "openai", "-m", "gpt-6.2-sol")
	if err != nil || !strings.Contains(out, `"FixedTemperature": 1`) {
		t.Errorf("out %q, err %v", out, err)
	}
}

func TestNeedsProvider(t *testing.T) {
	if _, err := run(t, "chat", "hi"); err == nil || !strings.Contains(err.Error(), "-p NAME") {
		t.Errorf("err = %v", err)
	}
}

func TestProviders(t *testing.T) {
	out, err := run(t, "providers")
	if err != nil || !strings.Contains(out, "anthropic") || !strings.Contains(out, "(none)") {
		t.Errorf("out %q, err %v", out, err)
	}
}
