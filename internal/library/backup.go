package library

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// PackLibrary validates every profile but preserves its original bytes.
func PackLibrary(root string) ([]byte, int, error) {
	return packLibrary(filepath.Clean(root))
}

func packLibrary(root string) ([]byte, int, error) {
	linfo, err := os.Lstat(root)
	if err != nil || !linfo.IsDir() || linfo.Mode()&os.ModeSymlink != 0 {
		return nil, 0, errors.New("invalid library directory")
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	// Keep highly repetitive positional data within the restore ratio limit.
	var compressor *flate.Writer
	zw.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) {
		if compressor == nil {
			var err error
			compressor, err = flate.NewWriter(w, flate.BestSpeed)
			return compressor, err
		}
		compressor.Reset(w)
		return compressor, nil
	})
	count := 0
	var total int64

	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.Type()&os.ModeSymlink != 0 {
			// A partial backup must not look like a successful export.
			return errors.New("cannot back up a library containing symbolic links")
		}
		if d.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		if ext != ".gtprofile" && ext != ".txt" {
			return nil
		}
		b, rerr := ReadLocalFile(p, MaxProfileBytes)
		if rerr != nil {
			return rerr
		}
		if _, _, perr := Parse(b); perr != nil {
			return perr
		}
		count++
		total += int64(len(b))
		if count > MaxMembers || total > MaxLibraryBytes {
			return errors.New("library too large")
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return rerr
		}
		relPosix := filepath.ToSlash(rel)
		if _, merr := checkMemberPath(relPosix); merr != nil {
			return merr
		}
		hdr := &zip.FileHeader{
			Name:   "ResoMatcha Library/" + relPosix,
			Method: zip.Deflate,
		}
		w, werr := zw.CreateHeader(hdr)
		if werr != nil {
			return werr
		}
		_, werr = w.Write(b)
		return werr
	})
	if err != nil {
		_ = zw.Close()
		return nil, 0, err
	}
	if err := zw.Close(); err != nil {
		return nil, 0, err
	}
	if count == 0 {
		return nil, 0, errors.New("empty library")
	}
	if _, err := checkedZIP(bytes.NewReader(buf.Bytes()), int64(buf.Len())); err != nil {
		return nil, 0, errors.New("The backup exceeds the archive limits.")
	}
	return buf.Bytes(), count, nil
}

// UnpackLibrary restores an explicit CLI backup into a new directory.
func UnpackLibrary(archive, dest string) (int, error) {
	if _, err := os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
		return 0, errors.New("restore requires a new directory")
	}
	if !strings.EqualFold(filepath.Ext(archive), ".zip") {
		return 0, errors.New("invalid backup archive")
	}
	f, size, err := openLocalFile(archive, MaxLibraryBytes)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	entries, err := readBackup(f, size)
	if err != nil {
		return 0, err
	}
	if err := restoreBackup(entries, dest, ""); err != nil {
		return 0, err
	}
	return len(entries), nil
}

func readBackup(archive io.ReaderAt, size int64) (map[string][]byte, error) {
	zr, err := checkedZIP(archive, size)
	if err != nil {
		return nil, fmt.Errorf("invalid backup archive: %w", err)
	}
	entries := map[string][]byte{}
	for _, f := range zr.File {
		// checkedZIP already verified names, uniqueness, flags, modes and size limits.
		rel, ok := strings.CutPrefix(f.Name, "ResoMatcha Library/")
		ext := strings.ToLower(path.Ext(rel))
		kind := (f.ExternalAttrs >> 16) & 0o170000
		if !ok || !f.Mode().IsRegular() || (kind != 0 && kind != 0o100000) ||
			(ext != ".gtprofile" && ext != ".txt") {
			return nil, errors.New("invalid backup member")
		}
		data, err := readZIPEntry(f, true)
		if err != nil {
			return nil, err
		}
		if _, _, perr := Parse(data); perr != nil {
			return nil, perr
		}
		entries[rel] = data
	}
	if len(entries) == 0 {
		return nil, errors.New("empty backup")
	}
	for rel := range entries {
		for dir := path.Dir(rel); dir != "."; dir = path.Dir(dir) {
			if _, hit := entries[dir]; hit {
				return nil, errors.New("backup file/directory collision")
			}
		}
	}

	return entries, nil
}

// Both callers require exclusive creation.
func restoreBackup(entries map[string][]byte, destDir, _ string) error {
	shared, err := sharedDestination(filepath.Dir(destDir))
	if err != nil {
		return err
	}
	if shared {
		err = makeSharedDir(destDir)
	} else {
		err = os.Mkdir(destDir, 0700)
	}
	if err != nil {
		return fmt.Errorf("restore requires a new directory: %w", err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(destDir)
		}
	}()
	for rel, data := range entries {
		target := filepath.Join(destDir, filepath.FromSlash(rel))
		if err := Publish(target, data, false); err != nil {
			return err
		}
	}
	cleanup = false

	return nil
}
