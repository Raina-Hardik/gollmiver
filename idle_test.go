package gollmiver_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/retry"
)

// paced streams chunks with a delay before each, and can stop sending.
type paced struct {
	gap    time.Duration
	chunks int
	stall  bool
}

func (paced) Name() string                         { return "paced" }
func (paced) Capabilities() gollmiver.Capabilities { return gollmiver.Capabilities{} }
func (p paced) Complete(context.Context, gollmiver.Request) (*gollmiver.Response, error) {
	return nil, errors.New("unused")
}
func (p paced) Stream(ctx context.Context, _ gollmiver.Request) gollmiver.Stream {
	return func(yield func(gollmiver.Chunk, error) bool) {
		for i := range p.chunks {
			select {
			case <-ctx.Done():
				yield(gollmiver.Chunk{}, &gollmiver.Error{Driver: "paced", Err: ctx.Err()})
				return
			case <-time.After(p.gap):
			}
			if !yield(gollmiver.Chunk{Text: string(rune('a' + i))}, nil) {
				return
			}
		}
		if p.stall {
			<-ctx.Done()
			yield(gollmiver.Chunk{}, &gollmiver.Error{Driver: "paced", Err: ctx.Err()})
			return
		}
		yield(gollmiver.Chunk{Response: &gollmiver.Response{}}, nil)
	}
}

func TestSteadyStreamNotCut(t *testing.T) {
	// 5 chunks 30ms apart take 150ms in total, well over the 50ms timeout,
	// but no single gap is.
	p := gollmiver.Wrap(paced{gap: 30 * time.Millisecond, chunks: 5}, gollmiver.StreamIdleTimeout(50*time.Millisecond))
	if _, err := gollmiver.Collect(p.Stream(context.Background(), gollmiver.Request{})); err != nil {
		t.Fatalf("steady stream cut: %v", err)
	}
}

func TestStallEndsStream(t *testing.T) {
	p := gollmiver.Wrap(paced{gap: time.Millisecond, chunks: 2, stall: true}, gollmiver.StreamIdleTimeout(50*time.Millisecond))
	start := time.Now()
	_, err := gollmiver.Collect(p.Stream(context.Background(), gollmiver.Request{}))
	var e *gollmiver.Error
	if !errors.As(err, &e) || !errors.Is(err, gollmiver.ErrStreamIdle) || e.Class() != gollmiver.ClassTimeout {
		t.Fatalf("err = %v", err)
	}
	if e.Partial == nil || e.Partial.Text() != "ab" {
		t.Errorf("partial = %+v", e.Partial)
	}
	if time.Since(start) > time.Second {
		t.Error("stall took too long to end")
	}
}

func TestCallerCancelIsNotIdle(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	p := gollmiver.Wrap(paced{gap: time.Millisecond, chunks: 1, stall: true}, gollmiver.StreamIdleTimeout(time.Minute))
	go func() { time.Sleep(20 * time.Millisecond); cancel() }()
	_, err := gollmiver.Collect(p.Stream(ctx, gollmiver.Request{}))
	if errors.Is(err, gollmiver.ErrStreamIdle) || !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want the caller's cancellation", err)
	}
}

// stallFirst stalls before any chunk on its first call, then streams.
type stallFirst struct{ calls *int }

func (stallFirst) Name() string                         { return "stall-first" }
func (stallFirst) Capabilities() gollmiver.Capabilities { return gollmiver.Capabilities{} }
func (stallFirst) Complete(context.Context, gollmiver.Request) (*gollmiver.Response, error) {
	return nil, errors.New("unused")
}
func (s stallFirst) Stream(ctx context.Context, _ gollmiver.Request) gollmiver.Stream {
	*s.calls++
	first := *s.calls == 1
	return func(yield func(gollmiver.Chunk, error) bool) {
		if first {
			<-ctx.Done()
			yield(gollmiver.Chunk{}, &gollmiver.Error{Driver: "stall-first", Err: ctx.Err()})
			return
		}
		if yield(gollmiver.Chunk{Text: "ok"}, nil) {
			yield(gollmiver.Chunk{Response: &gollmiver.Response{}}, nil)
		}
	}
}

func TestRetryAfterStallBeforeFirstChunk(t *testing.T) {
	calls := 0
	p := gollmiver.Wrap(stallFirst{calls: &calls},
		retry.New(retry.Policy{Sleep: func(context.Context, time.Duration) error { return nil }}),
		gollmiver.StreamIdleTimeout(50*time.Millisecond))
	if _, err := gollmiver.Collect(p.Stream(context.Background(), gollmiver.Request{})); err != nil || calls != 2 {
		t.Errorf("err %v after %d calls; want a retry after the stall", err, calls)
	}

	// A stall after the first chunk is not retried.
	calls = 0
	q := gollmiver.Wrap(paced{gap: time.Millisecond, chunks: 1, stall: true},
		retry.New(retry.Policy{Sleep: func(context.Context, time.Duration) error { return nil }}),
		gollmiver.StreamIdleTimeout(50*time.Millisecond))
	if _, err := gollmiver.Collect(q.Stream(context.Background(), gollmiver.Request{})); !errors.Is(err, gollmiver.ErrStreamIdle) {
		t.Errorf("err = %v", err)
	}
}
