package record

import "testing"

func TestRedact(t *testing.T) {
	in := `{"error":{"message":"x"},"user_id":"org_abc", "organization" : "org-1","id":"keep"}`
	want := `{"error":{"message":"x"},"user_id":"redacted", "organization" : "redacted","id":"keep"}`
	if got := string(Redact([]byte(in))); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
