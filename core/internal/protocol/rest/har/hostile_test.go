package har

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/swayam5342/plugit/core/internal/ingest"
)

// hostileValues are the values in secrets.har that secretToken doesn't
// match: the plan's T20 list beyond the SeCrEt markers.
var hostileValues = []string{
	"test-secret-q", "test-secret-qtoken", "test-secret-form-password", "test-secret-page@example.test",
	"eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiJ0ZXN0LXNlY3JldC1qd3QifQ.dGVzdC1zZWNyZXQtand0LXNpZ25hdHVyZQ",
	"dGVzdC1zZWNyZXQtc2Vzc2lvbi03S3E5_x-Y", "ghp_testsecret0000000000000000000000fake",
	"test-secret-alice", "test-secret-bob", "test-secret-resp-b64", "eyJ0b2tlbiI6InRlc3Qtc2VjcmV0LXJlc3AtYjY0In0",
	"192.0.2.1",
}

// TestScrubHostileValues (T20): the JWT, base64url, ghp_ and email path
// segments become params, and no listed value, raw or escaped, reaches a
// scrub or a survey.
func TestScrubHostileValues(t *testing.T) {
	data := readFixture(t, hostileDir+"/secrets.har")
	for _, v := range hostileValues {
		// test-secret-resp-b64 is planted only base64-encoded, as the response text after it.
		if !bytes.Contains(data, []byte(v)) && v != "test-secret-resp-b64" {
			t.Fatalf("%s is not planted in secrets.har", v)
		}
	}
	for _, ep := range []string{"", apiEndpoint} {
		out, adv, err := Scrub(data, ingest.Options{Endpoint: ep})
		if err != nil {
			t.Fatalf("%q: %v", ep, err)
		}
		all := string(out) + strings.Join(adv, "\n")
		for _, v := range hostileValues {
			for _, form := range []string{v, url.QueryEscape(v), url.PathEscape(v)} {
				if strings.Contains(all, form) {
					t.Errorf("%q: %s survived:\n%s", ep, form, all)
				}
			}
		}
		if ep == "" {
			continue
		}
		for _, p := range []string{`"path":"/sessions/{sessions_id}"`, `"path":"/users/{users_id}/profile","count":3`} {
			if !strings.Contains(string(out), p) {
				t.Errorf("no %s: %s", p, out)
			}
		}
	}
}

// largeHAR is a capture of entries GET requests on apiEndpoint, each with
// a body bytes response, as a "with content" export has.
func largeHAR(entries, body int) []byte {
	text, _ := json.Marshal(strings.Repeat(`{"id":1,"name":"rex"},`, body/22))
	var b bytes.Buffer
	b.Grow(entries * (len(text) + 300))
	b.WriteString(`{"log":{"version":"1.2","creator":{"name":"test","version":"1"},"entries":[`)
	for i := range entries {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"_resourceType":"fetch","request":{"method":"GET","url":"%s/items/%d?page=%d","headers":[{"name":"Accept","value":"application/json"}]},"response":{"status":200,"content":{"mimeType":"application/json","text":%s}}}`,
			apiEndpoint, i, i, text)
	}
	b.WriteString(`]}}`)
	return b.Bytes()
}

// TestScrubLargeHARWithinBudget (Review Focus 3): a ~200 MB "with content"
// capture of 5,500 entries scrubs inside the child timeout, keeping the
// first MaxEntries.
func TestScrubLargeHARWithinBudget(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a 200 MB capture")
	}
	data := largeHAR(MaxEntries+500, 29<<10)
	if len(data) < 190<<20 || len(data) > MaxInputBytes {
		t.Fatalf("capture is %d MiB, want about 200", len(data)>>20)
	}
	budget := 10 * time.Second
	if raceEnabled {
		budget *= 5
	}
	start := time.Now()
	out, _, err := Scrub(data, ingest.Options{Endpoint: apiEndpoint})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("scrubbed %d MiB in %v", len(data)>>20, elapsed)
	if elapsed > budget {
		t.Errorf("Scrub took %v, want under %v", elapsed, budget)
	}
	if d := decodeOut(t, out); d.Skipped.OverLimit != 500 {
		t.Errorf("OverLimit = %d, want 500", d.Skipped.OverLimit)
	}
}
