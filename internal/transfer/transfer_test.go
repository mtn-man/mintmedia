package transfer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestCopyThenReplace_WritesFileAndEmitsDone(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src.mkv")
	dst := filepath.Join(root, "dst.mkv")
	writeFile(t, src, strings.Repeat("a", 128))

	reporter := &stubReporter{}

	xfer := NewRenameOrCopy(Options{
		Reporter: reporter,
	})

	if err := xfer.copyThenReplace(context.Background(), src, dst); err != nil {
		t.Fatalf("copyThenReplace error: %v", err)
	}

	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("read dest: %v", err)
	}
	if string(got) != strings.Repeat("a", 128) {
		t.Fatalf("dest contents mismatch")
	}

	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatalf("expected source to be removed, stat err=%v", err)
	}

	if !reporter.DoneCalled() {
		t.Fatalf("expected reporter.Done to be called")
	}
	if reporter.DoneCount() != 1 {
		t.Fatalf("done count = %d, want 1", reporter.DoneCount())
	}
}

func TestCopyThenReplace_EmitsPeriodicUpdate(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src.mkv")
	dst := filepath.Join(root, "dst.mkv")
	writeFile(t, src, strings.Repeat("p", 64*1024))

	reporter := &stubReporter{updateNotify: make(chan struct{}, 1)}
	firstChunkWritten := make(chan struct{}, 1)
	allowFirstChunk := make(chan struct{}, 1)
	allowRemainder := make(chan struct{}, 1)
	fakeTick := newFakeTicker()

	xfer := NewRenameOrCopy(Options{
		Reporter:    reporter,
		UpdateEvery: 50 * time.Millisecond,
	})
	xfer.newTicker = func(time.Duration) ticker { return fakeTick }
	xfer.copyFn = func(w io.Writer, r io.Reader) (int64, error) {
		<-allowFirstChunk

		buf := make([]byte, 1024)
		n, err := r.Read(buf)
		if n > 0 {
			written, writeErr := w.Write(buf[:n])
			if writeErr != nil {
				return int64(written), writeErr
			}
			if written != n {
				return int64(written), io.ErrShortWrite
			}
		}
		firstChunkWritten <- struct{}{}

		if err != nil && err != io.EOF {
			return int64(n), err
		}
		if err == io.EOF {
			return int64(n), nil
		}

		<-allowRemainder
		rest, restErr := io.Copy(w, r)
		return int64(n) + rest, restErr
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- xfer.copyThenReplace(context.Background(), src, dst)
	}()

	allowFirstChunk <- struct{}{}
	waitForSignal(t, firstChunkWritten, "first chunk to be written")

	fakeTick.tick(time.Now())
	waitForSignal(t, reporter.updateNotify, "reporter update callback")

	allowRemainder <- struct{}{}
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("copyThenReplace error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for copyThenReplace to return")
	}

	if reporter.UpdateCount() == 0 {
		t.Fatalf("expected at least one reporter.Update callback")
	}
	if !reporter.DoneCalled() {
		t.Fatalf("expected reporter.Done callback")
	}
	if reporter.LateUpdateCount() != 0 {
		t.Fatalf("unexpected reporter.Update calls after Done: %d", reporter.LateUpdateCount())
	}
}

func TestCopyThenReplace_ContextCanceled(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src.mkv")
	dst := filepath.Join(root, "dst.mkv")
	writeFile(t, src, "data")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	xfer := NewRenameOrCopy(Options{})
	if err := xfer.copyThenReplace(ctx, src, dst); err == nil {
		t.Fatalf("expected error, got nil")
	}

	if _, err := os.Stat(src); err != nil {
		t.Fatalf("expected source to remain, stat err=%v", err)
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatalf("expected dest to not exist, stat err=%v", err)
	}
}

func TestMove_RenameFastPath(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src.mkv")
	dst := filepath.Join(root, "dst.mkv")
	writeFile(t, src, strings.Repeat("c", 32))

	xfer := NewRenameOrCopy(Options{})
	if err := xfer.Move(context.Background(), src, dst); err != nil {
		t.Fatalf("Move error: %v", err)
	}

	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatalf("expected source to be removed, stat err=%v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("read dest: %v", err)
	}
	if string(got) != strings.Repeat("c", 32) {
		t.Fatalf("dest contents mismatch")
	}
}

func TestCopyThenReplace_NilReporter_NoCallbacks(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src.mkv")
	dst := filepath.Join(root, "dst.mkv")
	writeFile(t, src, strings.Repeat("z", 128))

	xfer := NewRenameOrCopy(Options{})
	if err := xfer.copyThenReplace(context.Background(), src, dst); err != nil {
		t.Fatalf("copyThenReplace error: %v", err)
	}

	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatalf("expected source to be removed, stat err=%v", err)
	}
	if _, err := os.Stat(dst); err != nil {
		t.Fatalf("expected destination to exist, stat err=%v", err)
	}
}

func TestMove_DestinationExists(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src.mkv")
	dst := filepath.Join(root, "dst.mkv")
	writeFile(t, src, "data")
	writeFile(t, dst, "existing")

	xfer := NewRenameOrCopy(Options{})
	err := xfer.Move(context.Background(), src, dst)
	if err == nil {
		t.Fatalf("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "destination already exists") {
		t.Fatalf("expected destination exists error, got: %v", err)
	}
	if !IsDestinationExists(err) {
		t.Fatalf("expected IsDestinationExists(err) to be true, got: %v", err)
	}

	if _, err := os.Stat(src); err != nil {
		t.Fatalf("expected source to remain, stat err=%v", err)
	}
}

func TestMove_SameDeviceRenameFailure_NoFallback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod semantics differ on windows")
	}

	root := t.TempDir()
	src := filepath.Join(root, "src.mkv")
	writeFile(t, src, strings.Repeat("d", 16))

	dstDir := filepath.Join(root, "dstdir")
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		t.Fatalf("mkdir dest dir: %v", err)
	}
	if err := os.Chmod(dstDir, 0o555); err != nil {
		t.Fatalf("chmod dest dir: %v", err)
	}
	defer func() {
		_ = os.Chmod(dstDir, 0o755)
	}()

	dst := filepath.Join(dstDir, "dst.mkv")
	xfer := NewRenameOrCopy(Options{})
	if err := xfer.Move(context.Background(), src, dst); err == nil {
		t.Fatalf("expected rename error, got nil")
	}

	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatalf("expected destination to not exist, stat err=%v", err)
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("expected source to remain, stat err=%v", err)
	}
}

// --- CleanupError ---

func TestCleanupError_NilReceiver(t *testing.T) {
	t.Parallel()
	var e *CleanupError
	if e.Error() == "" {
		t.Fatalf("expected non-empty error string from nil receiver")
	}
	if e.Unwrap() != nil {
		t.Fatalf("expected nil from nil receiver Unwrap")
	}
}

func TestCleanupError_WithErr(t *testing.T) {
	t.Parallel()
	inner := fmt.Errorf("permission denied")
	e := &CleanupError{Src: "/a/src.mkv", Dst: "/b/dst.mkv", Err: inner}
	msg := e.Error()
	if !strings.Contains(msg, "src.mkv") || !strings.Contains(msg, "dst.mkv") || !strings.Contains(msg, "permission denied") {
		t.Fatalf("unexpected error string: %q", msg)
	}
	if !errors.Is(e, inner) {
		t.Fatalf("errors.Is: expected inner to be reachable via Unwrap")
	}
}

func TestCleanupError_NilErr(t *testing.T) {
	t.Parallel()
	e := &CleanupError{Src: "/a/src.mkv", Dst: "/b/dst.mkv"}
	msg := e.Error()
	if !strings.Contains(msg, "src.mkv") || !strings.Contains(msg, "dst.mkv") {
		t.Fatalf("unexpected error string: %q", msg)
	}
	if e.Unwrap() != nil {
		t.Fatalf("expected nil Unwrap when Err is nil")
	}
}

// --- Move error paths ---

func TestMove_ContextCanceled(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	src := filepath.Join(root, "src.mkv")
	dst := filepath.Join(root, "dst.mkv")
	writeFile(t, src, "data")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	xfer := NewRenameOrCopy(Options{})
	if err := xfer.Move(ctx, src, dst); err == nil {
		t.Fatalf("expected context error, got nil")
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("expected source to remain: %v", err)
	}
}

func TestMove_SameDeviceError(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	// src does not exist → sameDevice lstat fails
	src := filepath.Join(root, "nonexistent.mkv")
	dst := filepath.Join(root, "dst.mkv")

	xfer := NewRenameOrCopy(Options{})
	if err := xfer.Move(context.Background(), src, dst); err == nil {
		t.Fatalf("expected error from sameDevice, got nil")
	}
}

// --- copyThenReplace error paths ---

func TestCopyThenReplace_DestinationAlreadyExists(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	src := filepath.Join(root, "src.mkv")
	dst := filepath.Join(root, "dst.mkv")
	writeFile(t, src, "data")
	writeFile(t, dst, "existing")

	xfer := NewRenameOrCopy(Options{})
	err := xfer.copyThenReplace(context.Background(), src, dst)
	if err == nil {
		t.Fatalf("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "destination already exists") {
		t.Fatalf("expected destination exists error, got: %v", err)
	}
	if !IsDestinationExists(err) {
		t.Fatalf("expected IsDestinationExists(err) to be true, got: %v", err)
	}
}

func TestCopyThenReplace_SourceOpenFails(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("chmod semantics differ on windows")
	}
	root := t.TempDir()
	src := filepath.Join(root, "src.mkv")
	dst := filepath.Join(root, "dst.mkv")
	writeFile(t, src, "data")
	if err := os.Chmod(src, 0o000); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(src, 0o644) })

	xfer := NewRenameOrCopy(Options{})
	if err := xfer.copyThenReplace(context.Background(), src, dst); err == nil {
		t.Fatalf("expected error for unreadable source, got nil")
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatalf("expected dst to not exist after failure")
	}
}

func TestCopyThenReplace_CopyFails_TempCleaned(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	src := filepath.Join(root, "src.mkv")
	dst := filepath.Join(root, "dst.mkv")
	writeFile(t, src, "data")

	xfer := NewRenameOrCopy(Options{})
	xfer.copyFn = func(io.Writer, io.Reader) (int64, error) {
		return 0, fmt.Errorf("injected copy error")
	}

	if err := xfer.copyThenReplace(context.Background(), src, dst); err == nil {
		t.Fatalf("expected error, got nil")
	}
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		if strings.Contains(e.Name(), ".partial.") {
			t.Fatalf("temp file not cleaned up: %s", e.Name())
		}
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatalf("expected dst to not exist after failed copy")
	}
}

func TestCopyThenReplace_CleanupError(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("chmod semantics differ on windows")
	}
	root := t.TempDir()
	srcDir := filepath.Join(root, "srcdir")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatalf("mkdir srcdir: %v", err)
	}
	src := filepath.Join(srcDir, "src.mkv")
	dst := filepath.Join(root, "dst.mkv")
	writeFile(t, src, strings.Repeat("x", 64))

	xfer := NewRenameOrCopy(Options{})
	xfer.copyFn = func(w io.Writer, r io.Reader) (int64, error) {
		n, err := io.Copy(w, r)
		// Make src's parent read-only so os.Remove(src) fails after dst is finalized.
		_ = os.Chmod(srcDir, 0o555)
		return n, err
	}
	t.Cleanup(func() { _ = os.Chmod(srcDir, 0o755) })

	err := xfer.copyThenReplace(context.Background(), src, dst)
	if err == nil {
		t.Fatalf("expected CleanupError, got nil")
	}
	var ce *CleanupError
	if !errors.As(err, &ce) {
		t.Fatalf("expected *CleanupError, got %T: %v", err, err)
	}
	if ce.Src != src || ce.Dst != dst {
		t.Fatalf("CleanupError paths: src=%q dst=%q", ce.Src, ce.Dst)
	}
	st, err := os.Stat(dst)
	if err != nil {
		t.Fatalf("expected dst to exist (destination was finalized): %v", err)
	}
	if perm := st.Mode().Perm(); perm != LibraryFileMode {
		t.Fatalf("destination mode = %o, want %o -- a CleanupError still finalizes dst, so it must carry the library mode",
			perm, LibraryFileMode)
	}
}

func TestCopyThenReplace_DestinationCreatedDuringCopy(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	src := filepath.Join(root, "src.mkv")
	dst := filepath.Join(root, "dst.mkv")
	writeFile(t, src, "ours")

	xfer := NewRenameOrCopy(Options{})
	xfer.copyFn = func(w io.Writer, r io.Reader) (int64, error) {
		n, err := io.Copy(w, r)
		writeFile(t, dst, "theirs")
		return n, err
	}

	err := xfer.copyThenReplace(context.Background(), src, dst)
	if !IsDestinationExists(err) {
		t.Fatalf("copyThenReplace error = %v, want ErrDestinationExists", err)
	}
	for path, want := range map[string]string{dst: "theirs", src: "ours"} {
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		if string(got) != want {
			t.Fatalf("%s holds %q, want %q", filepath.Base(path), got, want)
		}
	}
	if leftovers, _ := filepath.Glob(dst + ".partial.*"); len(leftovers) != 0 {
		t.Fatalf("temp files left behind: %v", leftovers)
	}
}

func TestRenameNoReplace_RefusesExistingDestination(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	src := filepath.Join(root, "src.mkv")
	dst := filepath.Join(root, "dst.mkv")
	writeFile(t, src, "ours")
	writeFile(t, dst, "theirs")

	// The native call itself, past the early existence checks.
	if err := renameNoReplace(src, dst); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("renameNoReplace error = %v, want fs.ErrExist", err)
	}
	if got, err := os.ReadFile(dst); err != nil || string(got) != "theirs" {
		t.Fatalf("dst = %q, %v, want it untouched", got, err)
	}
}

func TestPublishNoReplace_Fallback(t *testing.T) {
	t.Parallel()

	for _, unsupported := range []error{syscall.ENOTSUP, syscall.ENOSYS, syscall.EINVAL} {
		t.Run(unsupported.Error(), func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			src := filepath.Join(root, "src.mkv")
			dst := filepath.Join(root, "dst.mkv")
			writeFile(t, src, "ours")
			native := func(string, string) error { return unsupported }

			if err := publishNoReplace(src, dst, native); err != nil {
				t.Fatalf("publishNoReplace error: %v", err)
			}
			if got, err := os.ReadFile(dst); err != nil || string(got) != "ours" {
				t.Fatalf("dst = %q, %v, want the moved file", got, err)
			}

			writeFile(t, src, "second")
			if err := publishNoReplace(src, dst, native); !IsDestinationExists(err) {
				t.Fatalf("publishNoReplace error = %v, want ErrDestinationExists", err)
			}
			if got, err := os.ReadFile(dst); err != nil || string(got) != "ours" {
				t.Fatalf("dst = %q, %v, want it untouched", got, err)
			}
		})
	}
}

func TestPublishNoReplace_OtherErrorsKeepErrno(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	src := filepath.Join(root, "src.mkv")
	writeFile(t, src, "ours")

	err := publishNoReplace(src, filepath.Join(root, "dst.mkv"), func(string, string) error { return syscall.EACCES })
	if !IsDestinationUnavailable(err) {
		t.Fatalf("publishNoReplace error = %v, want a destination-unavailable error", err)
	}
	if _, statErr := os.Stat(src); statErr != nil {
		t.Fatalf("source missing after a failed publish: %v", statErr)
	}
}

func TestCopyThenReplace_SourceChangedDuringCopy(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	src := filepath.Join(root, "src.mkv")
	dst := filepath.Join(root, "dst.mkv")
	writeFile(t, src, "first half")

	xfer := NewRenameOrCopy(Options{})
	xfer.copyFn = func(w io.Writer, r io.Reader) (int64, error) {
		n, err := io.Copy(w, r)
		writeFile(t, src, "first half, second half")
		return n, err
	}

	err := xfer.copyThenReplace(context.Background(), src, dst)
	if !errors.Is(err, ErrSourceChanged) {
		t.Fatalf("copyThenReplace error = %v, want ErrSourceChanged", err)
	}
	if got, err := os.ReadFile(src); err != nil || string(got) != "first half, second half" {
		t.Fatalf("src = %q, %v, want it intact", got, err)
	}
	if left, _ := filepath.Glob(dst + "*"); len(left) != 0 {
		t.Fatalf("destination files left behind: %v", left)
	}
}

func TestCopyThenReplace_UnreadableSourceIsNotDestinationUnavailable(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root can read any file")
	}
	root := t.TempDir()
	src := filepath.Join(root, "src.mkv")
	writeFile(t, src, "x")
	if err := os.Chmod(src, 0); err != nil {
		t.Fatalf("chmod src: %v", err)
	}

	err := NewRenameOrCopy(Options{}).copyThenReplace(context.Background(), src, filepath.Join(root, "dst.mkv"))
	if !errors.Is(err, os.ErrPermission) {
		t.Fatalf("copyThenReplace error = %v, want a permission error", err)
	}
	if IsDestinationUnavailable(err) {
		t.Fatalf("IsDestinationUnavailable(%v) = true for a source error", err)
	}
}

type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

func TestCountReader_MarksSourceErrors(t *testing.T) {
	t.Parallel()

	var copied int64
	read := func(ctx context.Context, err error) error {
		_, got := (&countReader{r: failingReader{err}, ctx: ctx, copied: &copied}).Read(make([]byte, 1))
		return got
	}

	err := read(context.Background(), syscall.EIO)
	if !errors.Is(err, syscall.EIO) || IsDestinationUnavailable(err) {
		t.Fatalf("read error = %v, want EIO not blamed on the destination", err)
	}
	// io.Copy compares against io.EOF directly, so it must stay unwrapped.
	if err := read(context.Background(), io.EOF); err != io.EOF { //nolint:errorlint // identity is the point
		t.Fatalf("read error = %v, want bare io.EOF", err)
	}
}

func TestCopyThenReplace_WriteErrorIsDestinationUnavailable(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	src := filepath.Join(root, "src.mkv")
	writeFile(t, src, "x")

	xfer := NewRenameOrCopy(Options{})
	xfer.copyFn = func(io.Writer, io.Reader) (int64, error) {
		return 0, &os.PathError{Op: "write", Path: "dst", Err: syscall.EIO}
	}
	err := xfer.copyThenReplace(context.Background(), src, filepath.Join(root, "dst.mkv"))
	if !IsDestinationUnavailable(err) {
		t.Fatalf("IsDestinationUnavailable(%v) = false for a write error", err)
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("source missing after a failed copy: %v", err)
	}
}

func TestIsDestinationUnavailable(t *testing.T) {
	t.Parallel()

	for errno, want := range map[syscall.Errno]bool{
		syscall.ENOSPC:       true,
		syscall.EDQUOT:       true,
		syscall.EACCES:       true,
		syscall.EPERM:        true,
		syscall.EROFS:        true,
		syscall.ESTALE:       true,
		syscall.ENOTCONN:     true,
		syscall.ENODEV:       true,
		syscall.ENXIO:        true,
		syscall.ETIMEDOUT:    true,
		syscall.EHOSTDOWN:    true,
		syscall.EHOSTUNREACH: true,
		syscall.ENETDOWN:     true,
		syscall.ENETUNREACH:  true,
		syscall.EIO:          true,
		syscall.ENOENT:       false,
		syscall.EEXIST:       false,
	} {
		err := fmt.Errorf("move: %w", &os.PathError{Op: "open", Path: "dst", Err: errno})
		if got := IsDestinationUnavailable(err); got != want {
			t.Errorf("IsDestinationUnavailable(%v) = %v, want %v", errno, got, want)
		}
	}
}

func TestMove_ChmodFailure(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name     string
		mode     os.FileMode
		wantWarn bool
	}{
		{name: "left unreadable to others", mode: 0o600, wantWarn: true},
		{name: "left unreadable outside the group", mode: 0o640, wantWarn: true},
		{name: "already readable", mode: 0o664, wantWarn: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			src := filepath.Join(root, "src.mkv")
			dst := filepath.Join(root, "dst.mkv")
			writeFile(t, src, "x")
			if err := os.Chmod(src, tc.mode); err != nil {
				t.Fatalf("chmod src: %v", err)
			}
			xfer := NewRenameOrCopy(Options{})
			xfer.chmodFn = func(string, os.FileMode) error { return syscall.EPERM }

			err := xfer.Move(context.Background(), src, dst)

			var me *ModeError
			if got := errors.As(err, &me); got != tc.wantWarn {
				t.Fatalf("Move error = %v, want ModeError = %v", err, tc.wantWarn)
			}
			if tc.wantWarn && (me.Mode != tc.mode || me.Dst != dst) {
				t.Fatalf("ModeError = %+v", me)
			}
			if !tc.wantWarn && err != nil {
				t.Fatalf("Move error = %v, want nil", err)
			}
			if _, err := os.Stat(dst); err != nil {
				t.Fatalf("destination missing: %v", err)
			}
		})
	}
}

// --- humanBytes ---

func TestHumanBytes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		n    int64
		want string
	}{
		{500, "500 B"},
		{1024, "1.00 KB"},
		{1024 * 1024, "1.00 MB"},
		{1024 * 1024 * 1024, "1.00 GB"},
		{1024 * 1024 * 1024 * 1024, "1.00 TB"},
	}
	for _, tc := range tests {
		got := humanBytes(tc.n)
		if got != tc.want {
			t.Errorf("humanBytes(%d) = %q, want %q", tc.n, got, tc.want)
		}
	}
}

type stubReporter struct {
	mu              sync.Mutex
	doneCount       int
	updateCount     int
	lateUpdateCount int
	updateNotify    chan struct{}
}

func (s *stubReporter) Update(Snapshot) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.doneCount > 0 {
		s.lateUpdateCount++
	}
	s.updateCount++
	if s.updateNotify != nil {
		select {
		case s.updateNotify <- struct{}{}:
		default:
		}
	}
}

func (s *stubReporter) Done() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.doneCount++
}

func (s *stubReporter) DoneCalled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.doneCount > 0
}

func (s *stubReporter) DoneCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.doneCount
}

func (s *stubReporter) UpdateCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.updateCount
}

func (s *stubReporter) LateUpdateCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lateUpdateCount
}

func writeFile(t *testing.T, path string, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
}

type fakeTicker struct {
	ch chan time.Time
}

func newFakeTicker() *fakeTicker {
	return &fakeTicker{ch: make(chan time.Time, 16)}
}

func (ft *fakeTicker) C() <-chan time.Time {
	return ft.ch
}

func (ft *fakeTicker) Stop() {}

func (ft *fakeTicker) tick(now time.Time) {
	ft.ch <- now
}

func waitForSignal(t *testing.T, ch <-chan struct{}, reason string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for %s", reason)
	}
}

// TestMove_NormalizesFileModeOnRenamePath guards the regression that made a
// library file's permissions depend on filesystem topology: os.Rename preserves
// the source's mode, so a drop file written 0600 (a torrent client running under
// a strict umask, as another user, or in a container with its own umask) used to
// land in the library still 0600 -- unreadable by the media server -- while the
// cross-device copy path produced 0644 from its fresh temp.
func TestMove_NormalizesFileModeOnRenamePath(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.mkv")
	dst := filepath.Join(dir, "lib", "Get Smart (2008).mkv")

	if err := os.WriteFile(src, []byte("payload"), 0o600); err != nil {
		t.Fatalf("seed source: %v", err)
	}
	// Confirm the fixture really is restrictive, so a passing assertion below
	// can't be an artifact of a permissive umask.
	if st, err := os.Stat(src); err != nil {
		t.Fatalf("stat source: %v", err)
	} else if perm := st.Mode().Perm(); perm != 0o600 {
		t.Fatalf("source fixture mode = %o, want 0600", perm)
	}

	// Same directory tree, so Move takes the same-device rename path.
	if err := (&RenameOrCopy{}).Move(context.Background(), src, dst); err != nil {
		t.Fatalf("Move: %v", err)
	}

	st, err := os.Stat(dst)
	if err != nil {
		t.Fatalf("stat destination: %v", err)
	}
	if perm := st.Mode().Perm(); perm != LibraryFileMode {
		t.Fatalf("destination mode = %o, want %o -- a renamed file must not keep the source's restrictive mode",
			perm, LibraryFileMode)
	}
}
