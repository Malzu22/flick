//go:build android || ios || (!windows && !darwin && !linux)

package engine

import "errors"

func pickNative(mode string) ([]string, error) { return nil, errors.New("not available") }
func openPath(p string) error                  { return errors.New("not available") }
func revealPath(p string) error                { return errors.New("not available") }
