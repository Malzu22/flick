//go:build !windows

package wormhole

import "os"

// createTmpFile makes a temporary file that is already unlinked, so it
// disappears when it is closed or the program ends.
func createTmpFile() (*os.File, error) {
	f, err := os.CreateTemp("", "flick-send-")
	if err != nil {
		return nil, err
	}
	_ = os.Remove(f.Name())
	return f, nil
}
