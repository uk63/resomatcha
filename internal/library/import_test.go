package library

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

func upload(name string, data []byte) Upload {
	return Upload{name, int64(len(data)), bytes.NewReader(data), nil}
}

func archive(t *testing.T, names ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for _, name := range names {
		hdr := &zip.FileHeader{Name: name, Method: zip.Deflate}
		data := makeGTP2Bytes(1, 2, 1, nil)
		switch name {
		case "link":
			hdr.SetMode(os.ModeSymlink)
		case "device":
			hdr.SetMode(os.ModeDevice)
		case "exec.txt":
			hdr.SetMode(0755)
		case "notes.txt":
			data = []byte("Notes")
		case "huge":
			data = make([]byte, 2<<20)
		case "bass.txt":
			data = []byte("0.2\n" + strings.Repeat("1\n", 23959))
		}
		w, err := z.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestProfileSelection(t *testing.T) {
	root := t.TempDir()
	s := NewService("", root, "", nil)
	data := makeGTP2Bytes(1, 2, 1, &CaptureMetadata{})
	files := []Upload{upload("Solo.gtprofile", data)}
	preview, err := s.ImportProfiles(t.Context(), files, "Target", nil)
	if err != nil || preview.Target != 1 || preview.Items[0].Format != "GTP2" {
		t.Fatalf("%+v %v", preview, err)
	}
	id := preview.Items[0].ID
	files = append(files, upload("extra.txt", []byte("1\n"+strings.Repeat("1\n", 23916))))
	for _, ids := range [][]string{{}, {id, id}, {id, "unknown"}} {
		if _, err := s.ImportProfiles(t.Context(), files, "Target", ids); err == nil {
			t.Fatal("accepted bad selection")
		}
	}
	if _, err := s.ImportProfiles(t.Context(), files, "Source", []string{id}); err == nil {
		t.Fatal("accepted role change")
	}
	if _, err := s.ImportProfiles(t.Context(), []Upload{upload("Solo.gtprofile", makeGTP2Bytes(2, 1, 1, nil))}, "Target", []string{id}); err == nil {
		t.Fatal("accepted content change")
	}
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		t.Fatal(entries)
	}
	preview, err = s.ImportProfiles(t.Context(), files, "Target", nil)
	if err != nil || preview.Target != 2 {
		t.Fatal(err)
	}
	if _, err := s.ImportProfiles(t.Context(), files, "Target", []string{id, preview.Items[1].ID}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(root, "Target", "Solo.gtprofile"))
	if err != nil || !bytes.Equal(got, data) {
		t.Fatal("native profile changed")
	}
	if list, err := s.ListProfiles(); err != nil || list.Count != 2 {
		t.Fatal(list, err)
	}
}

func TestGeneralArchive(t *testing.T) {
	root := t.TempDir()
	s := NewService("", root, "", nil)
	data := archive(t, "any/one.gtprofile", "two/ONE.gtprofile", "bass.txt", "notes.txt", "CAB/cab.txt", "settings.ini", "exec.txt", "program.exe")
	files := []Upload{upload("collection.zip", data)}
	preview, err := s.ImportProfiles(t.Context(), files, "Source", nil)
	if err != nil || preview.Source != 3 || preview.Duplicates != 1 || preview.Unsupported != 1 || preview.Skipped != 4 || !preview.Items[1].Duplicate || preview.Items[2].Format != "XT-Bass-plain" {
		t.Fatal(preview, err)
	}
	if _, err := s.ImportProfiles(t.Context(), files, "Source", []string{preview.Items[1].ID}); err == nil {
		t.Fatal("duplicate imported")
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "Source")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ImportProfiles(t.Context(), files, "Source", nil); err == nil {
		t.Fatal("symlink followed")
	}
}

func TestUnsafeArchives(t *testing.T) {
	root := t.TempDir()
	s := NewService("", root, "", nil)
	reject := func(u Upload) {
		t.Helper()
		if _, err := s.ImportProfiles(t.Context(), []Upload{u}, "", nil); err == nil {
			t.Errorf("accepted %s", u.Name)
		}
	}
	reject(Upload{"x.txt", MaxLibraryBytes + 1, nil, nil})
	reject(upload("x.gtprofile", []byte("GTP1 83 1 1 1 NaN 3 4")))
	reject(upload("x.arc", []byte("PK invalid")))
	for _, name := range []string{"../x", "/x", "C:/x", "a\\x", "a//b", "a/./b", "a\x00b", "link", "device", "huge", "valid.txt"} {
		reject(upload("bad.zip", archive(t, "valid.txt", name)))
	}
	good := archive(t, "valid.gtprofile")
	reject(upload("short.zip", good[:len(good)-4]))
	reject(upload("mismatch.zip", bytes.Replace(good, []byte("valid"), []byte("../xx"), 1)))
	flags := bytes.Clone(good)
	flags[6] |= 1
	reject(upload("flags.zip", flags))
	for _, offset := range []int{16, 24} {
		b := bytes.Clone(good)
		b[bytes.Index(b, []byte("PK\x01\x02"))+offset] ^= 1
		reject(upload("bad.zip", b))
	}
	binary.LittleEndian.PutUint16(good[len(good)-12:], MaxMembers+1)
	reject(upload("many.zip", good))
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		t.Fatal(entries)
	}
}

func TestBatchRollback(t *testing.T) {
	root := t.TempDir()
	existing := filepath.Join(root, "Target", "existing.txt")
	if err := Publish(existing, []byte("original"), true); err != nil {
		t.Fatal(err)
	}
	batch := []ImportItem{
		{ID: "first", Role: "Source", Path: "Source/new.txt", data: []byte("first")},
		{ID: "second", Role: "Target", Path: "Target/existing.txt", data: []byte("second")},
	}
	if err := publishBatch(root, batch); err == nil {
		t.Fatal("overwrote existing file")
	}
	if entries, _ := os.ReadDir(root); len(entries) != 1 || entries[0].Name() != "Target" {
		t.Fatal(entries)
	}
	if data, _ := os.ReadFile(existing); string(data) != "original" {
		t.Fatal("changed existing profile")
	}
}

func TestImportNames(t *testing.T) {
	root := t.TempDir()
	s := NewService("", root, "", nil)
	data := archive(t, "ギター.txt", "ベース.txt", "キ\u3099ター.txt", "a?.txt", "a*.txt", strings.Repeat("音", 90)+".txt", "é.txt", "e\u0301.txt")
	files := []Upload{upload("names.zip", data)}
	r, err := s.ImportProfiles(t.Context(), files, "Source", nil)
	if err != nil || r.Duplicates != 3 || r.Items[0].Path != "Source/ギター.gtprofile" || r.Items[1].Path != "Source/ベース.gtprofile" || r.Items[5].Path != "Source/"+strings.Repeat("音", 26)+".gtprofile" {
		t.Fatal(r, err)
	}
	if _, err = s.ImportProfiles(t.Context(), files, "Source", []string{r.Items[0].ID}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.RenameProfile(r.Items[0].Path, "楽器２"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../a", "a\\b", "a\u202eb", "x\u200b", "x\n"} {
		if SanitizeFilename(name, "") != "" {
			t.Fatal(name)
		}
	}
	if SanitizeFilename("  A  B-1.5_+() ", "") != "A B-1.5_+()" {
		t.Fatal("ASCII")
	}
}

func TestFormatPreview(t *testing.T) {
	s := NewService("", t.TempDir(), "", nil)
	for _, n := range []int{23916, 23918, 23957, 23959, 23956} {
		_, err := s.ImportProfiles(t.Context(), []Upload{upload("xt.txt", []byte("1\n"+strings.Repeat("1\n", n)))}, "", nil)
		if (err != nil) != (n == 23956) {
			t.Fatal(n, err)
		}
	}
	for _, rich := range []bool{false, true} {
		var data strings.Builder
		head, tail, row := "GTP3 36\n", "", "1\n"
		if rich {
			head, tail, row = "GTP4 36\n", " 1", "1 1 0\n"
		}
		data.WriteString(head)
		for i := 0; i < 36; i++ {
			fmt.Fprintf(&data, "NOTE %d %d 1 918%s\n", i+1, openMIDI6[i/6]+i%6, tail)
			data.WriteString(strings.Repeat(row, 918))
		}
		for _, prefix := range []string{"", "GTM1 1 0 1 48000 0\n"} {
			if _, err := s.ImportProfiles(t.Context(), []Upload{upload("test.gtprofile", []byte(prefix+data.String()))}, "", nil); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestZIPBounds(t *testing.T) {
	good := archive(t, "test.txt")
	central := bytes.Index(good, []byte("PK\x01\x02"))
	for _, offset := range []int{28, central + 34, central + 42, 8, len(good) - 14} {
		b := bytes.Clone(good)
		binary.LittleEndian.PutUint16(b[offset:], 0xffff)
		if _, err := checkedZIP(bytes.NewReader(b), int64(len(b))); err == nil {
			t.Fatal(offset)
		}
	}
	for err, status := range map[error]int{os.ErrExist: 409, os.ErrPermission: 403, syscall.ENOSPC: 507} {
		if saveError(&os.LinkError{Err: err}).(*Error).Status != status {
			t.Fatal(status)
		}
	}
}

func TestImportPermissions(t *testing.T) {
	// umask is process-wide. Isolate these cases from the rest of the suite.
	if os.Getenv("RESOMATCHA_TEST_UMASK_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestImportPermissions$")
		cmd.Env = append(os.Environ(), "RESOMATCHA_TEST_UMASK_CHILD=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("permission tests: %v\n%s", err, out)
		}
		return
	}
	batch := []ImportItem{
		{ID: "a", Role: "Source", Path: "Source/a.txt", data: []byte("a")},
		{ID: "b", Role: "Target", Path: "Target/b.txt", data: []byte("b")},
	}
	mode := func(path string) os.FileMode {
		t.Helper()
		st, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		return st.Mode() & (os.ModePerm | os.ModeSetgid)
	}
	for _, mask := range []int{0002, 0022, 0027, 0077} {
		t.Run(fmt.Sprintf("shared_%04o", mask), func(t *testing.T) {
			defer syscall.Umask(syscall.Umask(mask))
			root := t.TempDir()
			if err := os.Chmod(root, os.ModeSetgid|0770); err != nil {
				t.Fatal(err)
			}
			t.Setenv("RESOMATCHA_SHARED_LIBRARY_DIR", root)
			// Compare with the filesystem's own inheritance (Linux inherits
			// setgid on directories, other platforms may only inherit the gid).
			probe := filepath.Join(root, "probe")
			if err := os.Mkdir(probe, 0775); err != nil {
				t.Fatal(err)
			}
			want := mode(probe) | 0070 | (mode(root) & os.ModeSetgid)
			if runtime.GOOS == "linux" && mode(probe)&os.ModeSetgid == 0 {
				t.Fatal("missing setgid on control directory")
			}
			if err := publishBatch(root, batch); err != nil {
				t.Fatal(err)
			}
			for _, item := range batch {
				if got := mode(filepath.Join(root, item.Role)); got != want {
					t.Errorf("%s: got %v, want %v", item.Role, got, want)
				}
				if got := mode(filepath.Join(root, item.Path)); got != 0660 {
					t.Errorf("%s: got %v", item.Path, got)
				}
			}
		})
		t.Run(fmt.Sprintf("private_%04o", mask), func(t *testing.T) {
			defer syscall.Umask(syscall.Umask(mask))
			root := t.TempDir()
			t.Setenv("RESOMATCHA_SHARED_LIBRARY_DIR", "")
			if err := publishBatch(root, batch); err != nil {
				t.Fatal(err)
			}
			for _, item := range batch {
				if got := mode(filepath.Join(root, item.Role)); got != 0700 {
					t.Errorf("private dir %s: got %04o, want 0700", item.Role, got)
				}
				if got := mode(filepath.Join(root, item.Path)); got != 0600 {
					t.Errorf("private %s: got %04o, want 0600", item.Path, got)
				}
			}
		})
	}
	t.Run("existing_shared", func(t *testing.T) {
		defer syscall.Umask(syscall.Umask(0077))
		root := t.TempDir()
		if err := os.Chmod(root, os.ModeSetgid|0770); err != nil {
			t.Fatal(err)
		}
		t.Setenv("RESOMATCHA_SHARED_LIBRARY_DIR", root)
		for _, item := range batch {
			dir := filepath.Join(root, item.Role)
			if err := os.Mkdir(dir, 0770); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(dir, os.ModeSetgid|0770); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "old.txt"), []byte("old"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if err := publishBatch(root, batch); err != nil {
			t.Fatal(err)
		}
		for _, item := range batch {
			dir := filepath.Join(root, item.Role)
			if mode(filepath.Join(dir, "old.txt")) != 0600 ||
				mode(filepath.Join(root, item.Path)) != 0660 {
				t.Fatalf("unexpected permissions in %s", dir)
			}
		}
	})
	t.Run("existing_private", func(t *testing.T) {
		defer syscall.Umask(syscall.Umask(0077))
		root := t.TempDir()
		t.Setenv("RESOMATCHA_SHARED_LIBRARY_DIR", "")
		for _, item := range batch {
			dir := filepath.Join(root, item.Role)
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "old.txt"), []byte("old"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if err := publishBatch(root, batch); err != nil {
			t.Fatal(err)
		}
		for _, item := range batch {
			dir := filepath.Join(root, item.Role)
			if mode(dir) != 0700 || mode(filepath.Join(dir, "old.txt")) != 0600 ||
				mode(filepath.Join(root, item.Path)) != 0600 {
				t.Fatalf("unexpected private permissions in %s", dir)
			}
		}
	})
	t.Run("chmod failure after first link", func(t *testing.T) {
		defer syscall.Umask(syscall.Umask(0022))
		root := t.TempDir()
		if err := os.Chmod(root, os.ModeSetgid|0770); err != nil {
			t.Fatal(err)
		}
		t.Setenv("RESOMATCHA_SHARED_LIBRARY_DIR", root)
		err := publishBatchWithChmod(root, batch, func(f *os.File, m os.FileMode) error {
			if filepath.Base(f.Name()) == "Target" {
				if mode(filepath.Join(root, batch[0].Path)) != 0660 {
					t.Fatal("expected first profile to be linked")
				}
				return os.ErrPermission
			}
			return f.Chmod(m)
		})
		if err != os.ErrPermission {
			t.Fatalf("expected chmod failure, got %v", err)
		}
		if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
			t.Fatal(entries, err)
		}
	})
}

func TestPublishRejectsRoleSymlink(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "other"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other", filepath.Join(root, "Source")); err != nil {
		t.Fatal(err)
	}
	if err := publishBatch(root, []ImportItem{{ID: "a", Role: "Source", Path: "Source/a.txt"}}); err == nil {
		t.Fatal("followed relative role link")
	}
	if entries, err := os.ReadDir(filepath.Join(root, "other")); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
}
