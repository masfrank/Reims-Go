package config

import (
	"errors"
	"time"

	"golang.org/x/sys/windows"
)

// A reader can briefly deny replacement, and an overlapping replacement
// can briefly deny a new read. A persistent permission error must surface.
func retryFileConflict(op func() error) error {
	err := op()
	for delay := 5 * time.Millisecond; delay <= 320*time.Millisecond; delay *= 2 {
		if !errors.Is(err, windows.ERROR_ACCESS_DENIED) && !errors.Is(err, windows.ERROR_SHARING_VIOLATION) &&
			!errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			break
		}
		time.Sleep(delay)
		err = op()
	}
	return err
}
