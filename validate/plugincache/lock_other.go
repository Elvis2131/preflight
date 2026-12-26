//go:build !(darwin || linux || freebsd || netbsd || openbsd)

package plugincache

import "os"

// tryLock has no lock between processes here; the one inside this process still holds.
func tryLock(*os.File) bool { return true }
