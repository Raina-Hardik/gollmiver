package retry_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/retry"
)

// flaky fails with the scripted errors, then succeeds.
type flaky struct {
	errs  []*gollmiver.Error
	calls int
}

func (f *flaky) Name() string                         { return "flaky" }
func (f *flaky) Capabilities() gollmiver.Capabilities { return gollmiver.Capabilities{} }

func (f *flaky) Complete(context.Context, gollmiver.Request) (*gollmiver.Response, error) {
	f.calls++
	if f.calls <= len(f.errs) {
		e := *f.errs[f.calls-1]
		e.Wire.Attempts = []gollmiver.Attempt{{StatusCode: e.StatusCode, Class: e.Class()}}
		return nil, &e
	}
	return &gollmiver.Response{Wire: gollmiver.Wire{Attempts: []gollmiver.Attempt{{StatusCode: 200}}}}, nil
}

func (f *flaky) Stream(ctx context.Context, req gollmiver.Request) gollmiver.Stream {
	return gollmiver.Once(func(yield func(gollmiver.Chunk, error) bool) {
		r, err := f.Complete(ctx, req)
		if err != nil {
			yield(gollmiver.Chunk{}, err)
			return
		}
		if !yield(gollmiver.Chunk{Text: "hi"}, nil) {
			return
		}
		yield(gollmiver.Chunk{Response: r}, nil)
	})
}

type sleeps []time.Duration

func (s *sleeps) sleep(ctx context.Context, d time.Duration) error {
	*s = append(*s, d)
	return ctx.Err()
}

func wrap(f *flaky, p retry.Policy, s *sleeps) gollmiver.Provider {
	p.Sleep = s.sleep
	p.Jitter = -1
	return gollmiver.Wrap(f, retry.New(p))
}

func TestRetriesThenSucceeds(t *testing.T) {
	f := &flaky{errs: []*gollmiver.Error{{StatusCode: 503}, {StatusCode: 500}}}
	var s sleeps
	r, err := wrap(f, retry.Policy{}, &s).Complete(context.Background(), gollmiver.Request{})
	if err != nil {
		t.Fatal(err)
	}
	if f.calls != 3 || len(s) != 2 || s[0] != 500*time.Millisecond || s[1] != time.Second {
		t.Errorf("calls %d, sleeps %v", f.calls, s)
	}
	a := r.Wire.Attempts
	if len(a) != 3 || a[0].Wait != 500*time.Millisecond || a[2].StatusCode != 200 {
		t.Errorf("attempts = %+v", a)
	}
}

func TestRateLimitBackoffAndRetryAfter(t *testing.T) {
	f := &flaky{errs: []*gollmiver.Error{{StatusCode: 429}, {StatusCode: 429, RetryAfter: 9 * time.Second}}}
	var s sleeps
	if _, err := wrap(f, retry.Policy{}, &s).Complete(context.Background(), gollmiver.Request{}); err != nil {
		t.Fatal(err)
	}
	if len(s) != 2 || s[0] != 2*time.Second || s[1] != 9*time.Second {
		t.Errorf("sleeps = %v, want 2s then the provider's 9s", s)
	}
}

func TestMessageHint(t *testing.T) {
	f := &flaky{errs: []*gollmiver.Error{{StatusCode: 429, Message: "please try again after 6 seconds"}}}
	var s sleeps
	if _, err := wrap(f, retry.Policy{}, &s).Complete(context.Background(), gollmiver.Request{}); err != nil {
		t.Fatal(err)
	}
	if len(s) != 1 || s[0] != 6*time.Second {
		t.Errorf("sleeps = %v", s)
	}
}

func TestGivesUp(t *testing.T) {
	for name, tc := range map[string]struct {
		errs  []*gollmiver.Error
		calls int
	}{
		"quota is not retried":       {[]*gollmiver.Error{{StatusCode: 429, Code: "insufficient_quota"}}, 1},
		"bad request is not retried": {[]*gollmiver.Error{{StatusCode: 400}}, 1},
		"max attempts":               {[]*gollmiver.Error{{StatusCode: 500}, {StatusCode: 500}, {StatusCode: 500}, {StatusCode: 500}}, 4},
		"retry-after beyond budget":  {[]*gollmiver.Error{{StatusCode: 429, RetryAfter: time.Minute}}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			f := &flaky{errs: tc.errs}
			var s sleeps
			_, err := wrap(f, retry.Policy{}, &s).Complete(context.Background(), gollmiver.Request{})
			var e *gollmiver.Error
			if !errors.As(err, &e) || f.calls != tc.calls || len(e.Wire.Attempts) != tc.calls {
				t.Errorf("err %v, calls %d, attempts %d; want %d", err, f.calls, len(e.Wire.Attempts), tc.calls)
			}
		})
	}
}

func TestTotalWaitBudget(t *testing.T) {
	f := &flaky{errs: []*gollmiver.Error{{StatusCode: 500}, {StatusCode: 500}, {StatusCode: 500}}}
	var s sleeps
	_, err := wrap(f, retry.Policy{MaxAttempts: 10, BaseDelay: 10 * time.Second, MaxTotalWait: 25 * time.Second}, &s).Complete(context.Background(), gollmiver.Request{})
	if err == nil || f.calls != 3 {
		t.Errorf("err %v after %d calls; want to give up once the budget is spent", err, f.calls)
	}
	var total time.Duration
	for _, d := range s {
		total += d
	}
	if total > 25*time.Second {
		t.Errorf("waited %v, over the 25s budget (%v)", total, s)
	}
}

func TestInterrupted(t *testing.T) {
	f := &flaky{errs: []*gollmiver.Error{{StatusCode: 503}}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var s sleeps
	_, err := wrap(f, retry.Policy{}, &s).Complete(ctx, gollmiver.Request{})
	var e *gollmiver.Error
	if !errors.As(err, &e) || !e.Wire.Attempts[0].Interrupted {
		t.Errorf("err = %v", err)
	}
}

func TestStreamRetriesBeforeFirstChunk(t *testing.T) {
	f := &flaky{errs: []*gollmiver.Error{{StatusCode: 529}}}
	var s sleeps
	r, err := gollmiver.Collect(wrap(f, retry.Policy{}, &s).Stream(context.Background(), gollmiver.Request{}))
	if err != nil {
		t.Fatal(err)
	}
	if f.calls != 2 || len(r.Wire.Attempts) != 2 {
		t.Errorf("calls %d, attempts %+v", f.calls, r.Wire.Attempts)
	}
}

// noWire fails without recording attempts, like a non-HTTP provider.
type noWire struct{ calls int }

func (n *noWire) Name() string                         { return "no-wire" }
func (n *noWire) Capabilities() gollmiver.Capabilities { return gollmiver.Capabilities{} }
func (n *noWire) Complete(context.Context, gollmiver.Request) (*gollmiver.Response, error) {
	n.calls++
	if n.calls == 1 {
		return nil, &gollmiver.Error{StatusCode: 503}
	}
	return &gollmiver.Response{}, nil
}
func (n *noWire) Stream(context.Context, gollmiver.Request) gollmiver.Stream { return nil }

func TestErrorWithoutAttempts(t *testing.T) {
	n := &noWire{}
	var s sleeps
	r, err := gollmiver.Wrap(n, retry.New(retry.Policy{Sleep: s.sleep, Jitter: -1})).Complete(context.Background(), gollmiver.Request{})
	if err != nil || n.calls != 2 || len(r.Wire.Attempts) != 1 || r.Wire.Attempts[0].Class != gollmiver.ClassOverloaded {
		t.Errorf("err %v, calls %d, attempts %+v", err, n.calls, r.Wire.Attempts)
	}
}

func TestBackoffHook(t *testing.T) {
	f := &flaky{errs: []*gollmiver.Error{{StatusCode: 429}, {StatusCode: 503}, {StatusCode: 500}}}
	var s sleeps
	var attempts []int
	p := retry.Policy{Backoff: func(e *gollmiver.Error, attempt int) time.Duration {
		attempts = append(attempts, attempt)
		if e.StatusCode == 429 {
			return 3 * time.Second
		}
		return time.Duration(attempt) * time.Second
	}}
	if _, err := wrap(f, p, &s).Complete(context.Background(), gollmiver.Request{}); err != nil {
		t.Fatal(err)
	}
	if len(s) != 3 || s[0] != 3*time.Second || s[1] != 2*time.Second || s[2] != 3*time.Second {
		t.Errorf("sleeps = %v, want 3s (429), 2s (attempt 2), 3s (attempt 3)", s)
	}
	if len(attempts) != 3 || attempts[0] != 1 || attempts[2] != 3 {
		t.Errorf("attempt numbers = %v, want 1, 2, 3", attempts)
	}
}

func TestBackoffZeroKeepsDefaults(t *testing.T) {
	// Hook returns 0: default backoff and Retry-After both still apply.
	f := &flaky{errs: []*gollmiver.Error{{StatusCode: 429}, {StatusCode: 429, RetryAfter: 9 * time.Second}}}
	var s sleeps
	p := retry.Policy{Backoff: func(*gollmiver.Error, int) time.Duration { return 0 }}
	if _, err := wrap(f, p, &s).Complete(context.Background(), gollmiver.Request{}); err != nil {
		t.Fatal(err)
	}
	if len(s) != 2 || s[0] != 2*time.Second || s[1] != 9*time.Second {
		t.Errorf("sleeps = %v, want 2s then the provider's 9s", s)
	}
}

func TestBackoffIsCapped(t *testing.T) {
	// Hook returns a minute, MaxDelay is 5s: expect a single 5s sleep.

	f := &flaky{errs: []*gollmiver.Error{{StatusCode: 429}}}
	var s sleeps
	p := retry.Policy{MaxDelay: 5 * time.Second, Backoff: func(*gollmiver.Error, int) time.Duration { return time.Minute }}
	if _, err := wrap(f, p, &s).Complete(context.Background(), gollmiver.Request{}); err != nil {
		t.Fatal(err)
	}
	if len(s) != 1 || s[0] != 5*time.Second {
		t.Errorf("sleeps = %v, want 5s", s)
	}
}
