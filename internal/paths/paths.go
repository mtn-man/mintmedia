package paths

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// MaxDepth is the maximum directory depth relative to a scan root.
// Depth 0 is the root directory itself; depth 1 is a direct child.
const MaxDepth = 6

// RelComponents splits path into its path components relative to root.
// ok is false if path is outside root or inputs are invalid. A path equal
// to root itself yields a nil, zero-length parts slice.
func RelComponents(root, path string) (parts []string, ok bool) {
	root = filepath.Clean(root)
	path = filepath.Clean(path)
	if root == "" || path == "" {
		return nil, false
	}

	rel, err := filepath.Rel(root, path)
	if err != nil {
		return nil, false
	}
	rel = filepath.Clean(rel)
	if rel == "." {
		return nil, true
	}

	sep := string(filepath.Separator)
	if rel == ".." || strings.HasPrefix(rel, ".."+sep) {
		return nil, false
	}

	return strings.Split(rel, sep), true
}

// DirDepthFromRoot returns the directory depth for dir relative to root.
// ok is false if dir is outside root or inputs are invalid.
func DirDepthFromRoot(root, dir string) (depth int, ok bool) {
	parts, ok := RelComponents(root, dir)
	if !ok {
		return 0, false
	}
	return len(parts), true
}

// WithinMaxDepth reports whether dir is within maxDepth of root.
func WithinMaxDepth(root, dir string, maxDepth int) bool {
	depth, ok := DirDepthFromRoot(root, dir)
	return ok && depth <= maxDepth
}

// SameDevice reports whether src and dst reside on the same filesystem
// device, so callers can decide whether os.Rename can succeed in place or a
// cross-device copy is required. src is Lstat'd rather than Stat'd because
// os.Rename itself never follows a symlink at the source -- it moves the
// directory entry, wherever that entry's own inode lives, not whatever it
// points to. dst is Stat'd since callers care about the real device
// underlying the destination directory, symlinks and all.
func SameDevice(src, dst string) (bool, error) {
	srcInfo, err := os.Lstat(src)
	if err != nil {
		return false, fmt.Errorf("lstat %q: %w", src, err)
	}
	dstInfo, err := os.Stat(dst)
	if err != nil {
		return false, fmt.Errorf("stat %q: %w", dst, err)
	}

	srcStat, ok := srcInfo.Sys().(*syscall.Stat_t)
	if !ok || srcStat == nil {
		return false, fmt.Errorf("stat %q: missing syscall.Stat_t", src)
	}
	dstStat, ok := dstInfo.Sys().(*syscall.Stat_t)
	if !ok || dstStat == nil {
		return false, fmt.Errorf("stat %q: missing syscall.Stat_t", dst)
	}

	return srcStat.Dev == dstStat.Dev, nil
}

// DirWritable reports whether dir exists, is a directory, and currently
// accepts writes. It performs a real create-then-remove probe rather than
// just checking permission bits, since permission bits alone don't catch
// every real operational failure (a full disk, a read-only network mount, a
// quota limit) -- this makes DirWritable more expensive than os.Stat, so
// callers should only invoke it where that cost is warranted (upfront
// per-run checks, periodic recovery polling), not per-candidate.
func DirWritable(dir string) bool {
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return false
	}
	f, err := os.CreateTemp(dir, ".mintmedia-writetest-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

// SharedDirMode is the permission mode for every directory mintmedia creates
// for its own operation: group and other need read+execute so a media server
// running as a different user can traverse the library, and the state and
// history directories stay consistent with it.
//
// Directories holding user configuration or trashed files are deliberately
// private at 0o700 and must not use this.
const SharedDirMode = 0o755

// MkdirShared creates dir and any missing parents at SharedDirMode. It is the
// single place that permission decision is made, so the reasoning lives with
// the constant above rather than being restated at each call site.
func MkdirShared(dir string) error {
	return os.MkdirAll(dir, SharedDirMode) //nolint:gosec // deliberate: see SharedDirMode
}

// FileStamp is a file's size and modification time, used to tell whether
// something is still writing it.
type FileStamp struct {
	Size    int64
	ModTime time.Time
}

// StampFile returns the current stamp of the file at path.
func StampFile(path string) (FileStamp, error) {
	st, err := os.Stat(path)
	if err != nil {
		return FileStamp{}, fmt.Errorf("stat %q: %w", path, err)
	}
	return FileStamp{Size: st.Size(), ModTime: st.ModTime()}, nil
}

// Unchanged reports whether the file at path still matches s. A file that can
// no longer be read counts as changed.
func (s FileStamp) Unchanged(path string) bool {
	now, err := StampFile(path)
	return err == nil && now.Size == s.Size && now.ModTime.Equal(s.ModTime)
}

// ModifiedWithin reports whether the file was modified less than window ago. A
// timestamp more than window in the future is taken to be clock skew rather
// than a recent write. A window of zero or less matches nothing.
func (s FileStamp) ModifiedWithin(window time.Duration) bool {
	age := time.Since(s.ModTime)
	return window > 0 && age < window && age > -window
}
