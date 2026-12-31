//go:build !linux && !darwin

package transfer

import "errors"

func renameNoReplace(_, _ string) error {
	return errors.ErrUnsupported
}
