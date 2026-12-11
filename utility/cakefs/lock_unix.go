//go:build unix

package cakefs

import (
	"os"
	"syscall"
)

// lockFile takes an exclusive flock(2) on file, released when it is
// closed: PHP's LOCK_EX.
func lockFile(file *os.File) error {
	for {
		err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX)
		if err != syscall.EINTR {
			return err
		}
	}
}
