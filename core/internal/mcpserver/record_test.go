package mcpserver

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/swayam5342/plugit/core/internal/invoke"
	"github.com/swayam5342/plugit/core/internal/policy"
)

type recorded struct {
	mu    sync.Mutex
	calls []CallRecord
}

func (r *recorded) Record(c CallRecord) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, c)
}

func (r *recorded) last(t *testing.T) CallRecord {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.calls) == 0 {
		t.Fatal("no call recorded")
	}
	return r.calls[len(r.calls)-1]
}

func callLog(rec *recorded, args LogArgs, preview bool) *CallLog {
	return &CallLog{Recorder: rec, API: "pets", Toolset: "default", Args: args, Preview: preview}
}

// Every call is recorded with redacted metadata (SPEC §3.7 step 9, M4 exit).
func TestCallsAreRecorded(t *testing.T) {
	rec := &recorded{}
	r := setup(t, Config{Tools: served(listPets), Mode: policy.ReadOnly, Log: callLog(rec, LogArgsRedacted, false)}, nil)
	if _, err := r.call(t, "listPets", map[string]any{"limit": 5}); err != nil {
		t.Fatal(err)
	}
	c := rec.last(t)
	if c.API != "pets" || c.Toolset != "default" || c.Tool != "listPets" || c.Op != "GET /pets" ||
		c.Outcome != OutcomeOK || c.Code != "HTTP 200" || c.Bytes == 0 || c.Time.IsZero() || c.Duration < 0 {
		t.Errorf("record = %+v", c)
	}
	if string(c.Args) != `{"limit":5}` || c.Preview != "" || c.Error != "" {
		t.Errorf("args=%s preview=%q error=%q", c.Args, c.Preview, c.Error)
	}
}

// The secret the upstream echoes back never reaches the call log: not in
// the error, the preview or the arguments.
func TestRecordsAreRedacted(t *testing.T) {
	echo := func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"bad token ` + req.Header.Get("Authorization") + `"}`))
	}
	withSecretArg := tool("GET /pets", "listPets", qparam("limit", false, `{"type":"integer"}`), qparam("note", false, `{"type":"string"}`), qparam("api_key", false, `{"type":"string"}`))
	rec := &recorded{}
	r := setup(t, Config{Tools: served(withSecretArg), Mode: policy.ReadOnly, Log: callLog(rec, LogArgsRedacted, true),
		Cred: invoke.Credential{Type: "bearer", Secret: secret}}, echo)
	if _, err := r.call(t, "listPets", map[string]any{"note": "my " + secret, "api_key": "xyz-not-a-real-key"}); err != nil {
		t.Fatal(err)
	}
	c := rec.last(t)
	if c.Outcome != OutcomeUpstreamError || c.Code != "HTTP 401" || c.Error == "" || c.Preview == "" {
		t.Errorf("record = %+v", c)
	}
	all, _ := json.Marshal(c)
	for _, leak := range []string{secret, "xyz-not-a-real-key"} {
		if strings.Contains(string(all), leak) {
			t.Errorf("record leaks %q: %s", leak, all)
		}
	}
}

func TestRecordOutcomes(t *testing.T) {
	rec := &recorded{}
	r := setup(t, Config{Tools: served(listPets, createPet), Mode: policy.ConfirmWrites, Log: callLog(rec, LogArgsNone, false)}, nil)

	if _, err := r.call(t, "createPet", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	if c := rec.last(t); c.Outcome != OutcomeDenied || c.Tool != "createPet" || c.Error == "" {
		t.Errorf("confirm: %+v", c)
	}
	if _, err := r.call(t, "listPets", map[string]any{"limit": 1000}); err != nil {
		t.Fatal(err)
	}
	if c := rec.last(t); c.Outcome != OutcomeInvalid || c.Args != nil {
		t.Errorf("invalid (log.args none): %+v", c)
	}
}

func TestRecordPanicAndFullArgs(t *testing.T) {
	rec := &recorded{}
	r := setup(t, Config{Tools: served(listPets), Mode: policy.ReadOnly, Doer: &panicDoer{}, Log: callLog(rec, LogArgsFull, false)}, nil)
	if _, err := r.call(t, "listPets", map[string]any{"limit": 2}); err != nil {
		t.Fatal(err)
	}
	if c := rec.last(t); c.Outcome != OutcomeFailed || string(c.Args) != `{"limit":2}` {
		t.Errorf("panic: %+v", c)
	}
}

// Tools that never reach a handler (unlisted) aren't recorded, and a nil
// CallLog records nothing.
func TestNoCallLog(t *testing.T) {
	r := setup(t, Config{Tools: served(listPets), Mode: policy.ReadOnly}, nil)
	if _, err := r.call(t, "listPets", map[string]any{}); err != nil {
		t.Fatal(err)
	}
}

// The Recorder gets every field store.Call used to get, for each outcome,
// and the outcome strings are the call log's (logs and stats --json read
// them back).
func TestRecorderGetsCallRecord(t *testing.T) {
	status500 := func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"boom"}`))
	}
	cases := []struct {
		name     string
		cfg      Config
		upstream http.HandlerFunc
		tool     string
		args     map[string]any
		calls    int
		want     Outcome
		wantStr  string
		code     string
	}{
		{"ok", Config{Tools: served(listPets), Mode: policy.ReadOnly}, nil, "listPets", map[string]any{"limit": 5}, 1, OutcomeOK, "ok", "HTTP 200"},
		{"upstream", Config{Tools: served(listPets), Mode: policy.ReadOnly}, status500, "listPets", map[string]any{"limit": 5}, 1, OutcomeUpstreamError, "upstream_error", "HTTP 500"},
		{"denied", Config{Tools: served(createPet), Mode: policy.ConfirmWrites}, nil, "createPet", map[string]any{}, 1, OutcomeDenied, "denied", ""},
		{"invalid", Config{Tools: served(listPets), Mode: policy.ReadOnly}, nil, "listPets", map[string]any{"limit": 1000}, 1, OutcomeInvalid, "invalid", ""},
		{"rate limited", Config{Tools: []Tool{{Tool: listPets, Limit: limiter(1)}}, Mode: policy.ReadOnly}, nil, "listPets", map[string]any{"limit": 5}, 2, OutcomeRateLimited, "rate_limited", ""},
		{"error", Config{Tools: served(listPets), Mode: policy.ReadOnly, Doer: &panicDoer{}}, nil, "listPets", map[string]any{"limit": 5}, 1, OutcomeFailed, "error", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := &recorded{}
			tc.cfg.Log = callLog(rec, LogArgsRedacted, true)
			r := setup(t, tc.cfg, tc.upstream)
			for range tc.calls {
				if _, err := r.call(t, tc.tool, tc.args); err != nil {
					t.Fatal(err)
				}
			}
			c := rec.last(t)
			if c.Outcome != tc.want || string(c.Outcome) != tc.wantStr || c.Code != tc.code {
				t.Errorf("outcome=%q code=%q, want %q %q", c.Outcome, c.Code, tc.wantStr, tc.code)
			}
			op := map[string]string{"listPets": "GET /pets", "createPet": "POST /pets"}[tc.tool]
			if c.API != "pets" || c.Toolset != "default" || c.Tool != tc.tool || c.Op != op ||
				c.Time.IsZero() || c.Time.Location() != time.UTC || c.Duration < 0 || c.Preview == "" {
				t.Errorf("record = %+v", c)
			}
			if wantArgs, _ := json.Marshal(tc.args); string(c.Args) != string(wantArgs) {
				t.Errorf("args = %s, want %s", c.Args, wantArgs)
			}
			if (c.Error == "") != (tc.want == OutcomeOK) {
				t.Errorf("error = %q for outcome %q", c.Error, c.Outcome)
			}
			if (c.Bytes > 0) != (tc.code != "") {
				t.Errorf("bytes = %d for code %q", c.Bytes, c.Code)
			}
		})
	}
}
