//go:build unix

package oauthstore

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// tryLock takes an exclusive flock on f without blocking. flock locks
// belong to the open file description, so two opens of the lock file
// exclude each other even within one process.
func tryLock(f *os.File) (bool, error) {
	for {
		err := unix.Flock(fd(f), unix.LOCK_EX|unix.LOCK_NB)
		switch {
		case err == nil:
			return true, nil
		case errors.Is(err, unix.EINTR):
			continue
		case errors.Is(err, unix.EWOULDBLOCK):
			return false, nil
		default:
			return false, err
		}
	}
}

func unlock(f *os.File) error { return unix.Flock(fd(f), unix.LOCK_UN) }

func fd(f *os.File) int { return int(f.Fd()) }
