//go:build darwin || linux || freebsd || netbsd || openbsd

package plugincache

import (
	"errors"
	"os"
	"syscall"
)

// tryLock takes the lock between processes, and reports false when another one has it. The system gives
// it back when the file is closed or the process ends, so a crash leaves nothing locked. A file system
// without such locks counts as taken by us: the lock inside this process still holds.
func tryLock(f *os.File) bool {
	return !errors.Is(syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB), syscall.EWOULDBLOCK)
}
