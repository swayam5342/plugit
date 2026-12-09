package mcpserver

import (
	"encoding/json"
	"time"
)

// Outcome is how a call ended. The strings are the call log's: `plugit
// logs` and `plugit stats --json` print them.
type Outcome string

// Call outcomes.
const (
	OutcomeOK            Outcome = "ok"
	OutcomeUpstreamError Outcome = "upstream_error"
	OutcomeDenied        Outcome = "denied"
	OutcomeInvalid       Outcome = "invalid"
	OutcomeRateLimited   Outcome = "rate_limited"
	OutcomeFailed        Outcome = "error"
)

// CallRecord is one call as the call log gets it. Every text field is
// already redacted.
type CallRecord struct {
	Time     time.Time
	API      string
	Toolset  string
	Tool     string
	Op       string
	Outcome  Outcome
	Code     string
	Duration time.Duration
	Bytes    int
	Args     json.RawMessage
	Preview  string
	Error    string
}

// Recorder takes one record per call. Record must not block the call.
type Recorder interface {
	Record(CallRecord)
}

// LogArgs says how call arguments are recorded. The strings are
// config.LogArgs'.
type LogArgs string

// How call arguments are recorded.
const (
	LogArgsNone     LogArgs = "none"
	LogArgsRedacted LogArgs = "redacted"
	LogArgsFull     LogArgs = "full"
)

// CallLog sends one redacted record per call to the call log (SPEC §3.7
// step 9).
type CallLog struct {
	Recorder Recorder
	API      string
	Toolset  string
	Args     LogArgs
	Preview  bool
}
