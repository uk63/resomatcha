package main

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/uk63/resomatcha/internal/library"
)

// Manual and systemd launches share the profile directory even when their
// recovery files differ. Avoid creating a predictable file in a public temp dir.
func studioLock(libraryDir string) (*os.File, error) {
	if path := os.Getenv("RESOMATCHA_STUDIO_LOCK_FILE"); path != "" {
		return instanceLock(path)
	}
	if libraryDir == "" {
		return nil, fmt.Errorf("empty Studio library directory")
	}
	if err := library.EnsureDirectory(libraryDir); err != nil {
		return nil, err
	}
	return instanceLock(filepath.Join(libraryDir, ".resomatcha-studio.lock"))
}

// Keep a stable inode across restarts. Closing the last descriptor releases flock.
func instanceLock(path string) (*os.File, error) {
	flags := os.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_NONBLOCK
	f, err := os.OpenFile(path, flags|os.O_CREATE|os.O_EXCL, 0640)
	if os.IsExist(err) {
		f, err = os.OpenFile(path, flags, 0)
	} else if err == nil {
		if err = f.Chmod(0640); err != nil {
			f.Close()
		}
	}
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = fmt.Errorf("invalid lock file")
	}
	if err == nil {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
