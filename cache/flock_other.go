//go:build !unix

package cache

import "os"

func lockFileShared(_ *os.File) error    { return nil }
func lockFileExclusive(_ *os.File) error { return nil }
func unlockFile(_ *os.File) error        { return nil }
