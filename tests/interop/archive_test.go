//go:build interop

package interop

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

const prefix = "ResoMatcha Library/"

func files(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	check(t, filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			out[strings.TrimPrefix(p, dir+"/")] = read(t, p)
		}
		return nil
	}))
	return out
}

func contents(t *testing.T, path string) map[string]string {
	t.Helper()
	z, err := zip.OpenReader(path)
	check(t, err)
	defer z.Close()
	result := map[string]string{}
	for _, member := range z.File {
		name, ok := strings.CutPrefix(member.Name, prefix)
		if !ok || !member.Mode().IsRegular() {
			t.Fatal(member.Name)
		}
		if _, dup := result[name]; dup {
			t.Fatal("duplicate", name)
		}
		f, err := member.Open()
		check(t, err)
		b, err := io.ReadAll(f)
		check(t, err)
		check(t, f.Close())
		result[name] = string(b)
	}
	return result
}

func pack(t *testing.T, folder, path string, want map[string]string) {
	t.Helper()
	equal(t, cli(t, "pack", folder, path), fmt.Sprintf("Packed %d profiles\n", len(want)))
	if !maps.Equal(contents(t, path), want) {
		t.Fatalf("unexpected ZIP paths or bytes in %s", path)
	}
}

func backups(t *testing.T) {
	expected := map[string]string{
		"Target/階層/平坦.gtprofile": positions(23918, 0, "1", true),
		"Source/é space.txt":     "GTP1 83.0 1 1\r\n1 2 3 4\r\n",
	}
	for name, raw := range expected {
		write(t, "backup/"+name, raw)
	}
	// File systems may normalize the spelling of accented names.
	expected = files(t, "backup")
	for range 2 {
		pack(t, "backup", "data.zip", expected)
	}
	equal(t, cli(t, "unpack", "data.zip", "restored"), "Restored 2 profiles\n")
	reject(t, "unpack", "data.zip", "restored")
	if !maps.Equal(files(t, "restored"), expected) {
		t.Fatal("backup round trip")
	}
	// An independently constructed ZIP must also be accepted.
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, raw := range expected {
		f, err := z.CreateHeader(&zip.FileHeader{Name: prefix + name, Method: zip.Store})
		check(t, err)
		_, err = io.WriteString(f, raw)
		check(t, err)
	}
	check(t, z.Close())
	cli(t, "unpack", write(t, "input.zip", b.String()), "restore 2")
	if !maps.Equal(files(t, "restore 2"), expected) {
		t.Fatal("stored ZIP restore")
	}
	check(t, os.Symlink("missing", "backup/link"))
	reject(t, "pack", "backup", "failed")
}

func unsafeArchives(t *testing.T, plain string) {
	const member = prefix + "profile.txt"
	makeZip := func(names []string, data string, method uint16, link bool) []byte {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		for _, name := range names {
			h := &zip.FileHeader{Name: name, Method: method}
			if link {
				h.SetMode(os.ModeSymlink | 0777)
			}
			w, err := z.CreateHeader(h)
			check(t, err)
			_, err = io.WriteString(w, data)
			check(t, err)
		}
		check(t, z.Close())
		return b.Bytes()
	}
	refuse := func(data []byte) { t.Helper(); reject(t, "unpack", write(t, "bad.zip", string(data)), "failed") }
	for _, names := range [][]string{{"Source/file.txt"}, {"../escape.gtprofile"}, {prefix + "../outside.txt"}, {member, member}, {prefix + "a//b.txt"}, {prefix + "bad.json"}, {member, member + "/nested.txt"}} {
		refuse(makeZip(names, plain, zip.Store, false))
	}
	refuse(makeZip([]string{member}, plain, zip.Store, true))
	refuse([]byte("PK"))
	stored := makeZip([]string{member}, plain, zip.Store, false)
	central := bytes.Index(stored, []byte("PK\x01\x02"))
	descriptor := bytes.Index(stored, []byte("PK\x07\x08"))
	if central < 0 || descriptor < 0 {
		t.Fatal("invalid ZIP fixture")
	}
	encrypted := bytes.Clone(stored)
	encrypted[6] |= 1
	encrypted[central+8] |= 1
	refuse(encrypted)
	// Zero all checksum fields consistently, including the data descriptor.
	corrupt := bytes.Clone(stored)
	for _, i := range []int{14, descriptor + 4, central + 16} {
		clear(corrupt[i : i+4])
	}
	refuse(corrupt)
	stored[30] ^= 1
	refuse(stored)
	refuse(makeZip([]string{member}, plain+strings.Repeat(" ", 1500000), zip.Deflate, false))
	names := make([]string, 4097)
	for i := range names {
		names[i] = fmt.Sprintf("%s%d.txt", prefix, i)
	}
	refuse(makeZip(names, plain, zip.Store, false))
	for path, size := range map[string]int64{"huge.zip": 128, "huge.gtprofile": 64} {
		check(t, os.Truncate(write(t, path, ""), size*1024*1024+1))
		if path == "huge.zip" {
			reject(t, "unpack", path, "failed")
		} else {
			reject(t, "inspect", path)
		}
	}
	absent(t, "outside.txt")
	absent(t, "escape.gtprofile")
}

func integrity(t *testing.T) {
	a := "GTP2 83 1 .1 1\n" + strings.Repeat("1 1 0\n", 4)
	b := "GTP2 83.0 1.0 0.10 1\n" + strings.Repeat("1.0 1 -0.0\n", 4)
	f := write(t, "tree/Nested/Source/capture.gtprofile", a)
	g := write(t, "duplicate.gtprofile", b)
	reject(t, "merge", "failed", f, g)
	write(t, g, strings.ReplaceAll(b, "1.0 1 -0.0", "2.0 1 -0.0"))
	cli(t, "merge", "merged", f, g)
	x := write(t, "a", positions(918, 0, "1", false))
	y := write(t, "b", strings.ReplaceAll(positions(918, 0, "1", true), "1 1 0\n", "1.0 1 -0.0\n"))
	reject(t, "merge-positions", "failed", x, y)
	write(t, "tree/root.gtprofile", b)
	expected := files(t, "tree")
	pack(t, "tree", "backup.zip", expected)
	cli(t, "unpack", "backup.zip", "restore")
	reject(t, "unpack", "backup.zip", "restore")
	if !maps.Equal(expected, files(t, "restore")) {
		t.Fatal("nested restore changed")
	}
	for _, path := range []string{filepath.Dir(f), f, g, "missing"} {
		check(t, os.Symlink(absolute(t, path), "tree/symlink"))
		reject(t, "pack", "tree", "failed")
		check(t, os.Remove("tree/symlink"))
	}
	// Refuse both symlink and regular-file overwrites without modifying their targets.
	check(t, os.Symlink(f, "alias"))
	reject(t, "convert", g, "alias")
	reject(t, "convert", g, f)
	equal(t, read(t, f), a)
	t.Run("permissions", permissions)
}

func permissions(t *testing.T) {
	// Each CTest case runs in its own process. Exercise a restrictive umask.
	defer syscall.Umask(syscall.Umask(0077))
	for _, p := range []string{"shared", "shared-private"} {
		check(t, os.Mkdir(p, 0700))
		check(t, os.Chmod(p, os.ModeSetgid|0770))
	}
	t.Setenv("RESOMATCHA_SHARED_LIBRARY_DIR", absolute(t, "shared"))
	for dir, perm := range map[string]os.FileMode{"shared": 0660, "shared-private": 0600} {
		cli(t, "convert", "duplicate.gtprofile", dir+"/lib/Nested/x.gtprofile")
		cli(t, "add", "duplicate.gtprofile", dir+"/lib", "--role", "Target", "--name", "Test")
		cli(t, "pack", dir+"/lib", dir+"/pack.zip")
		cli(t, "unpack", dir+"/pack.zip", dir+"/restore")
		parent, err := os.Stat(dir)
		check(t, err)
		check(t, filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			st, err := d.Info()
			if err != nil {
				return err
			}
			if !st.IsDir() {
				equal(t, st.Mode().Perm(), perm)
			}
			if dir == "shared" {
				equal(t, st.Sys().(*syscall.Stat_t).Gid, parent.Sys().(*syscall.Stat_t).Gid)
				if st.IsDir() {
					equal(t, st.Mode().Perm()&0070, 0070)
					if runtime.GOOS == "linux" && st.Mode()&os.ModeSetgid == 0 {
						t.Fatalf("missing setgid %s", p)
					}
				}
			}
			return nil
		}))
	}
}
