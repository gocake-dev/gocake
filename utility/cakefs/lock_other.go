//go:build !unix

package cakefs

import "os"

// lockFile does nothing where flock(2) does not exist; DumpFile then
// writes without a lock.
func lockFile(*os.File) error { return nil }
