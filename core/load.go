package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/swayam5342/plugit/core/internal/ingest"
	"github.com/swayam5342/plugit/core/internal/isolate"
	"github.com/swayam5342/plugit/core/internal/protocol/graphql"
	"github.com/swayam5342/plugit/core/internal/protocol/rest/har"
	"github.com/swayam5342/plugit/core/model"
)

// LoadOptions configure Load. The zero value detects the format and parses
// in the isolated child.
type LoadOptions struct {
	Format           string // "openapi", "postman", "har", "graphql-sdl", "graphql-introspection"; "" detects
	Prefix           string // tool-name prefix
	AllowUnsafePaths bool   // accept REST paths with spaces, ".." or backslashes
	// GraphQL: selection depth and field budget of the generated documents
	// (zero is the default, 2 and 100), and response fields to compile into
	// them: toolset name → tool key → fields (see Override.ResponseFields).
	SelectionDepth, MaxFields int
	ResponseFields            map[string]map[string][]string
	Endpoint                  string // the API's endpoint, recorded in the manifest; a HAR capture is scrubbed for it ("" surveys its origins)
	// HAR: the path-templating version (0 is LatestHARTemplating) and the
	// param patterns ("/users/{}") that turn literal segments into params.
	HARTemplating int
	HARParams     []string
	// Trusted parses in this process, ONLY for input you trust: a parser
	// panic on a parser goroutine would crash the program. The default
	// (false) parses in the child.
	Trusted bool
	Runner  *ParseRunner // how the child is started; nil is the default
}

// ParseRunner starts the parse child: Exe (this program when "") with Args
// (the hook's argument when nil), an environment of only Env, at most
// Timeout (30 s when zero) and MaxOutput bytes of output (256 MiB when
// zero). Exe must run the hook first in main. The child's environment also
// carries PLUGIT_PARSE_CHILD=1; a host whose own environment carries it makes
// every child Load fail closed with ErrNoChildHook (a Trusted Load parses in
// process and doesn't start a child).
type ParseRunner struct {
	Exe       string
	Args, Env []string
	Timeout   time.Duration
	MaxOutput int64
}

// LoadResult is what Load returns.
type LoadResult struct {
	Manifest *model.Manifest
	Snapshot []byte   // what the app saves as source.snapshot; nil = the input as is
	Advice   []string // hints for stderr; never persisted, never sent to the model
}

// SnapshotFor is what to save as the snapshot of input: Snapshot, or input
// itself when the format keeps no scrubbed copy.
func (r LoadResult) SnapshotFor(input []byte) []byte {
	return ingest.Result{Snapshot: r.Snapshot}.SnapshotFor(input)
}

// Load parses an API description (OpenAPI 3.x, Swagger 2.0, a Postman
// collection, a HAR capture, a GraphQL SDL schema or introspection result)
// into a manifest.
// The input is untrusted: it is parsed in a child process (see the package
// doc) unless o.Trusted. Errors wrap ErrUnsupportedFormat, ErrInvalidSpec,
// ErrUnsupportedSpec, ErrParseTimeout, ErrParserCrashed or ErrNoChildHook
// where they apply.
func Load(ctx context.Context, data []byte, o LoadOptions) (LoadResult, error) {
	req := o.request()
	var res ingest.Result
	var err error
	if o.Trusted {
		res, err = parseInProcess(data, req)
	} else {
		var r *isolate.Runner
		if r, err = runner(o.Runner); err == nil {
			res, err = r.Parse(ctx, data, req)
		}
	}
	if err != nil {
		return LoadResult{}, markUnsupported(err)
	}
	return LoadResult{Manifest: res.Manifest, Snapshot: res.Snapshot, Advice: res.Advice}, nil
}

func runner(p *ParseRunner) (*isolate.Runner, error) {
	var pr ParseRunner
	if p != nil {
		pr = *p
	}
	if pr.Exe == "" {
		exe, err := os.Executable()
		if err != nil {
			return nil, fmt.Errorf("locating this program: %w", err)
		}
		pr.Exe = exe
	}
	if pr.Args == nil {
		pr.Args = []string{isolate.ChildArg}
	}
	return &isolate.Runner{Exe: pr.Exe, Args: pr.Args, Env: pr.Env, Timeout: pr.Timeout, MaxOutput: pr.MaxOutput}, nil
}

// parseInProcess is the child's parse, here. A panic on this goroutine
// becomes ErrParserCrashed; one on a parser's own goroutine can't be caught.
func parseInProcess(data []byte, req ingest.Request) (res ingest.Result, err error) {
	defer func() {
		if r := recover(); r != nil {
			res, err = ingest.Result{}, fmt.Errorf("%w: %v", ErrParserCrashed, r)
		}
	}()
	return isolate.Dispatch(data, req)
}

// markUnsupported makes a GraphQL refusal or an unsupported HAR match
// ErrUnsupportedSpec too, so callers branch on one sentinel for every
// format. A schema gqlparser rejected, or a broken introspection result, is
// ErrInvalidSpec instead.
func markUnsupported(err error) error {
	if (errors.Is(err, graphql.ErrUnsupportedSpec) || errors.Is(err, har.ErrUnsupportedHAR)) &&
		!errors.Is(err, ErrUnsupportedSpec) && !errors.Is(err, ErrInvalidSpec) {
		return marked{err: err, also: ErrUnsupportedSpec}
	}
	return err
}

type marked struct{ err, also error }

func (e marked) Error() string   { return e.err.Error() }
func (e marked) Unwrap() []error { return []error{e.err, e.also} }
