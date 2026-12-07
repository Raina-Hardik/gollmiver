package openaicompat_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/retry"
)

// rawServer records the exact bytes of each request and answers with the
// next fixture, repeating the last one.
type rawServer struct {
	mu     sync.Mutex
	bodies [][]byte
}

func newRawServer(t *testing.T, replies ...reply) (*rawServer, *httptest.Server) {
	t.Helper()
	s := &rawServer{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request: %v", err)
		}
		s.mu.Lock()
		s.bodies = append(s.bodies, b)
		rep := replies[min(len(s.bodies), len(replies))-1]
		s.mu.Unlock()
		data, err := os.ReadFile("testdata/" + rep.fixture)
		if err != nil {
			t.Error(err)
		}
		w.WriteHeader(cmpOr(rep.status, 200))
		_, _ = w.Write(data)
	}))
	t.Cleanup(ts.Close)
	return s, ts
}

func TestOnSendSeesEveryAttempt(t *testing.T) {
	srv, ts := newRawServer(t, reply{status: 429, fixture: "error_429.json"}, reply{fixture: "complete.json"})
	var events []gollmiver.SendEvent
	p := newProvider(t, ts, func(c *gollmiver.Config) {
		c.OnSend = func(e gollmiver.SendEvent) { events = append(events, e) }
	})
	noSleep := func(context.Context, time.Duration) error { return nil }
	p = gollmiver.Wrap(p, retry.New(retry.Policy{Sleep: noSleep}))

	if _, err := p.Complete(context.Background(), hello()); err != nil {
		t.Fatal(err)
	}
	if len(srv.bodies) != 2 || len(events) != 2 {
		t.Fatalf("server saw %d requests, OnSend %d; want 2 each", len(srv.bodies), len(events))
	}
	for i, e := range events {
		if !bytes.Equal(e.Body, srv.bodies[i]) {
			t.Errorf("attempt %d: OnSend body differs from what the server received:\n%s\n%s", i+1, e.Body, srv.bodies[i])
		}
		if e.Attempt != i+1 {
			t.Errorf("event %d: Attempt = %d, want %d", i, e.Attempt, i+1)
		}
	}
}

func TestOnSendStream(t *testing.T) {
	srv, ts := newRawServer(t, reply{fixture: "stream.sse"})
	var events []gollmiver.SendEvent
	p := newProvider(t, ts, func(c *gollmiver.Config) {
		c.OnSend = func(e gollmiver.SendEvent) { events = append(events, e) }
	})
	if _, err := gollmiver.Collect(p.Stream(context.Background(), hello())); err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || len(srv.bodies) != 1 || !bytes.Equal(events[0].Body, srv.bodies[0]) || events[0].Attempt != 1 {
		t.Errorf("events = %+v, server bodies = %q", events, srv.bodies)
	}
}

func TestOnSendNotCalledWhenNothingIsSent(t *testing.T) {
	_, ts := newRawServer(t, reply{fixture: "complete.json"})
	called := false
	p := newProvider(t, ts, func(c *gollmiver.Config) {
		c.Model = ""
		c.OnSend = func(gollmiver.SendEvent) { called = true }
	})
	if _, err := p.Complete(context.Background(), hello()); err == nil {
		t.Fatal("want an error for the missing model")
	}
	if called {
		t.Error("OnSend was called although nothing was sent")
	}
}
