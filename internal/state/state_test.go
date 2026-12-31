package state

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestAcquireLock_BasicAndRelease(t *testing.T) {
	root := t.TempDir()
	lockPath := filepath.Join(root, "mintmedia.lock")

	release, err := AcquireLock(lockPath)
	if err != nil {
		t.Fatalf("AcquireLock error: %v", err)
	}
	if _, err := os.Stat(lockPath); err != nil {
		t.Fatalf("expected lock file to exist: %v", err)
	}

	_, err = AcquireLock(lockPath)
	if err == nil {
		_ = release()
		t.Fatalf("expected error, got nil")
	}
	if !errors.Is(err, ErrAlreadyRunning) {
		_ = release()
		t.Fatalf("expected ErrAlreadyRunning, got: %v", err)
	}

	if err := release(); err != nil {
		t.Fatalf("release error: %v", err)
	}
	if _, running, err := CheckLock(lockPath); err != nil || running {
		t.Fatalf("CheckLock after release = %v, %v, want not running", running, err)
	}

	release2, err := AcquireLock(lockPath)
	if err != nil {
		t.Fatalf("AcquireLock after release error: %v", err)
	}
	if err := release2(); err != nil {
		t.Fatalf("release2 error: %v", err)
	}
}

// leftoverLocks are files a daemon could leave behind without holding the lock.
// The first names a live process, as when a PID is reused after a crash.
func leftoverLocks() map[string]string {
	return map[string]string{
		"live pid":  fmt.Sprintf("pid=%d\nstarted=%s\n", os.Getppid(), time.Now().Format(time.RFC3339)),
		"empty":     "",
		"malformed": "not a valid lock file",
	}
}

func TestLeftoverLockIsNotHeld(t *testing.T) {
	for name, contents := range leftoverLocks() {
		t.Run(name, func(t *testing.T) {
			lockPath := filepath.Join(t.TempDir(), "mintmedia.lock")
			if err := os.WriteFile(lockPath, []byte(contents), 0o644); err != nil {
				t.Fatalf("write leftover lock: %v", err)
			}

			info, running, err := CheckLock(lockPath)
			if err != nil || running || info != (LockInfo{}) {
				t.Fatalf("CheckLock = %+v, %v, %v, want not running", info, running, err)
			}

			release, err := AcquireLock(lockPath)
			if err != nil {
				t.Fatalf("AcquireLock over leftover lock: %v", err)
			}
			defer func() { _ = release() }()

			info, running, err = CheckLock(lockPath)
			if err != nil || !running || info.PID != os.Getpid() || info.Started.IsZero() {
				t.Fatalf("CheckLock = %+v, %v, %v, want running as pid %d", info, running, err, os.Getpid())
			}
		})
	}
}

func TestAcquireLock_WaitsOutStatusCheck(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "mintmedia.lock")
	f, err := os.Create(lockPath)
	if err != nil {
		t.Fatalf("create lock file: %v", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_SH); err != nil {
		t.Fatalf("take shared lock: %v", err)
	}
	timer := time.AfterFunc(60*time.Millisecond, func() { _ = f.Close() })
	defer timer.Stop()

	release, err := AcquireLock(lockPath)
	if err != nil {
		t.Fatalf("AcquireLock during a status check: %v", err)
	}
	_ = release()
}

func TestWaitUntilReleased(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "mintmedia.lock")
	release, err := AcquireLock(lockPath)
	if err != nil {
		t.Fatalf("AcquireLock error: %v", err)
	}
	defer func() { _ = release() }()
	wait := func(pid int) error {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		return WaitUntilReleased(ctx, lockPath, LockInfo{PID: pid}, 5*time.Millisecond)
	}

	if err := wait(os.Getpid()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("wait on a held lock = %v, want deadline exceeded", err)
	}
	// Another daemon has taken over, so the one being waited on is gone.
	if err := wait(os.Getppid()); err != nil {
		t.Fatalf("wait after a takeover = %v, want nil", err)
	}
	if err := release(); err != nil {
		t.Fatalf("release error: %v", err)
	}
	if err := wait(os.Getpid()); err != nil {
		t.Fatalf("wait on a released lock = %v, want nil", err)
	}
}

func TestCheckLock_AbsentLockIsNotRunning(t *testing.T) {
	root := t.TempDir()
	lockPath := filepath.Join(root, "mintmedia.lock")

	info, running, err := CheckLock(lockPath)
	if err != nil {
		t.Fatalf("CheckLock error: %v", err)
	}
	if running {
		t.Fatalf("running = true, want false for absent lock")
	}
	if info != (LockInfo{}) {
		t.Fatalf("info = %+v, want zero value", info)
	}
}

func TestCheckLock_HeldButMalformedReturnsError(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "mintmedia.lock")
	release, err := AcquireLock(lockPath)
	if err != nil {
		t.Fatalf("AcquireLock error: %v", err)
	}
	defer func() { _ = release() }()
	if err := os.WriteFile(lockPath, []byte("garbage"), 0o644); err != nil {
		t.Fatalf("overwrite lock: %v", err)
	}

	if _, _, err := CheckLock(lockPath); err == nil {
		t.Fatalf("expected error for a held lock with no PID, got nil")
	}
}
