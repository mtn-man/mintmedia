package transfer

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"
)

// publishNoReplace gives from the name to without replacing anything already
// there, returning an error that wraps ErrDestinationExists if to is taken.
//
// native is the platform's atomic no-replace rename. Where the platform or the
// filesystem does not support it, the fallback checks and then renames: another
// writer can still claim to between those two calls, but only in that instant.
func publishNoReplace(from, to string, native func(from, to string) error) error {
	err := native(from, to)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, fs.ErrExist):
		return fmt.Errorf("%w: %s", ErrDestinationExists, to)
	// EINVAL is how Linux filesystems reject a rename flag they do not implement.
	case !errors.Is(err, errors.ErrUnsupported) && !errors.Is(err, syscall.EINVAL):
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}

	if _, err := os.Lstat(to); err == nil {
		return fmt.Errorf("%w: %s", ErrDestinationExists, to)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("stat destination: %w", err)
	}
	return os.Rename(from, to)
}
