// Package retry is opt-in middleware that retries failed calls:
//
//	p = gollmiver.Wrap(p, retry.New(retry.Policy{}))
//
// A call is retried when its error class is retryable (rate limits,
// overload, 5xx, network, timeouts), never for quota, auth or rejected
// requests. Waits use exponential backoff with jitter, honour the
// provider's Retry-After, and stop when the context ends. Policy.Backoff
// can choose the wait instead. Every attempt, with its wait, ends up in
// the final Wire report. A stream is retried only before its first chunk.
package retry

import (
	"cmp"
	"context"
	"errors"
	"math/rand/v2"
	"regexp"
	"strconv"
	"time"

	"github.com/agnisys/gollmiver"
)

// Policy configures retries. The zero value gives the defaults.
type Policy struct {
	// MaxAttempts counts the first try. Default 4.
	MaxAttempts int

	// BaseDelay is the first backoff; it doubles each retry. Default 500ms.
	BaseDelay time.Duration

	// RateLimitDelay is the first backoff after a rate limit; it doubles
	// each retry. Default 2s.
	RateLimitDelay time.Duration

	// MaxDelay caps one wait. Default 30s.
	MaxDelay time.Duration

	// MaxTotalWait caps all waits of one call. When the provider asks for
	// a longer wait than is left, the call fails instead. Default 30s.
	MaxTotalWait time.Duration

	// Jitter spreads each backoff by up to this fraction either way.
	// Default 0.25; negative disables it.
	Jitter float64

	// Retryable decides whether to retry. Default: the error class says so.
	Retryable func(*gollmiver.Error) bool

	// Backoff chooses the wait before the next try. It gets the failed
	// call's error and the number of the try that just failed, starting
	// at 1. Return 0 to keep the default backoff, which still honours
	// the provider's Retry-After. A returned wait is used as is, without
	// jitter. MaxDelay and MaxTotalWait still cap it.
	Backoff func(e *gollmiver.Error, attempt int) time.Duration

	// Sleep waits, returning early with ctx.Err() if ctx ends. Tests set it.
	Sleep func(ctx context.Context, d time.Duration) error
}

func (p Policy) withDefaults() Policy {
	p.MaxAttempts = cmp.Or(p.MaxAttempts, 4)
	p.BaseDelay = cmp.Or(p.BaseDelay, 500*time.Millisecond)
	p.RateLimitDelay = cmp.Or(p.RateLimitDelay, 2*time.Second)
	p.MaxDelay = cmp.Or(p.MaxDelay, 30*time.Second)
	p.MaxTotalWait = cmp.Or(p.MaxTotalWait, 30*time.Second)
	if p.Jitter == 0 {
		p.Jitter = 0.25
	}
	if p.Retryable == nil {
		p.Retryable = func(e *gollmiver.Error) bool { return e.Class().Retryable() }
	}
	if p.Sleep == nil {
		p.Sleep = sleep
	}
	return p
}

// New returns retry middleware.
func New(p Policy) gollmiver.Middleware {
	p = p.withDefaults()
	return func(next gollmiver.Provider) gollmiver.Provider { return &provider{Provider: next, p: p} }
}

type provider struct {
	gollmiver.Provider
	p Policy
}

func (r *provider) Complete(ctx context.Context, req gollmiver.Request) (*gollmiver.Response, error) {
	var t tries
	for {
		resp, err := r.Provider.Complete(gollmiver.WithAttemptBase(ctx, len(t.attempts)), req)
		if err == nil {
			resp.Wire.Attempts = append(t.attempts, resp.Wire.Attempts...)
			return resp, nil
		}
		if done, out := t.next(ctx, r.p, err); done {
			return nil, out
		}
	}
}

func (r *provider) Stream(ctx context.Context, req gollmiver.Request) gollmiver.Stream {
	return gollmiver.Once(func(yield func(gollmiver.Chunk, error) bool) {
		var t tries
		for {
			started, failed := false, error(nil)
			for c, err := range r.Provider.Stream(gollmiver.WithAttemptBase(ctx, len(t.attempts)), req) {
				if err != nil && !started {
					failed = err
					break
				}
				started = true
				if c.Response != nil {
					c.Response.Wire.Attempts = append(t.attempts, c.Response.Wire.Attempts...)
				}
				if err != nil {
					err = t.merge(err)
				}
				if !yield(c, err) {
					return
				}
			}
			if failed == nil {
				return
			}
			if done, out := t.next(ctx, r.p, failed); done {
				yield(gollmiver.Chunk{}, out)
				return
			}
		}
	})
}

// tries tracks the attempts of one call across retries.
type tries struct {
	attempts []gollmiver.Attempt
	n        int
	waited   time.Duration
}

// next records a failed try and waits before the next one. It returns
// done with the error to report when there is no next try.
func (t *tries) next(ctx context.Context, p Policy, err error) (done bool, out error) {
	t.n++
	var e *gollmiver.Error
	if !errors.As(err, &e) {
		return true, err
	}
	if len(e.Wire.Attempts) > 0 {
		t.attempts = append(t.attempts, e.Wire.Attempts...)
	} else {
		// No HTTP attempt was recorded (e.g. a non-HTTP provider, or an
		// error raised before sending); record this try anyway.
		t.attempts = append(t.attempts, gollmiver.Attempt{StatusCode: e.StatusCode, Err: e.Error(), Class: e.Class()})
	}
	if t.n >= p.MaxAttempts || !p.Retryable(e) {
		return true, t.final(e)
	}

	base := p.BaseDelay
	if e.Class() == gollmiver.ClassRateLimit {
		base = p.RateLimitDelay
	}
	wait := jitter(base<<(t.n-1), p.Jitter)
	if p.Backoff != nil {
		if d := p.Backoff(e, t.n); d > 0 {
			wait = d
		}
	}
	hint := cmp.Or(e.RetryAfter, hintFromMessage(e.Message))
	wait = min(max(wait, hint), p.MaxDelay)
	left := p.MaxTotalWait - t.waited
	if hint > left || left <= 0 {
		return true, t.final(e)
	}
	wait = min(wait, left)

	last := &t.attempts[len(t.attempts)-1]
	last.Wait = wait
	if err := p.Sleep(ctx, wait); err != nil {
		last.Interrupted = true
		return true, t.final(e)
	}
	t.waited += wait
	return false, nil
}

// final returns e with the attempts of every try.
func (t *tries) final(e *gollmiver.Error) error {
	out := *e
	out.Wire.Attempts = t.attempts
	return &out
}

// merge adds earlier tries' attempts to an error that arrived mid-stream.
func (t *tries) merge(err error) error {
	var e *gollmiver.Error
	if len(t.attempts) == 0 || !errors.As(err, &e) {
		return err
	}
	out := *e
	out.Wire.Attempts = append(append([]gollmiver.Attempt(nil), t.attempts...), e.Wire.Attempts...)
	return &out
}

func jitter(d time.Duration, frac float64) time.Duration {
	if frac <= 0 {
		return d
	}
	return time.Duration(float64(d) * (1 + frac*(2*rand.Float64()-1)))
}

// Some providers say how long to wait only in the message, e.g.
// "please try again after 20 seconds".
var waitHint = regexp.MustCompile(`(?i)try again (?:in|after) (\d+(?:\.\d+)?) ?s(?:ec(?:ond)?s?)?\b`)

func hintFromMessage(msg string) time.Duration {
	m := waitHint.FindStringSubmatch(msg)
	if m == nil {
		return 0
	}
	s, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0
	}
	return time.Duration(s * float64(time.Second))
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
