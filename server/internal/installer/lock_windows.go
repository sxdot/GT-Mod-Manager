package installer

import (
	"os"

	"golang.org/x/sys/windows"
)

func acquireLock(file *os.File) error {
	return windows.LockFileEx(windows.Handle(file.Fd()),
		windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, new(windows.Overlapped))
}

func syncDirectory(string) error { return nil }
