//go:build !windows && (!unix || solaris || illumos || aix)

package drafts

import (
	"errors"
	"os"
)

func take(string) (*os.File, error) { return nil, errors.ErrUnsupported }
