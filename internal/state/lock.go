package state

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mtn-man/mintmedia/internal/paths"
)

// ReleaseFunc releases a lock previously acquired by AcquireLock.
type ReleaseFunc func() error

var (
	// ErrAlreadyRunning indicates another live instance holds the lock.
	ErrAlreadyRunning = errors.New("another instance is already running")
)

// LockInfo holds the parsed contents of a lock file.
type LockInfo struct {
	PID     int
	Started time.Time // zero value if not present in the lock file
}

// CheckLock reports whether a live process holds the lock at lockPath, and the
// lock's contents if so. An absent file, or one left behind by a process that
// has exited, is not held, whatever it contains.
// Returns an error if the lock can't be tested, or is held but can't be parsed.
func CheckLock(lockPath string) (LockInfo, bool, error) {
	f, err := os.Open(lockPath) //nolint:gosec // lockPath is always built internally from resolved config, never external input
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return LockInfo{}, false, nil
		}
		return LockInfo{}, false, fmt.Errorf("open lock file: %w", err)
	}
	defer func() { _ = f.Close() }() // also drops the shared lock

	err = tryFlock(f, syscall.LOCK_SH)
	if err == nil {
		return LockInfo{}, false, nil
	}
	if !errors.Is(err, syscall.EWOULDBLOCK) {
		return LockInfo{}, false, err
	}

	b, err := io.ReadAll(f)
	if err != nil {
		return LockInfo{}, false, fmt.Errorf("read lock file: %w", err)
	}
	info, err := parseLockContents(b)
	if err != nil {
		return LockInfo{}, false, err
	}
	return info, true, nil
}

// parseLockContents parses the key=value contents of a lock file.
// A missing or malformed pid= line is a hard error; started= is optional.
func parseLockContents(b []byte) (LockInfo, error) {
	var info LockInfo
	for ln := range strings.SplitSeq(string(b), "\n") {
		ln = strings.TrimSpace(ln)
		if v, ok := strings.CutPrefix(ln, "pid="); ok {
			pid, err := strconv.Atoi(v)
			if err != nil {
				return LockInfo{}, fmt.Errorf("parse PID from lock file: %w", err)
			}
			if pid <= 0 {
				return LockInfo{}, fmt.Errorf("parse PID from lock file: non-positive value %d", pid)
			}
			info.PID = pid
		} else if v, ok := strings.CutPrefix(ln, "started="); ok {
			if t, err := time.Parse(time.RFC3339, v); err == nil {
				info.Started = t
			}
		}
	}
	if info.PID == 0 {
		return LockInfo{}, fmt.Errorf("pid not found in lock file")
	}
	return info, nil
}

// WaitUntilReleased polls lockPath until the process in info no longer holds it
// or ctx is cancelled. It checks immediately before starting the ticker so a
// fast exit is detected without waiting a full poll cycle. A lock held by a
// different process counts as released: the one in info is gone.
func WaitUntilReleased(ctx context.Context, lockPath string, info LockInfo, pollInterval time.Duration) error {
	released := func() bool {
		now, held, err := CheckLock(lockPath)
		return err == nil && (!held || now.PID != info.PID)
	}
	if released() {
		return nil
	}
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if released() {
				return nil
			}
		}
	}
}

// CheckLock holds a shared lock for an instant, which is enough to refuse an
// exclusive one, so AcquireLock tries more than once.
const (
	acquireAttempts = 10
	acquireInterval = 50 * time.Millisecond
)

// AcquireLock takes an exclusive lock on the file at lockPath (e.g.
// <state_dir>/mintmedia.lock), creating it if needed, and writes this process's
// PID and start time into it. It returns ErrAlreadyRunning (wrapped) if another
// process holds the lock.
//
// The lock is an flock, so the kernel drops it however the process exits. The
// contents only describe the holder and never decide whether the lock is held.
//
// The file is left in place on release. Removing it would let one process lock
// the removed file while another creates and locks a new one.
func AcquireLock(lockPath string) (ReleaseFunc, error) {
	lockPath = strings.TrimSpace(lockPath)
	if lockPath == "" {
		return nil, fmt.Errorf("lock path is empty")
	}

	// Ensure parent directory exists.
	if err := paths.MkdirShared(filepath.Dir(lockPath)); err != nil {
		return nil, fmt.Errorf("create lock dir: %w", err)
	}

	f, err := os.OpenFile(lockPath, os.O_RDWR|os.O_CREATE, 0o644) //nolint:gosec // lock file (PID, timestamp) isn't credential-sensitive
	if err != nil {
		return nil, fmt.Errorf("open lock file: %w", err)
	}

	err = tryFlock(f, syscall.LOCK_EX)
	for i := 1; i < acquireAttempts && errors.Is(err, syscall.EWOULDBLOCK); i++ {
		time.Sleep(acquireInterval)
		err = tryFlock(f, syscall.LOCK_EX)
	}
	if err != nil {
		_ = f.Close()
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, err
		}
		if info, held, checkErr := CheckLock(lockPath); checkErr == nil && held {
			return nil, fmt.Errorf("%w: pid=%d lock=%s", ErrAlreadyRunning, info.PID, lockPath)
		}
		return nil, fmt.Errorf("%w: lock=%s", ErrAlreadyRunning, lockPath)
	}

	// A previous holder's PID must not be taken for this process's.
	if err := f.Truncate(0); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("clear lock file: %w", err)
	}
	// Best-effort: the lock is held either way.
	_, _ = fmt.Fprintf(f, "pid=%d\nstarted=%s\n", os.Getpid(), time.Now().Format(time.RFC3339))

	// Closing the file drops the lock. Best-effort; safe to call multiple times.
	// The closure also keeps f reachable: a collected file would be closed.
	released := false
	return func() error {
		if released {
			return nil
		}
		released = true
		return f.Close()
	}, nil
}

// tryFlock takes a shared or exclusive flock on f without waiting. The error
// wraps EWOULDBLOCK if a conflicting lock is held.
func tryFlock(f *os.File, how int) error {
	for {
		err := syscall.Flock(int(f.Fd()), how|syscall.LOCK_NB)
		if err == nil {
			return nil
		}
		if !errors.Is(err, syscall.EINTR) {
			return fmt.Errorf("lock %s: %w", f.Name(), err)
		}
	}
}
