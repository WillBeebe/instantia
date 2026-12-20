//go:build !unix

package research

import "os"

func lockExclusive(f *os.File) error { return nil }
func unlockFile(f *os.File) error    { return nil }
