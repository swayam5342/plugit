// Package isolate runs spec parsing in a child process (SPEC §5.3, T2).
//
// libopenapi parses on goroutines it starts itself, and a panic on one of
// them cannot be recovered: in-process, one hostile spec would crash plugit
// (pb33f/libopenapi#705). The parent re-executes the host binary with
// ChildArg, sends the spec on stdin and reads the manifest from stdout. A
// crash, malformed output, oversized output or a timeout in the child becomes
// an ordinary error in the parent.
//
// Every host binary, plugit or an embedder, must call the hook first in main:
//
//	if isolate.IsParseChild() { os.Exit(isolate.RunParseChild()) }
//
// A host that skips it fails with ErrNoChildHook instead of parsing.
//
// The child gets an almost empty environment, so secrets held in the
// parent's env vars never reach the code that handles untrusted input.
package isolate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/swayam5342/plugit/core/internal/formats"
	"github.com/swayam5342/plugit/core/internal/ingest"
	"github.com/swayam5342/plugit/core/internal/naming"
	"github.com/swayam5342/plugit/core/internal/protocol/graphql"
	"github.com/swayam5342/plugit/core/internal/protocol/rest/openapi"
	"github.com/swayam5342/plugit/core/model"
)

// ChildArg is the hidden first argument that turns a host into a parse child.
const ChildArg = "__parse"

// childEnv marks a parse child's environment. Parse refuses to run where it is
// set: a host that skipped the hook and parses again recurses one level only.
const childEnv = "PLUGIT_PARSE_CHILD"

// childMark opens every child response. ChildMain writes it before it parses
// anything, so a child that crashes mid-parse still proves it was a child,
// while a host that skipped the hook never writes it.
const childMark = `{"`

// Defaults applied when the corresponding Runner field is zero.
const (
	DefaultTimeout   = 30 * time.Second
	DefaultMaxOutput = 256 << 20
	maxRequest       = 64 << 20
)

// Sentinel errors callers can match with errors.Is.
var (
	ErrParserCrashed = errors.New("spec parser crashed")
	ErrParseTimeout  = errors.New("spec parser timed out")
	ErrNoChildHook   = errors.New("the parse child did not start: call core.RunParseChild first in main (see docs/architecture.md)")
)

// IsParseChild reports whether this process was started as a parse child.
func IsParseChild() bool { return len(os.Args) > 1 && os.Args[1] == ChildArg }

// RunParseChild runs the parse child on the process's stdin and stdout and
// returns its exit code.
func RunParseChild() int { return ChildMain(os.Stdin, os.Stdout) }

// request is what the parent sends the child on stdin: the source bytes and
// the parse Request, the only parse configuration that crosses the boundary.
type request struct {
	Spec    []byte         `json:"spec"`
	Request ingest.Request `json:"request"`
}

type response struct {
	Manifest *model.Manifest `json:"manifest,omitempty"`
	Err      string          `json:"err,omitempty"`
	Kind     string          `json:"kind,omitempty"`
}

var errorKinds = []struct {
	kind string
	err  error
}{
	{"unsupported", openapi.ErrUnsupportedSpec},
	{"unsupported-format", ingest.ErrUnsupportedFormat},
	{"ref-too-deep", openapi.ErrRefTooDeep},
	{"ref-cycle", openapi.ErrRefCycle},
	{"panic", openapi.ErrParserPanic},
	{"invalid", openapi.ErrInvalidSpec},
	{"graphql-unsupported", graphql.ErrUnsupportedSpec},
}

// Runner starts parse children: Exe with Args, an environment of only Env
// (plus SystemRoot on Windows), at most Timeout and MaxOutput bytes of output
// (zero means DefaultTimeout and DefaultMaxOutput). Exe must call the hook.
type Runner struct {
	Exe       string
	Args      []string
	Env       []string
	Timeout   time.Duration
	MaxOutput int64
}

// NewRunner returns a Runner that re-executes the current binary.
func NewRunner() (*Runner, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("locating plugit binary: %w", err)
	}
	return &Runner{Exe: exe, Args: []string{ChildArg}}, nil
}

// Parse is a format parse (openapi, postman, graphql-sdl, …) in a child
// process. req.Format names the format to use, skipping detection; "" detects.
func Parse(ctx context.Context, data []byte, req ingest.Request) (*model.Manifest, error) {
	r, err := NewRunner()
	if err != nil {
		return nil, err
	}
	return r.Parse(ctx, data, req)
}

// Parse runs one parse child; req is as for the package-level Parse.
func (r *Runner) Parse(ctx context.Context, data []byte, req ingest.Request) (*model.Manifest, error) {
	if os.Getenv(childEnv) != "" {
		return nil, ErrNoChildHook
	}
	timeout, maxOut := r.Timeout, r.MaxOutput
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	if maxOut <= 0 {
		maxOut = DefaultMaxOutput
	}
	in, err := json.Marshal(request{Spec: data, Request: req})
	if err != nil {
		return nil, fmt.Errorf("encoding parse request: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, r.Exe, r.Args...) // #nosec G204 -- our own binary, fixed arguments
	// The marker goes last: exec keeps the last value of a key, so r.Env cannot clear it.
	cmd.Env = append(append(minimalEnv(), r.Env...), childEnv+"=1")
	cmd.Stdin = bytes.NewReader(in)
	stdout := &cappedBuffer{max: maxOut, onOverflow: cancel}
	stderr := &cappedBuffer{max: 4 << 10}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.WaitDelay = 2 * time.Second

	runErr := cmd.Run()
	switch {
	case stdout.overflowed():
		return nil, fmt.Errorf("%w: output exceeded %d bytes", ErrParserCrashed, maxOut)
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return nil, fmt.Errorf("%w after %v", ErrParseTimeout, timeout)
	case runErr != nil && cmd.ProcessState == nil:
		return nil, fmt.Errorf("%w: starting the child: %w", ErrParserCrashed, runErr)
	case !bytes.HasPrefix(stdout.Bytes(), []byte(childMark)):
		return nil, ErrNoChildHook
	case runErr != nil:
		return nil, fmt.Errorf("%w: %w%s", ErrParserCrashed, runErr, firstLine(stderr.String()))
	}

	var resp response
	if err := json.Unmarshal(stdout.Bytes(), &resp); err != nil {
		return nil, fmt.Errorf("%w: malformed output: %w", ErrParserCrashed, err)
	}
	if resp.Err != "" {
		return nil, childError{msg: resp.Err, kind: resp.Kind}
	}
	if resp.Manifest == nil {
		return nil, fmt.Errorf("%w: empty result", ErrParserCrashed)
	}
	return resp.Manifest, nil
}

// ChildMain is the child side: it reads one request from stdin, parses it
// and writes one response to stdout. It returns the process exit code.
func ChildMain(stdin io.Reader, stdout io.Writer) int {
	_, _ = io.WriteString(stdout, childMark)
	var req request
	data, err := io.ReadAll(io.LimitReader(stdin, maxRequest+1))
	if err == nil && len(data) > maxRequest {
		err = errors.New("request too large")
	}
	if err == nil {
		err = json.Unmarshal(data, &req)
	}
	if err != nil {
		writeResponse(stdout, response{Err: "reading parse request: " + err.Error()})
		return 2
	}

	m, err := ingest.Dispatch(formats.Ordered(), req.Spec, req.Request)
	if err != nil {
		resp := response{Err: err.Error()}
		for _, k := range errorKinds {
			if errors.Is(err, k.err) {
				resp.Kind = k.kind
				break
			}
		}
		writeResponse(stdout, resp)
		return 0
	}
	writeResponse(stdout, response{Manifest: m})
	return 0
}

func writeResponse(w io.Writer, r response) {
	b, err := json.Marshal(r)
	if err != nil || !bytes.HasPrefix(b, []byte(childMark)) {
		b = []byte(`{"err":"encoding parse response failed"}`)
	}
	_, _ = w.Write(b[len(childMark):]) // ChildMain already wrote childMark
}

type childError struct {
	msg, kind string
}

func (e childError) Error() string { return e.msg }

func (e childError) Unwrap() error {
	for _, k := range errorKinds {
		if k.kind == e.kind {
			return k.err
		}
	}
	return nil
}

// minimalEnv is the child's environment: nothing from the parent except what
// Windows needs to load system DLLs.
func minimalEnv() []string {
	if runtime.GOOS == "windows" {
		if root := os.Getenv("SystemRoot"); root != "" {
			return []string{"SystemRoot=" + root}
		}
	}
	return []string{}
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	line, _, _ := strings.Cut(s, "\n")
	return " (" + naming.CleanText(line, 200) + ")"
}

type cappedBuffer struct {
	mu         sync.Mutex
	buf        bytes.Buffer
	max        int64
	over       bool
	onOverflow func()
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.over {
		return 0, errors.New("output limit exceeded")
	}
	if int64(c.buf.Len()+len(p)) > c.max {
		c.over = true
		if c.onOverflow != nil {
			c.onOverflow()
		}
		return 0, errors.New("output limit exceeded")
	}
	return c.buf.Write(p)
}

func (c *cappedBuffer) overflowed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.over
}

func (c *cappedBuffer) Bytes() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.Bytes()
}

func (c *cappedBuffer) String() string { return string(c.Bytes()) }
