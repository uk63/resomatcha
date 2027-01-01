package library

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"io/fs"
	"mime/multipart"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
)

func checkMemberPath(name string) (string, error) {
	if name == "." || !fs.ValidPath(name) || len(name) > 1024 || strings.ContainsAny(name, "\\:") || controlRe.MatchString(name) || strings.HasPrefix(name, "~") {
		return "", errors.New("unsafe archive path")
	}
	return name, nil
}

// archive/zip ignores local filenames and flags. Require them to match
// the central directory before opening any member.
func consistentHeaders(src io.ReaderAt, start, length int64, count int) bool {
	le := binary.LittleEndian
	pos := start
	type span struct{ first, last int64 }
	spans := make([]span, 0, count)
	validExtra := func(offset, size int64) bool {
		extra := make([]byte, size)
		if _, err := src.ReadAt(extra, offset); err != nil && size != 0 {
			return false
		}
		for len(extra) > 0 {
			if len(extra) < 4 || le.Uint16(extra) == 1 {
				return false
			}
			n := 4 + int(le.Uint16(extra[2:]))
			if n > len(extra) {
				return false
			}
			extra = extra[n:]
		}
		return true
	}
	for range count {
		if pos+46 > start+length {
			return false
		}
		var central [46]byte
		if _, err := src.ReadAt(central[:], pos); err != nil || string(central[:4]) != "PK\x01\x02" {
			return false
		}
		n := int(le.Uint16(central[28:]))
		localOffset := int64(le.Uint32(central[42:]))
		if n == 0 || n > 1024 || localOffset+30+int64(n) > start || le.Uint16(central[34:]) != 0 {
			return false
		}
		local := make([]byte, 30+n)
		if _, err := src.ReadAt(local, localOffset); err != nil || string(local[:4]) != "PK\x03\x04" ||
			!bytes.Equal(local[6:10], central[8:12]) || int(le.Uint16(local[26:])) != n {
			return false
		}
		base := localOffset + 30 + int64(n)
		extra := int64(le.Uint16(local[28:]))
		end := base + extra + int64(le.Uint32(central[20:]))
		if le.Uint16(local[6:])&8 == 0 {
			if !bytes.Equal(local[14:26], central[16:28]) {
				return false
			}
		} else {
			for _, i := range []int{14, 18, 22} {
				if v := le.Uint32(local[i:]); v != 0 && v != le.Uint32(central[i+2:]) {
					return false
				}
			}
			// A 32-bit descriptor is 12 bytes plus an optional signature.
			var desc [16]byte
			if end+12 > start {
				return false
			}
			if _, err := src.ReadAt(desc[:], end); err != nil {
				return false
			}
			if bytes.Equal(desc[:12], central[16:28]) {
				end += 12
			} else if string(desc[:4]) == "PK\x07\x08" && bytes.Equal(desc[4:], central[16:28]) {
				end += 16
			} else {
				return false
			}
		}
		ce := pos + 46 + int64(n)
		clen := int64(le.Uint16(central[30:]))
		if end > start || ce+clen > start+length || le.Uint32(local[18:]) == 0xffffffff || le.Uint32(local[22:]) == 0xffffffff ||
			!validExtra(base, extra) || !validExtra(ce, clen) {
			return false
		}
		spans = append(spans, span{localOffset, end})
		name := make([]byte, n)
		if _, err := src.ReadAt(name, pos+46); err != nil || !bytes.Equal(name, local[30:]) {
			return false
		}
		pos += int64(46 + n + int(le.Uint16(central[30:])) + int(le.Uint16(central[32:])))
		if pos > start+length {
			return false
		}
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].first < spans[j].first })
	var last int64
	for _, s := range spans {
		if s.first < last {
			return false
		}
		last = s.last
	}
	return pos == start+length
}

// Bound the directory itself before archive/zip allocates per-entry metadata.
// These small, single-volume backups do not need ZIP64 directory records.
func checkedZIP(src io.ReaderAt, size int64) (*zip.Reader, error) {
	invalid := errors.New("Invalid ZIP archive.")
	if size < 22 || size > MaxLibraryBytes {
		return nil, invalid
	}
	tail := make([]byte, min(size, 65535+22))
	if _, err := src.ReadAt(tail, size-int64(len(tail))); err != nil {
		return nil, invalid
	}
	i := bytes.LastIndex(tail, []byte("PK\x05\x06"))
	if i < 0 || i+22 > len(tail) {
		return nil, invalid
	}
	end := tail[i:]
	le := binary.LittleEndian
	count := int(le.Uint16(end[10:]))
	start, length := int64(le.Uint32(end[16:])), int64(le.Uint32(end[12:]))
	if count > MaxMembers {
		return nil, errors.New("ZIP archives may contain up to 4,096 entries.")
	}
	if count != int(le.Uint16(end[8:])) || le.Uint32(end[4:]) != 0 || length > 4<<20 ||
		start+length != size-int64(len(end)) || int(le.Uint16(end[20:])) != len(end)-22 ||
		!consistentHeaders(src, start, length, count) {
		return nil, invalid
	}
	zr, err := zip.NewReader(src, size)
	if err != nil || len(zr.File) != count {
		return nil, invalid
	}
	seen := map[string]bool{}
	var total, compressed uint64

	for _, f := range zr.File {
		name, err := checkMemberPath(strings.TrimSuffix(f.Name, "/"))
		if err != nil || seen[name] {
			return nil, errors.New("unsafe or duplicate ZIP path")
		}
		seen[name] = true
		mode := f.Mode()
		if (!mode.IsRegular() && mode.Type() != os.ModeDir) || mode.IsDir() != strings.HasSuffix(f.Name, "/") || (mode.IsDir() && f.UncompressedSize64 != 0) {
			return nil, errors.New("links and special ZIP entries are not allowed")
		}
		if f.Flags&0x2041 != 0 || f.Method == 99 {
			return nil, errors.New("Encrypted ZIP archives are not supported.")
		}
		if f.Method != zip.Store && f.Method != zip.Deflate {
			return nil, errors.New("unsupported ZIP compression")
		}

		if f.UncompressedSize64 > MaxProfileBytes || total+f.UncompressedSize64 > MaxLibraryBytes {
			return nil, errors.New("ZIP exceeds 64 MiB per file or 128 MiB expanded.")
		}
		if f.CompressedSize64 > uint64(size) ||
			f.UncompressedSize64 > 512*f.CompressedSize64+128*1024 {
			return nil, invalid
		}
		total += f.UncompressedSize64
		compressed += f.CompressedSize64
		offset, err := f.DataOffset()
		if err != nil || offset < 0 || offset+int64(f.CompressedSize64) > start || compressed > uint64(size) || total > MaxLibraryBytes {
			return nil, invalid
		}
	}
	return zr, nil
}

const MaxDirectFiles = 256
const DirectLimitMessage = "Select up to 256 files. For more profiles, use one ZIP archive."

type Upload struct {
	Name   string
	Size   int64
	Reader io.ReaderAt
	Header *multipart.FileHeader
}

type ImportItem struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Path      string `json:"path"`
	Role      string `json:"role"`
	Format    string `json:"format"`
	Duplicate bool   `json:"duplicate"`
	data      []byte
}

type ImportResult struct {
	Items       []ImportItem `json:"items"`
	Source      int          `json:"source"`
	Target      int          `json:"target"`
	Duplicates  int          `json:"duplicates"`
	Unsupported int          `json:"unsupported"`
	Skipped     int          `json:"skipped"`
	Imported    int          `json:"imported"`
}

func profileRole(name, fallback string) string {
	parts := strings.Split(strings.ToLower(name), "/")
	for i := len(parts) - 2; i >= 0; i-- {
		switch parts[i] {
		case "source":
			return "Source"
		case "target":
			return "Target"
		}
	}
	return fallback
}

func profileCandidate(name string) bool {
	lower := strings.ToLower(name)
	if ext := path.Ext(lower); ext != ".txt" && ext != ".gtprofile" {
		return false
	}
	for _, part := range strings.Split(lower, "/") {
		switch part {
		case "cab", "cabs", "cabinet", "cabinets", "config", "settings", "__macosx":
			return false
		}
	}
	return !strings.HasPrefix(path.Base(name), ".")
}

func (r *ImportResult) add(name, fallback string, data []byte, preview bool) {
	info, _, err := Parse(data)
	if err != nil {
		r.Unsupported++
		return
	}
	role := profileRole(name, fallback)
	stem := SanitizeFilename(strings.TrimSuffix(path.Base(name), path.Ext(name)), "Profile")
	if stem == "" {
		r.Skipped++
		return
	}
	ext := ".gtprofile"
	if strings.HasPrefix(info.Format, "XT-") {
		ext = ".txt"
	}
	dest := role + "/" + stem + ext
	id := SHA256Hex([]byte(name + "\x00" + dest + "\x00" + SHA256Hex(data)))
	if preview {
		data = nil
	}
	r.Items = append(r.Items, ImportItem{ID: id, Name: name, Path: dest, Role: role, Format: info.Format, data: data})
	if role == "Source" {
		r.Source++
	} else {
		r.Target++
	}
}

func (r *ImportResult) scan(ctx context.Context, up Upload, fallback string, single, preview bool) error {
	if up.Header != nil {
		file, err := up.Header.Open()
		if err != nil {
			return NewError(400, "Cannot read upload.")
		}
		defer file.Close()
		up.Reader = file
	}
	if !strings.EqualFold(path.Ext(up.Name), ".zip") {
		if !profileCandidate(up.Name) {
			return NewError(400, "Choose .gtprofile, .txt or .zip files.")
		}
		if up.Size > MaxProfileBytes {
			return NewError(413, "Each profile must be at most 64 MiB.")
		}
		b := make([]byte, up.Size)
		if _, err := up.Reader.ReadAt(b, 0); err != nil || bytes.HasPrefix(b, []byte("PK")) {
			return NewError(400, "Invalid profile file.")
		}
		r.add(up.Name, fallback, b, preview)
		return nil
	}
	if !single {
		return NewError(400, "Choose one ZIP archive at a time.")
	}
	zr, err := checkedZIP(up.Reader, up.Size)
	if err != nil {
		return NewError(400, err.Error())
	}
	for _, f := range zr.File {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if f.Mode().IsDir() {
			continue
		}
		candidate := profileCandidate(f.Name) && f.Mode().Perm()&0111 == 0
		data, err := readZIPEntry(f, candidate)
		if err != nil {
			return NewError(400, err.Error())
		}
		if !candidate {
			r.Skipped++
			continue
		}
		r.add(f.Name, fallback, data, preview)
	}
	return nil
}

// Validate even skipped entries, including a declared CRC of zero.
func readZIPEntry(f *zip.File, candidate bool) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, errors.New("Cannot read ZIP entry.")
	}
	var buf bytes.Buffer
	hash := crc32.NewIEEE()
	var dst io.Writer = hash
	if candidate {
		buf.Grow(int(f.UncompressedSize64))
		dst = io.MultiWriter(hash, &buf)
	}
	n, err := io.Copy(dst, io.LimitReader(rc, int64(f.UncompressedSize64)+1))
	rc.Close()
	if err != nil || uint64(n) != f.UncompressedSize64 || hash.Sum32() != f.CRC32 {
		return nil, errors.New("ZIP entry failed size or checksum validation.")
	}
	return buf.Bytes(), nil
}

// ImportProfiles is stateless. A nil selection previews only. On confirmation
// re-parse the upload and bind each choice to its content, role and name.
func (s *Service) ImportProfiles(ctx context.Context, uploads []Upload, fallback string, selected []string) (*ImportResult, error) {
	if fallback == "" {
		fallback = "Source"
	}
	if fallback != "Source" && fallback != "Target" {
		return nil, NewError(400, "Choose Source or Target.")
	}
	if len(uploads) == 0 || len(uploads) > MaxDirectFiles {
		return nil, NewError(400, DirectLimitMessage)
	}
	result := &ImportResult{Items: []ImportItem{}}
	var size int64
	for _, up := range uploads {
		if _, err := checkMemberPath(up.Name); err != nil || up.Name != path.Base(up.Name) || up.Size <= 0 {
			return nil, NewError(400, "Invalid, empty or oversized upload.")
		}
		if up.Size > MaxLibraryBytes-size {
			return nil, NewError(413, "Upload exceeds 128 MiB.")
		}
		size += up.Size
		if err := result.scan(ctx, up, fallback, len(uploads) == 1, selected == nil); err != nil {
			return nil, err
		}
	}
	if len(result.Items) == 0 {
		if selected == nil && len(uploads) == 1 && strings.EqualFold(path.Ext(uploads[0].Name), ".zip") {
			return result, nil
		}
		return nil, NewError(400, "No compatible profiles found.")
	}
	s.renameMu.Lock()
	defer s.renameMu.Unlock()
	root, err := s.EnsureLibraryDir()
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	// Match existing names using the same case and composition rules as the batch.
	for _, role := range []string{"Source", "Target"} {
		dir, err := SafeResolveUnder(root, role, ResolveOptions{})
		if err != nil {
			return nil, err
		}
		entries, err := os.ReadDir(dir)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, saveError(err)
		}
		for _, entry := range entries {
			seen[strings.ToLower(role+"/"+composeName.Replace(entry.Name()))] = true
		}
	}
	available := map[string]ImportItem{}
	for i := range result.Items {
		item := &result.Items[i]
		key := strings.ToLower(item.Path)
		dest, err := SafeResolveUnder(root, item.Path, ResolveOptions{})
		if err != nil {
			return nil, err
		}
		if len(dest) >= 1024 {
			return nil, NewError(400, "Profile path is too long.")
		}
		_, err = os.Lstat(dest)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, NewError(400, "Invalid profile destination.")
		}
		if seen[key] || err == nil {
			item.Duplicate = true
			result.Duplicates++
		} else {
			available[item.ID] = *item
		}
		seen[key] = true
	}
	if selected == nil {
		return result, nil
	}
	if len(selected) == 0 || len(selected) > len(result.Items) {
		return nil, NewError(400, "Select profiles to import.")
	}
	batch := make([]ImportItem, 0, len(selected))
	for _, id := range selected {
		entry, ok := available[id]
		if !ok {
			return nil, NewError(409, "Selection changed or destination exists. Preview again.")
		}
		batch = append(batch, entry)
		delete(available, id)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := publishBatch(root, batch); err != nil {
		return nil, saveError(err)
	}
	result.Imported = len(batch)
	return result, nil
}

func saveError(err error) error {
	switch {
	case errors.Is(err, fs.ErrExist):
		return NewError(409, "Destination already exists. Preview again.")
	case errors.Is(err, fs.ErrPermission):
		return NewError(403, "Permission denied. Check library permissions.")
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT):
		return NewError(507, "Not enough space in the library.")
	default:
		return NewError(500, "Could not save the selected profiles.")
	}
}

// Stage every byte first. Link is exclusive even when another writer wins a
// race after preview. Roll back only links still pointing at our staged files.
func publishBatch(root string, batch []ImportItem) error {
	return publishBatchWithChmod(root, batch, (*os.File).Chmod)
}

func publishBatchWithChmod(root string, batch []ImportItem, chmod func(*os.File, fs.FileMode) error) (err error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer dir.Close()
	stage, err := os.MkdirTemp(root, ".resomatcha-import-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	var linked []ImportItem
	created := make(map[string]fs.FileInfo)
	defer func() {
		if err == nil {
			return
		}
		for _, item := range linked {
			src, e := dir.Lstat(filepath.Join(filepath.Base(stage), item.ID))
			dst, d := dir.Lstat(item.Path)
			if e == nil && d == nil && os.SameFile(src, dst) {
				_ = dir.Remove(item.Path)
			}
		}
		for role, original := range created {
			if current, e := dir.Lstat(role); e == nil && os.SameFile(current, original) {
				_ = dir.Remove(role)
			}
		}
	}()
	shared, err := sharedDestination(root)
	if err != nil {
		return err
	}
	for _, item := range batch {
		if _, err := linkNew(filepath.Join(stage, item.ID), item.data, shared); err != nil {
			return err
		}
	}
	for _, item := range batch {
		roleShared, err := sharedDestination(filepath.Join(root, item.Role))
		if err != nil {
			return err
		}
		dirPerm := fs.FileMode(0700)
		if roleShared {
			dirPerm = 0775
		}
		mkdirErr := dir.Mkdir(item.Role, dirPerm)
		if mkdirErr != nil && !errors.Is(mkdirErr, fs.ErrExist) {
			return mkdirErr
		}
		st, err := dir.Lstat(item.Role)
		if err != nil {
			return err
		}
		if !st.IsDir() {
			return errors.New("invalid role directory")
		}
		if mkdirErr == nil {
			created[item.Role] = st
			if roleShared {
				if err := shareNewDir(dir, item.Role, st, chmod); err != nil {
					return err
				}
			}
		}
		if err := dir.Link(filepath.Join(filepath.Base(stage), item.ID), item.Path); err != nil {
			return err
		}
		linked = append(linked, item)
	}
	return nil
}

// Restore only group bits masked by umask, retaining inherited setgid and
// other access. Use a descriptor so chmod cannot act on a replacement path.
func shareNewDir(dir *os.Root, role string, original fs.FileInfo, chmod func(*os.File, fs.FileMode) error) error {
	parent, err := dir.Stat(".")
	if err != nil {
		return err
	}
	if parent.Mode()&os.ModeSetgid != 0 && group(parent) != group(original) {
		return fs.ErrPermission
	}
	want := original.Mode() | 0070 | parent.Mode()&os.ModeSetgid
	if original.Mode() == want {
		return nil
	}
	f, err := dir.OpenFile(role, os.O_RDONLY|syscall.O_DIRECTORY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	current, err := f.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(original, current) {
		return errors.New("role directory changed")
	}
	if err := chmod(f, want); err != nil {
		return err
	}
	// Unix may clear setgid without returning a chmod error.
	after, err := dir.Lstat(role)
	if err != nil {
		return err
	}
	if !os.SameFile(original, after) || after.Mode() != want {
		return fs.ErrPermission
	}
	return nil
}
