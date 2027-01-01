//go:build unix

package dsp

import (
	"os"
	"syscall"
)

// Exec replaces the current process with resomatcha-dsp so exit codes, stdio,
// and POSIX signals are inherited directly without keeping an extra process alive.
func Exec(bin string, args []string) error {
	argv := make([]string, 0, len(args)+1)
	argv = append(argv, bin)
	argv = append(argv, args...)
	return syscall.Exec(bin, argv, os.Environ())
}

// CanExecute reports whether the current process has execute permission on path.
func CanExecute(path string) bool {
	return syscall.Access(path, 0x1) == nil
}
