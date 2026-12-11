package isolate

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/swayam5342/plugit/core/internal/ingest"
)

// TestMain calls the hook first, so the test binary re-executed with
// ChildArg, exactly as a host binary is, is a parse child.
func TestHookTestBinary(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "specs", "petstore3.json"))
	if err != nil {
		t.Fatal(err)
	}
	r := &Runner{Exe: os.Args[0], Args: []string{ChildArg}}
	mRes, err := r.Parse(t.Context(), data, ingest.Request{Options: ingest.Options{Prefix: "pets"}})
	m := mRes.Manifest
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(m.Tools) == 0 {
		t.Fatal("no tools parsed")
	}
}

func TestLoadWithoutChildHookErrors(t *testing.T) {
	for _, mode := range []string{"nohook-usage", "nohook-silent", "nohook-parse"} {
		t.Run(mode, func(t *testing.T) {
			r := runner(mode)
			r.Timeout = 20 * time.Second
			start := time.Now()
			_, err := r.Parse(t.Context(), []byte(spec), ingest.Request{})
			if !errors.Is(err, ErrNoChildHook) {
				t.Fatalf("err = %v, want ErrNoChildHook", err)
			}
			if errors.Is(err, ErrParserCrashed) {
				t.Errorf("a missing hook is not a parser crash: %v", err)
			}
			if d := time.Since(start); d > 10*time.Second {
				t.Errorf("took %v: the host recursed instead of failing fast", d)
			}
		})
	}
}

// A process that is itself a parse child refuses to start another one, so a
// host that skipped the hook recurses at most one level deep.
func TestParseRefusesInsideAParseChild(t *testing.T) {
	t.Setenv(childEnv, "1")
	_, err := runner("parse").Parse(t.Context(), []byte(spec), ingest.Request{})
	if !errors.Is(err, ErrNoChildHook) {
		t.Fatalf("err = %v, want ErrNoChildHook", err)
	}
}

func TestChildCarriesMarkerRunnerEnvCannotOverride(t *testing.T) {
	r := runner("dumpenv")
	r.Env = append(r.Env, childEnv+"=0")
	_, err := r.Parse(t.Context(), []byte(spec), ingest.Request{})
	if err == nil {
		t.Fatal("dumpenv child returns its environment as an error")
	}
	if !strings.Contains(err.Error(), childEnv+"=1") || strings.Contains(err.Error(), childEnv+"=0") {
		t.Errorf("child env = %q, want %s=1 only", err, childEnv)
	}
}

func TestNoChildHookMessageNamesTheFix(t *testing.T) {
	if !strings.Contains(ErrNoChildHook.Error(), "RunParseChild") {
		t.Errorf("ErrNoChildHook = %q, want it to name RunParseChild", ErrNoChildHook)
	}
}

// A parse child that cannot start at all is a crash, not a missing hook.
func TestParseMissingBinaryIsNotNoHook(t *testing.T) {
	r := &Runner{Exe: filepath.Join(t.TempDir(), "no-such-binary"), Args: []string{ChildArg}}
	_, err := r.Parse(t.Context(), []byte(spec), ingest.Request{})
	if !errors.Is(err, ErrParserCrashed) || errors.Is(err, ErrNoChildHook) {
		t.Fatalf("err = %v, want ErrParserCrashed only", err)
	}
}
