package conformance

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// StallServer sends first (one or more SSE events) and then nothing, until
// the client gives up. It returns the server's URL.
func StallServer(t *testing.T, first string) string {
	t.Helper()
	done := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(first))
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-done:
		}
	}))
	t.Cleanup(func() { close(done); ts.Close() })
	return ts.URL
}
