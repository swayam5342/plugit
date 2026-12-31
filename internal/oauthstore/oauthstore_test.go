package oauthstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	core "github.com/swayam5342/plugit-core"
	"github.com/swayam5342/plugit/internal/secrets"
)

const (
	api      = "pets"
	itemKey  = "plugit/oauth-refresh-pets"
	firstRT  = "test-refresh-token-0"
	lockWait = 30 * time.Second
)

// fakeKeyring is an in-memory keyring shared by every store in a test, as
// the OS keyring is shared by every plugit process.
type fakeKeyring struct {
	mu     sync.Mutex
	items  map[string]string
	setErr error
	sets   int
}

// newKeyring holds rt as a store with no Binding saves it.
func newKeyring(rt string) *fakeKeyring {
	k := &fakeKeyring{items: map[string]string{}}
	if rt != "" {
		k.items[itemKey] = KeyringStore{}.label() + rt
	}
	return k
}

func (k *fakeKeyring) Get(service, key string) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	v, ok := k.items[service+"/"+key]
	if !ok {
		return "", secrets.ErrKeyringItemNotFound
	}
	return v, nil
}

func (k *fakeKeyring) Set(service, key, value string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.sets++
	if k.setErr != nil {
		return k.setErr
	}
	k.items[service+"/"+key] = value
	return nil
}

func (k *fakeKeyring) get() string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.items[itemKey]
}

func (k *fakeKeyring) setCount() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.sets
}

// familyServer is a token endpoint with single-use refresh tokens: issuing
// a new one marks the presented one used, presenting a used one revokes the
// whole family, and once revoked every refresh fails.
type familyServer struct {
	*httptest.Server
	mu      sync.Mutex
	issued  map[string]bool
	used    map[string]bool
	revoked bool
	n       int
}

func newFamilyServer(t *testing.T, first string) *familyServer {
	t.Helper()
	f := &familyServer{issued: map[string]bool{first: true}, used: map[string]bool{}}
	f.Server = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.Close)
	return f
}

func (f *familyServer) handle(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	rt := r.PostForm.Get("refresh_token")
	// Widen the window between a client reading the stored token and the
	// server marking it used, so an unserialized pair of clients collides.
	time.Sleep(5 * time.Millisecond)
	f.mu.Lock()
	var next string
	switch {
	case f.revoked, !f.issued[rt]:
	case f.used[rt]:
		f.revoked = true
	default:
		f.used[rt] = true
		f.n++
		next = fmt.Sprintf("test-refresh-token-%d", f.n)
		f.issued[next] = true
	}
	n := f.n
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if next == "" {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
		return
	}
	// expires_in under a minute: the Source refreshes on every call.
	_ = json.NewEncoder(w).Encode(map[string]any{"access_token": fmt.Sprintf("access-%d", n), "refresh_token": next, "expires_in": 30})
}

func (f *familyServer) state() (revoked bool, refreshes int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.revoked, f.n
}

// deviceToken is one process's access-token source: the device flow
// against f, a loopback test server (so private addresses are allowed).
func deviceToken(t *testing.T, f *familyServer, store core.RefreshStore) func(context.Context) (string, error) {
	t.Helper()
	cred, err := core.OAuthCredentials(core.OAuthConfig{Flow: "device_code", TokenURL: f.URL + "/token", DeviceURL: f.URL + "/device", ClientID: "public-client",
		Store: store, Network: core.NetworkOptions{AllowPrivate: true}}).Credential(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return cred.Token
}

func lockPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "data", "oauth", api+".lock")
}

// Two plugit processes for one API (say Claude Desktop and Cursor) share the
// keyring item. Each refresh must load, rotate and save under the lock, so
// neither ever presents a token the other already used.
func TestRefreshConcurrentProcessesNoReuse(t *testing.T) {
	f := newFamilyServer(t, firstRT)
	kr := newKeyring(firstRT)
	lock := lockPath(t)
	const calls = 20
	var wg sync.WaitGroup
	var mu sync.Mutex
	var errs []error
	for range 2 {
		// Each "process" has its own store value and Source; only the
		// keyring and the lock file path are shared.
		store := KeyringStore{Get: kr, Set: kr, API: api, LockPath: lock, LockTimeout: lockWait}
		token := deviceToken(t, f, store)
		for range calls {
			wg.Go(func() {
				if _, err := token(t.Context()); err != nil {
					mu.Lock()
					errs = append(errs, err)
					mu.Unlock()
				}
			})
		}
	}
	wg.Wait()
	revoked, n := f.state()
	if len(errs) > 0 || revoked {
		t.Fatalf("revoked=%v, %d of %d calls failed, first: %v", revoked, len(errs), 2*calls, errs)
	}
	if n != 2*calls {
		t.Errorf("%d refreshes, want %d (expiry forced on every call)", n, 2*calls)
	}
	if got, want := kr.get(), (KeyringStore{}).label()+fmt.Sprintf("test-refresh-token-%d", n); got != want {
		t.Errorf("stored token = %q, want the last issued %q", got, want)
	}
}

// holdLock takes the lock through a second store and keeps it until the
// returned release func is called; release reports the holder's error.
func holdLock(t *testing.T, kr *fakeKeyring, lock string) (release func() error) {
	t.Helper()
	held, rel := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		holder := KeyringStore{Get: kr, Set: kr, API: api, LockPath: lock, LockTimeout: lockWait}
		done <- holder.Refresh(context.Background(), func(cur string) (string, error) {
			close(held)
			<-rel
			return cur, nil
		})
	}()
	select {
	case <-held:
	case err := <-done:
		t.Fatalf("holder: %v", err)
	}
	return func() error { close(rel); return <-done }
}

// While another process holds the lock, Refresh waits up to LockTimeout and
// then fails with a message that says what is going on.
func TestLockTimeoutClearError(t *testing.T) {
	kr := newKeyring(firstRT)
	lock := lockPath(t)
	release := holdLock(t, kr, lock)
	waiter := KeyringStore{Get: kr, Set: kr, API: api, LockPath: lock, LockTimeout: 200 * time.Millisecond}
	start := time.Now()
	err := waiter.Refresh(t.Context(), func(string) (string, error) {
		t.Error("fn ran while another process held the lock")
		return "", nil
	})
	waited := time.Since(start)
	if herr := release(); herr != nil {
		t.Errorf("holder: %v", herr)
	}
	if err == nil || !strings.Contains(err.Error(), "another plugit process is refreshing the OAuth token for pets (waited 200ms); try again") {
		t.Errorf("err = %v", err)
	}
	if waited < 200*time.Millisecond {
		t.Errorf("gave up after %s, before the timeout", waited)
	}
	// Released: the lock can be taken again.
	if err := waiter.Refresh(t.Context(), func(cur string) (string, error) { return cur, nil }); err != nil {
		t.Errorf("after release: %v", err)
	}
}

// Waiting for the lock stops when the context is done.
func TestLockWaitHonoursContext(t *testing.T) {
	kr := newKeyring(firstRT)
	lock := lockPath(t)
	release := holdLock(t, kr, lock)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	err := KeyringStore{Get: kr, Set: kr, API: api, LockPath: lock}.Refresh(ctx, func(cur string) (string, error) { return cur, nil })
	if herr := release(); herr != nil {
		t.Errorf("holder: %v", herr)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want context.DeadlineExceeded", err)
	}
}

// A failed keyring save is ErrRefreshSave (so the Source keeps the token in
// memory), keeps the keyring message, and never shows the token.
func TestRefreshSaveFailureIsErrRefreshSave(t *testing.T) {
	kr := newKeyring(firstRT)
	kr.setErr = errors.New("keyring locked")
	store := KeyringStore{Get: kr, Set: kr, API: api, LockPath: lockPath(t)}
	err := store.Refresh(t.Context(), func(string) (string, error) { return "test-refresh-token-new", nil })
	if !errors.Is(err, core.ErrRefreshSave) || !errors.Is(err, secrets.ErrKeyring) {
		t.Fatalf("err = %v, want ErrRefreshSave and ErrKeyring", err)
	}
	if !strings.Contains(err.Error(), "could not store keyring:plugit/oauth-refresh-pets") || strings.Contains(err.Error(), "test-refresh-token") {
		t.Errorf("err = %v", err)
	}

	// No keyring to write to is a save failure too.
	store.Set = nil
	if err := store.Refresh(t.Context(), func(string) (string, error) { return "test-refresh-token-new", nil }); !errors.Is(err, core.ErrRefreshSave) {
		t.Errorf("nil Set: err = %v, want ErrRefreshSave", err)
	}
}

// An unchanged token isn't written back; fn's error is returned as is.
func TestRefreshUnchangedAndFnError(t *testing.T) {
	kr := newKeyring(firstRT)
	store := KeyringStore{Get: kr, Set: kr, API: api, LockPath: lockPath(t)}
	var got string
	if err := store.Refresh(t.Context(), func(cur string) (string, error) { got = cur; return cur, nil }); err != nil {
		t.Fatal(err)
	}
	if got != firstRT || kr.setCount() != 0 {
		t.Errorf("fn got %q, %d sets; want the stored token and no write", got, kr.setCount())
	}
	boom := errors.New("invalid_grant")
	if err := store.Refresh(t.Context(), func(string) (string, error) { return "test-refresh-token-x", boom }); !errors.Is(err, boom) || kr.setCount() != 0 {
		t.Errorf("err = %v, %d sets", err, kr.setCount())
	}
}

// With nothing stored, Refresh says to run plugit auth and never calls fn.
func TestRefreshNoToken(t *testing.T) {
	store := KeyringStore{Get: newKeyring(""), API: api, LockPath: lockPath(t)}
	err := store.Refresh(t.Context(), func(string) (string, error) {
		t.Error("fn called without a token")
		return "", nil
	})
	if !errors.Is(err, core.ErrNoRefreshToken) || !strings.Contains(err.Error(), "plugit auth pets") {
		t.Errorf("err = %v", err)
	}
	if _, err := (KeyringStore{API: api}).Load(); !errors.Is(err, core.ErrNoRefreshToken) {
		t.Errorf("no keyring: Load err = %v", err)
	}
}

// Refresh refuses to run unlocked.
func TestRefreshNeedsLockPath(t *testing.T) {
	store := KeyringStore{Get: newKeyring(firstRT), API: api}
	if err := store.Refresh(t.Context(), func(cur string) (string, error) { return cur, nil }); err == nil {
		t.Error("Refresh without a LockPath succeeded")
	}
}

// Save (plugit auth) writes the signed-in token under the same lock.
func TestSave(t *testing.T) {
	kr := newKeyring("")
	lock := lockPath(t)
	store := KeyringStore{Get: kr, Set: kr, API: api, LockPath: lock}
	if err := store.Save(t.Context(), "test-refresh-token-signed-in"); err != nil {
		t.Fatal(err)
	}
	if v, err := store.Load(); err != nil || v != "test-refresh-token-signed-in" {
		t.Errorf("Load = %q, %v", v, err)
	}
	if err := (KeyringStore{API: api, LockPath: lock}).Save(t.Context(), "test-refresh-token-y"); err == nil || strings.Contains(err.Error(), "test-refresh-token-y") {
		t.Errorf("nil Set: err = %v", err)
	}
	release := holdLock(t, kr, lock)
	err := KeyringStore{Get: kr, Set: kr, API: api, LockPath: lock, LockTimeout: 100 * time.Millisecond}.Save(t.Context(), "test-refresh-token-z")
	if herr := release(); herr != nil {
		t.Errorf("holder: %v", herr)
	}
	if err == nil || strings.Contains(kr.get(), "test-refresh-token-z") {
		t.Errorf("Save ran while the lock was held: err = %v", err)
	}
}

// The lock file is owner-only (0600) in an owner-only directory (0700).
func TestLockFilePermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix modes; on Windows config.EnsureDir gives the directory an owner-only DACL")
	}
	lock := lockPath(t)
	store := KeyringStore{Get: newKeyring(firstRT), API: api, LockPath: lock}
	if err := store.Refresh(t.Context(), func(cur string) (string, error) { return cur, nil }); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]os.FileMode{lock: 0o600, filepath.Dir(lock): 0o700} {
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := fi.Mode().Perm(); got != want {
			t.Errorf("%s mode = %o, want %o", path, got, want)
		}
	}
}

// A lock file that can't be opened or created fails with the API's name
// and the OS error but not the path: the error reaches the model through
// invoke, and the path holds the user's home directory.
func TestLockErrorHidesPath(t *testing.T) {
	for name, setup := range map[string]func(dir string) string{
		// A file where the lock's directory should be.
		"dir blocked": func(dir string) string {
			if err := os.WriteFile(filepath.Join(dir, "data"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(dir, "data", "oauth", api+".lock")
		},
		// A directory where the lock file should be.
		"lock is a dir": func(dir string) string {
			lock := filepath.Join(dir, "data", "oauth", api+".lock")
			if err := os.MkdirAll(lock, 0o700); err != nil {
				t.Fatal(err)
			}
			return lock
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			store := KeyringStore{Get: newKeyring(firstRT), API: api, LockPath: setup(dir)}
			err := store.Refresh(t.Context(), func(cur string) (string, error) { return cur, nil })
			if err == nil {
				t.Fatal("Refresh succeeded; want a lock error")
			}
			if !strings.Contains(err.Error(), "locking the OAuth token store for pets: ") {
				t.Errorf("err = %v, want it to name the API", err)
			}
			if strings.Contains(err.Error(), dir) || strings.Contains(err.Error(), filepath.Base(dir)) {
				t.Errorf("err leaks the lock path: %v", err)
			}
		})
	}
}

// A token is used only for what it was issued for. One left by a removed
// API of the same name, one whose settings were edited since, or an unlabelled
// one from an older plugit is refused before fn (the token request) runs, and
// signing in again replaces it.
func TestRefreshRefusesTokenFromAnotherSignIn(t *testing.T) {
	kr := newKeyring("")
	lock := lockPath(t)
	old := KeyringStore{Get: kr, Set: kr, API: api, Binding: "https://old.example.test/token", LockPath: lock}
	if err := old.Save(t.Context(), firstRT); err != nil {
		t.Fatal(err)
	}
	labelled := kr.get()
	store := old
	store.Binding = "https://new.example.test/token"
	for name, stored := range map[string]string{
		"another binding": labelled,
		"unlabelled":      firstRT,
		"label only":      labelled[:len(labelled)-len(firstRT)],
	} {
		t.Run(name, func(t *testing.T) {
			kr.items[itemKey] = stored
			err := store.Refresh(t.Context(), func(string) (string, error) {
				t.Error("the token was handed over for a refresh")
				return "", nil
			})
			if !errors.Is(err, core.ErrNoRefreshToken) || !strings.Contains(err.Error(), "plugit auth pets") {
				t.Errorf("err = %v", err)
			}
			if err != nil && strings.Contains(err.Error(), firstRT) {
				t.Errorf("err shows the token: %v", err)
			}
		})
	}
	if err := store.Save(t.Context(), "test-refresh-token-new"); err != nil {
		t.Fatal(err)
	}
	if v, err := store.Load(); err != nil || v != "test-refresh-token-new" {
		t.Errorf("after signing in again: Load = %q, %v", v, err)
	}
	if _, err := old.Load(); !errors.Is(err, core.ErrNoRefreshToken) {
		t.Errorf("the old settings can read the new token: %v", err)
	}
}
