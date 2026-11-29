package conformance

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"testing"
)

// Capture is an HTTP client that answers every request with one fixture
// and keeps the last request, for testing a driver without a server.
type Capture struct {
	Request *http.Request
	Body    []byte
	reply   []byte
}

// NewCapture returns a Capture that replies with the file at path.
func NewCapture(t *testing.T, path string) *Capture {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return &Capture{reply: b}
}

// Client returns the HTTP client to put in Config.HTTPClient.
func (c *Capture) Client() *http.Client { return &http.Client{Transport: c} }

// RoundTrip records r and returns the fixture.
func (c *Capture) RoundTrip(r *http.Request) (*http.Response, error) {
	c.Request = r
	c.Body, _ = io.ReadAll(r.Body)
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(bytes.NewReader(c.reply)),
		Request:    r,
	}, nil
}
