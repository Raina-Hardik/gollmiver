// Package record saves real provider replies as test fixtures.
//
// Recording runs only when GOLLMIVER_RECORD=1 (see `mise run record`). It
// saves response bodies, never request or response headers, so API keys
// never reach a fixture. Account identifiers some providers put in bodies
// (user and organization IDs) are redacted. Tests replay the saved bodies
// without a network.
package record

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Enabled reports whether this run records fixtures.
func Enabled() bool { return os.Getenv("GOLLMIVER_RECORD") == "1" }

// Key returns the first of the named environment variables that is set,
// or skips the test.
func Key(t *testing.T, names ...string) string {
	t.Helper()
	for _, n := range names {
		if v := os.Getenv(n); v != "" {
			return v
		}
	}
	t.Skipf("none of %v is set", names)
	return ""
}

// Client returns an HTTP client that saves response bodies, overwriting
// what was there: the first to path, later ones to Nth(path, n).
func Client(t *testing.T, path string) *http.Client {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	return &http.Client{Transport: &saver{t: t, path: path}}
}

type saver struct {
	t    *testing.T
	path string
	n    int
}

// Nth names the fixture for the nth response (1-based) of one scenario:
// path itself for the first, then "name-2.ext" and so on.
func Nth(path string, n int) string {
	if n <= 1 {
		return path
	}
	ext := filepath.Ext(path)
	return strings.TrimSuffix(path, ext) + "-" + strconv.Itoa(n) + ext
}

func (s *saver) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	s.n++
	path := Nth(s.path, s.n)
	status := resp.StatusCode
	var buf bytes.Buffer
	resp.Body = &tee{r: io.TeeReader(resp.Body, &buf), c: resp.Body, done: func() {
		if err := os.WriteFile(path, Redact(buf.Bytes()), 0o644); err != nil {
			s.t.Error(err)
		}
		statusFile := path + ".status"
		if status == http.StatusOK {
			_ = os.Remove(statusFile)
		} else if err := os.WriteFile(statusFile, []byte(strconv.Itoa(status)+"\n"), 0o644); err != nil {
			s.t.Error(err)
		}
	}}
	return resp, nil
}

// tee saves what was read when the body is closed.
type tee struct {
	r    io.Reader
	c    io.Closer
	done func()
}

func (t *tee) Read(p []byte) (int, error) { return t.r.Read(p) }

func (t *tee) Close() error {
	t.done()
	return t.c.Close()
}

// Status returns the HTTP status recorded with the fixture at path: the
// number in path+".status", or 200 if there is none.
func Status(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path + ".status")
	if os.IsNotExist(err) {
		return http.StatusOK
	}
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// accountIDs matches JSON string fields that identify the account.
var accountIDs = regexp.MustCompile(`("(?:user_id|org_id|organization|organization_id|account_id)"\s*:\s*)"[^"]*"`)

// Redact replaces account identifiers in a reply body with "redacted".
func Redact(b []byte) []byte {
	return accountIDs.ReplaceAll(b, []byte(`$1"redacted"`))
}
