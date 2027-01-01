package library

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
)

const PiPedalLibrary = "/var/pipedal/audio_uploads/ResoMatcha"

// CLI output is private by default. Resolve the closest existing directory,
// including symlinks, before deciding whether new descendants are shared.
// An unrelated setgid directory alone never opts a user into sharing.
func sharedDestination(dir string) (bool, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return false, err
	}
	for {
		actual, e := filepath.EvalSymlinks(dir)
		if e == nil {
			for _, root := range []string{PiPedalLibrary, os.Getenv("RESOMATCHA_SHARED_LIBRARY_DIR")} {
				if !filepath.IsAbs(root) || filepath.Clean(root) == "/" {
					continue
				}
				real, e := filepath.EvalSymlinks(root)
				if e != nil || real == "/" {
					continue
				}
				rel, e := filepath.Rel(real, actual)
				if e != nil || !filepath.IsLocal(rel) {
					continue
				}
				top, e := os.Stat(real)
				if e != nil {
					return false, e
				}
				for d := actual; ; d = filepath.Dir(d) {
					st, e := os.Stat(d)
					if e != nil {
						return false, e
					}
					if !st.IsDir() || (runtime.GOOS == "linux" && st.Mode()&os.ModeSetgid == 0) || st.Mode().Perm()&0070 != 0070 || group(st) != group(top) {
						return false, errors.New("shared directory requires inherited group, setgid and group rwx: " + d)
					}
					if d == real {
						break
					}
				}
				return true, nil
			}
			return false, nil
		}
		if !errors.Is(e, os.ErrNotExist) || dir == filepath.Dir(dir) {
			return false, e
		}
		dir = filepath.Dir(dir)
	}
}

func group(info os.FileInfo) uint32 { return info.Sys().(*syscall.Stat_t).Gid }

// EnsureDirectory verifies dir is not a symlink or non-directory, creating it
// with private (0700) or shared (2775/setgid) permissions only when missing.
// Existing directories are never chmodded or modified.
func EnsureDirectory(dir string) error {
	if linfo, err := os.Lstat(dir); err == nil {
		if linfo.Mode()&os.ModeSymlink != 0 {
			return errors.New("directory path must not be a symlink")
		}
		if !linfo.IsDir() {
			return errors.New("path is not a directory")
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	shared, err := sharedDestination(dir)
	if err != nil {
		return err
	}
	return makeDirs(dir, shared)
}

// Only adjust directories we just created. Never walk or chmod existing trees.
func makeDirs(dir string, shared bool) error {
	if !shared {
		return os.MkdirAll(dir, 0700)
	}
	dir = filepath.Clean(dir)
	if st, err := os.Stat(dir); err == nil {
		if !st.IsDir() {
			return syscall.ENOTDIR
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := makeDirs(filepath.Dir(dir), true); err != nil {
		return err
	}
	if err := makeSharedDir(dir); err != nil {
		if st, e := os.Lstat(dir); errors.Is(err, os.ErrExist) && e == nil && st.IsDir() {
			return nil
		}
		return err
	}
	return nil
}

func makeSharedDir(dir string) error {
	parent, err := os.OpenRoot(filepath.Dir(dir))
	if err != nil {
		return err
	}
	defer parent.Close()
	name := filepath.Base(dir)
	if err := parent.Mkdir(name, 0775); err != nil {
		return err
	}
	st, err := parent.Lstat(name)
	if err != nil {
		return err
	}
	if err := shareNewDir(parent, name, st, (*os.File).Chmod); err != nil {
		if now, e := parent.Lstat(name); e == nil && os.SameFile(now, st) {
			_ = parent.Remove(name)
		}
		return err
	}
	return nil
}

// The native capture tool writes to a private work directory. Publish only
// after a successful capture, using the same exclusive link as imports.
func PublishCapture(source, dest string) error {
	data, err := ReadLocalFile(source, MaxProfileBytes)
	if err == nil {
		_, err = publish(dest, data, false, true)
	}
	if errors.Is(err, os.ErrExist) {
		return NewError(409, "Profile already exists")
	}
	if errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EROFS) {
		return NewError(403, err.Error())
	}
	if errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) {
		return NewError(507, err.Error())
	}
	if err != nil {
		return NewError(500, err.Error())
	}
	return nil
}

// A hard link retains the old inode's mode and group. For files supplied by
// another writer with different permissions, publish a new inode instead of
// changing the source (which might also be linked outside this library).
func linkProfile(src, dest string) error {
	dir := filepath.Dir(dest)
	shared, err := sharedDestination(dir)
	if err != nil {
		return err
	}
	st, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if shared {
		parent, err := os.Stat(dir)
		if err != nil {
			return err
		}
		if st.Mode().Perm() != 0660 || group(st) != group(parent) {
			data, err := ReadLocalFile(src, MaxProfileBytes)
			if err != nil {
				return err
			}
			_, err = linkNew(dest, data, true)
			return err
		}
	} else if st.Mode().Perm() != 0600 {
		data, err := ReadLocalFile(src, MaxProfileBytes)
		if err != nil {
			return err
		}
		_, err = linkNew(dest, data, false)
		return err
	}
	return os.Link(src, dest)
}
