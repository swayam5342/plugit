// Package oauthstore keeps an API's OAuth refresh token in the OS keyring
// and serializes its rotation across plugit processes with a lock file.
//
// Two plugit processes can serve the same API (say Claude Desktop and
// Cursor). Refresh tokens are often single-use, and an authorization server
// that sees one reused may revoke the whole token family and sign the user
// out. KeyringStore.Refresh therefore loads, refreshes and saves while
// holding an exclusive OS file lock on <root>/data/oauth/<api>.lock. The OS
// releases the lock if the process dies.
//
// plugit remove leaves the item in place, so the stored value is
// "<label>:<token>", where the label is a hash of what the token was issued
// for (KeyringStore.Binding). A token with any other label is never used.
package oauthstore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	core "github.com/swayam5342/plugit-core"
	"github.com/swayam5342/plugit/internal/config"
	"github.com/swayam5342/plugit/internal/secrets"
)

// KeyringService is the keyring service refresh tokens are stored under.
const KeyringService = "plugit"

// DefaultLockTimeout is how long Refresh waits for another process's
// refresh when LockTimeout is zero.
const DefaultLockTimeout = 30 * time.Second

// lockPoll is the wait between attempts to take the lock.
const lockPoll = 50 * time.Millisecond

// RefreshTokenKey is the keyring key of api's refresh token.
func RefreshTokenKey(api string) string { return "oauth-refresh-" + api }

// RefreshTokenRef is the refresh token's keyring item, for messages.
func RefreshTokenRef(api string) string {
	return "keyring:" + KeyringService + "/" + RefreshTokenKey(api)
}

// KeyringSetter writes an OS keyring item.
type KeyringSetter interface {
	Set(service, key, value string) error
}

// KeyringStore is a core.RefreshStore over the OS keyring. Every value
// shares state only through the keyring and the lock file, as separate
// processes do.
type KeyringStore struct {
	Get secrets.KeyringGetter
	Set KeyringSetter
	API string
	// Binding names what the token was issued for. A token saved under one
	// binding can't be loaded under another.
	Binding     string
	LockPath    string
	LockTimeout time.Duration
}

var _ core.RefreshStore = KeyringStore{}

// Load reads the stored refresh token without taking the lock (a read-only
// check, as plugit doctor does). A token saved under another Binding, or
// unlabelled by plugit v0.3.2 and earlier, is ErrNoRefreshToken.
func (k KeyringStore) Load() (string, error) {
	if k.Get == nil {
		return "", core.ErrNoRefreshToken
	}
	v, err := k.Get.Get(KeyringService, RefreshTokenKey(k.API))
	switch {
	case errors.Is(err, secrets.ErrKeyringItemNotFound), err == nil && v == "":
		return "", fmt.Errorf("%w (plugit auth %s)", core.ErrNoRefreshToken, k.API)
	case err != nil:
		return "", fmt.Errorf("%w: reading %s", secrets.ErrKeyring, RefreshTokenRef(k.API))
	}
	token, ok := strings.CutPrefix(v, k.label())
	if !ok || token == "" {
		return "", fmt.Errorf("%w (%s was not issued for the current settings, so it is not used; plugit auth %s)", core.ErrNoRefreshToken, RefreshTokenRef(k.API), k.API)
	}
	return token, nil
}

// label is a hash because Windows caps a keyring value at 2560 bytes, which
// the token needs.
func (k KeyringStore) label() string {
	sum := sha256.Sum256([]byte(k.Binding))
	return hex.EncodeToString(sum[:]) + ":"
}

// Refresh loads the stored token, calls fn with it and stores what fn
// returns when it differs, all while holding the API's lock file. A failed
// save wraps core.ErrRefreshSave.
func (k KeyringStore) Refresh(ctx context.Context, fn func(current string) (next string, err error)) error {
	unlock, err := k.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	current, err := k.Load()
	if err != nil {
		return err
	}
	next, err := fn(current)
	if err != nil {
		return err
	}
	if next == current {
		return nil
	}
	if err := k.save(next); err != nil {
		return fmt.Errorf("%w: %w", core.ErrRefreshSave, err)
	}
	return nil
}

// Save stores a refresh token (plugit auth after sign-in) under the lock,
// so it can't interleave with a running refresh.
func (k KeyringStore) Save(ctx context.Context, token string) error {
	unlock, err := k.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	return k.save(token)
}

func (k KeyringStore) save(v string) error {
	if k.Set == nil {
		return errors.New("no keyring to store the refresh token in")
	}
	if err := k.Set.Set(KeyringService, RefreshTokenKey(k.API), k.label()+v); err != nil {
		return fmt.Errorf("%w: could not store %s", secrets.ErrKeyring, RefreshTokenRef(k.API))
	}
	return nil
}

// lock takes the API's lock file, waiting up to LockTimeout for another
// process to release it. The returned func releases it.
func (k KeyringStore) lock(ctx context.Context) (func(), error) {
	if k.LockPath == "" {
		return nil, errors.New("no OAuth lock file path to serialize the refresh with")
	}
	if err := config.EnsureDir(filepath.Dir(k.LockPath)); err != nil {
		return nil, k.lockErr(err)
	}
	f, err := os.OpenFile(k.LockPath, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, k.lockErr(err)
	}
	timeout := k.LockTimeout
	if timeout <= 0 {
		timeout = DefaultLockTimeout
	}
	deadline := time.Now().Add(timeout)
	for {
		ok, err := tryLock(f)
		if err != nil {
			_ = f.Close()
			return nil, k.lockErr(err)
		}
		if ok {
			return func() {
				_ = unlock(f)
				_ = f.Close()
			}, nil
		}
		if !time.Now().Before(deadline) {
			_ = f.Close()
			return nil, fmt.Errorf("another plugit process is refreshing the OAuth token for %s (waited %s); try again", k.API, timeout)
		}
		t := time.NewTimer(min(lockPoll, time.Until(deadline)))
		select {
		case <-ctx.Done():
			t.Stop()
			_ = f.Close()
			return nil, fmt.Errorf("waiting for the OAuth lock: %w", ctx.Err())
		case <-t.C:
		}
	}
}

// lockErr names the API and the OS error but never the lock file's path:
// the error reaches the model through invoke, and the path holds the
// user's home directory. Only a bare errno is path-free for sure.
func (k KeyringStore) lockErr(err error) error {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return fmt.Errorf("locking the OAuth token store for %s: %w", k.API, errno)
	}
	return fmt.Errorf("locking the OAuth token store for %s: its directory can't be created or secured", k.API)
}
