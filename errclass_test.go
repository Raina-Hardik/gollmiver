package gollmiver_test

import (
	"context"
	"fmt"
	"net"
	"testing"

	"github.com/agnisys/gollmiver"
)

func TestErrorClass(t *testing.T) {
	for _, tc := range []struct {
		err  gollmiver.Error
		want gollmiver.ErrorClass
	}{
		{gollmiver.Error{StatusCode: 401}, gollmiver.ClassAuth},
		{gollmiver.Error{StatusCode: 429, Code: "rate_limit_exceeded"}, gollmiver.ClassRateLimit},
		{gollmiver.Error{StatusCode: 429, Code: "insufficient_quota"}, gollmiver.ClassQuota},
		{gollmiver.Error{StatusCode: 429, Message: "The engine is currently overloaded"}, gollmiver.ClassOverloaded},
		{gollmiver.Error{StatusCode: 529}, gollmiver.ClassOverloaded},
		{gollmiver.Error{StatusCode: 200, Code: "overloaded_error"}, gollmiver.ClassOverloaded},
		{gollmiver.Error{StatusCode: 502}, gollmiver.ClassServer},
		{gollmiver.Error{StatusCode: 400}, gollmiver.ClassInvalid},
		{gollmiver.Error{StatusCode: 404, Code: "not_found_error"}, gollmiver.ClassInvalid},
		{gollmiver.Error{Err: fmt.Errorf("x: %w", gollmiver.ErrMissingParam)}, gollmiver.ClassInvalid},
		{gollmiver.Error{Err: &net.OpError{Op: "dial", Err: fmt.Errorf("refused")}}, gollmiver.ClassNetwork},
		{gollmiver.Error{Err: context.Canceled}, gollmiver.ClassCanceled},
		{gollmiver.Error{Err: context.DeadlineExceeded}, gollmiver.ClassTimeout},
	} {
		if got := tc.err.Class(); got != tc.want {
			t.Errorf("%+v: class %q, want %q", tc.err, got, tc.want)
		}
	}
	if gollmiver.ClassQuota.Retryable() || !gollmiver.ClassOverloaded.Retryable() {
		t.Error("Retryable is wrong")
	}
}
