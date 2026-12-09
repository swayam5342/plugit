package oauth

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
)

// rotator is a token endpoint that accepts any refresh token, records it,
// and answers with a fresh access token and a rotated refresh token.
type rotator struct {
	mu        sync.Mutex
	presented []string
	n         int
	failNext  int // the next failNext grants answer 503 without rotating
}

func newRotator(t *testing.T) (*rotator, Config) {
	t.Helper()
	r := &rotator{}
	a := newAuthServer(t, func(w http.ResponseWriter, req *http.Request) {
		_ = req.ParseForm()
		if req.PostForm.Get("grant_type") != "refresh_token" {
			reply(w, 400, map[string]string{"error": "unsupported_grant_type"})
			return
		}
		r.mu.Lock()
		r.presented = append(r.presented, req.PostForm.Get("refresh_token"))
		if r.failNext > 0 {
			r.failNext--
			r.mu.Unlock()
			reply(w, 503, map[string]string{"error": "temporarily_unavailable"})
			return
		}
		r.n++
		n := r.n
		r.mu.Unlock()
		reply(w, 200, map[string]any{"access_token": fmt.Sprintf("access-%d", n), "refresh_token": rotated(n), "expires_in": 3600})
	})
	return r, Config{Flow: DeviceCode, TokenURL: a.URL + "/token", ClientID: "public-client"}
}

func rotated(n int) string { return fmt.Sprintf("test-refresh-token-rot-%d", n) }

func (r *rotator) sent() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.presented)
}

// When another process has rotated the token since this Source last
// refreshed, the grant uses the stored token, never the stale one.
func TestRefreshUsesStoredWhenAnotherProcessRotated(t *testing.T) {
	r, cfg := newRotator(t)
	store := &memStore{v: refresh1}
	s := NewSource(cfg, http.DefaultClient, store, nil, nil)
	if tok, err := s.Token(t.Context()); err != nil || tok != "access-1" {
		t.Fatalf("Token = %q, %v", tok, err)
	}
	const other = "test-refresh-token-from-other-process"
	store.set(other)
	s.Invalidate()
	if tok, err := s.Token(t.Context()); err != nil || tok != "access-2" {
		t.Fatalf("second Token = %q, %v", tok, err)
	}
	if got, want := r.sent(), []string{refresh1, other}; !slices.Equal(got, want) {
		t.Errorf("refresh tokens sent = %v, want %v", got, want)
	}
	if v, _ := store.snapshot(); v != rotated(2) {
		t.Errorf("stored = %q, want %q", v, rotated(2))
	}
}

// When only the save of the rotated token fails, Token still returns the
// access token, keeps the new refresh token in memory (pending), logs a
// warning without the token, and the next refresh presents the pending
// token and retries the save.
func TestRefreshSaveFailureKeepsTokens(t *testing.T) {
	r, cfg := newRotator(t)
	store := &memStore{v: refresh1, saveErr: errors.New("keyring locked")}
	var logs bytes.Buffer
	s := NewSource(cfg, http.DefaultClient, store, nil, slog.New(slog.NewTextHandler(&logs, nil)))

	tok, err := s.Token(t.Context())
	if err != nil || tok != "access-1" {
		t.Fatalf("Token = %q, %v; want the access token despite the failed save", tok, err)
	}
	const warning = "could not save the rotated OAuth refresh token; keeping it in memory and retrying on the next refresh"
	if !strings.Contains(logs.String(), warning) {
		t.Errorf("no warning logged:\n%s", logs.String())
	}
	if strings.Contains(logs.String(), rotated(1)) || strings.Contains(logs.String(), refresh1) {
		t.Errorf("warning leaks a refresh token:\n%s", logs.String())
	}
	if !slices.Contains(s.Secrets(), rotated(1)) {
		t.Error("pending refresh token not in Secrets")
	}

	store.mu.Lock()
	store.saveErr = nil
	store.mu.Unlock()
	s.Invalidate()
	if tok, err := s.Token(t.Context()); err != nil || tok != "access-2" {
		t.Fatalf("second Token = %q, %v", tok, err)
	}
	s.Invalidate()
	if _, err := s.Token(t.Context()); err != nil {
		t.Fatalf("third Token: %v", err)
	}
	if got, want := r.sent(), []string{refresh1, rotated(1), rotated(2)}; !slices.Equal(got, want) {
		t.Errorf("refresh tokens sent = %v, want %v (the pending token, then the saved one)", got, want)
	}
	v, saves := store.snapshot()
	if want := []string{rotated(1), rotated(2), rotated(3)}; !slices.Equal(saves, want) {
		t.Errorf("saves = %v, want %v (the failed save retried)", saves, want)
	}
	if v != rotated(3) {
		t.Errorf("stored = %q, want %q", v, rotated(3))
	}
}

// A grant that fails after a failed save (a 5xx, not a save failure)
// spends nothing: the pending token stays pending over the same stored
// token, and the next refresh presents it, succeeds and saves.
func TestRefreshPendingSurvivesGrantFailure(t *testing.T) {
	r, cfg := newRotator(t)
	store := &memStore{v: refresh1, saveErr: errors.New("keyring locked")}
	s := NewSource(cfg, http.DefaultClient, store, nil, nil)
	if _, err := s.Token(t.Context()); err != nil {
		t.Fatalf("Token: %v", err)
	}
	if s.pending != rotated(1) || s.pendingOver != refresh1 {
		t.Fatalf("after the failed save: pending over = %q, want %q", s.pendingOver, refresh1)
	}

	store.mu.Lock()
	store.saveErr = nil
	store.mu.Unlock()
	r.mu.Lock()
	r.failNext = 1
	r.mu.Unlock()
	s.Invalidate()
	if _, err := s.Token(t.Context()); err == nil {
		t.Fatal("second Token succeeded; want the 503 grant error")
	}
	if s.pending != rotated(1) || s.pendingOver != refresh1 {
		t.Errorf("after the failed grant: pending kept = %v, pending over = %q, want the pending token kept over %q",
			s.pending == rotated(1), s.pendingOver, refresh1)
	}

	s.Invalidate()
	if tok, err := s.Token(t.Context()); err != nil || tok != "access-2" {
		t.Fatalf("third Token = %q, %v", tok, err)
	}
	if got, want := r.sent(), []string{refresh1, rotated(1), rotated(1)}; !slices.Equal(got, want) {
		t.Errorf("refresh tokens sent = %v, want %v (the pending token, retried)", got, want)
	}
	if v, _ := store.snapshot(); v != rotated(2) {
		t.Errorf("stored = %q, want %q", v, rotated(2))
	}
	if s.pending != "" || s.pendingOver != "" {
		t.Error("pending not cleared after the successful save")
	}
}

// A pending token yields to a newer stored one: if the store no longer
// holds the token the pending one replaced, someone else (another process,
// or a fresh plugit auth) wrote a newer token, and the grant uses it.
func TestRefreshPendingYieldsToNewerStoredToken(t *testing.T) {
	r, cfg := newRotator(t)
	store := &memStore{v: refresh1, saveErr: errors.New("keyring locked")}
	s := NewSource(cfg, http.DefaultClient, store, nil, nil)
	if _, err := s.Token(t.Context()); err != nil {
		t.Fatalf("Token: %v", err)
	}
	const fresh = "test-refresh-token-fresh-sign-in"
	store.mu.Lock()
	store.v, store.saveErr = fresh, nil
	store.mu.Unlock()
	s.Invalidate()
	if _, err := s.Token(t.Context()); err != nil {
		t.Fatalf("second Token: %v", err)
	}
	if got, want := r.sent(), []string{refresh1, fresh}; !slices.Equal(got, want) {
		t.Errorf("refresh tokens sent = %v, want %v", got, want)
	}
}

// A store error that isn't a save failure (no token, lock timeout) fails
// the call.
func TestRefreshStoreErrorFails(t *testing.T) {
	_, cfg := newRotator(t)
	boom := errors.New("another plugit process is refreshing")
	s := NewSource(cfg, http.DefaultClient, failStore{boom}, nil, nil)
	if _, err := s.Token(t.Context()); !errors.Is(err, boom) {
		t.Errorf("err = %v, want %v", err, boom)
	}
}

type failStore struct{ err error }

func (f failStore) Refresh(context.Context, func(string) (string, error)) error { return f.err }
