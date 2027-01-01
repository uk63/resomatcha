package library

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Error carries an HTTP status code alongside a user-facing message.
type Error struct {
	Status  int
	Message string
	Details map[string]any
}

func (e *Error) Error() string {
	return e.Message
}

func NewError(status int, msg string, details ...map[string]any) *Error {
	var d map[string]any
	if len(details) > 0 {
		d = details[0]
	}
	return &Error{Status: status, Message: msg, Details: d}
}

var (
	controlRe  = regexp.MustCompile(`[\p{Cc}\p{Cf}\p{Zl}\p{Zp}\x{115F}\x{1160}\x{3164}\x{FFA0}]`)
	safeNameRe = regexp.MustCompile(`[^\p{L}\p{N} _.\-()+]`)
	spacesRe   = regexp.MustCompile(`\s+`)
)

// ValidateRelPath validates a forward-slash relative path inside the library root.
func ValidateRelPath(relPath string) ([]string, error) {
	raw := strings.TrimSpace(relPath)
	if raw == "" || strings.Contains(raw, `\`) || controlRe.MatchString(raw) {
		return nil, NewError(400, fmt.Sprintf("Invalid path: %q", relPath))
	}
	if strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "~") {
		return nil, NewError(400, "Absolute paths are not allowed")
	}
	parts := strings.Split(raw, "/")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p == "" || p == "." || p == ".." {
			return nil, NewError(400, fmt.Sprintf("Path traversal rejected: %q", relPath))
		}
		out = append(out, p)
	}
	if len(out) == 0 {
		return nil, NewError(400, fmt.Sprintf("Invalid path: %q", relPath))
	}
	return out, nil
}

// Compose common decomposed Latin accents and Japanese voicing marks before filtering.
var composeName = strings.NewReplacer(
	"À", "À", "Á", "Á", "Â", "Â", "Ã", "Ã", "Ä", "Ä",
	"Å", "Å", "Ç", "Ç", "È", "È", "É", "É", "Ê", "Ê",
	"Ë", "Ë", "Ì", "Ì", "Í", "Í", "Î", "Î", "Ï", "Ï",
	"Ñ", "Ñ", "Ò", "Ò", "Ó", "Ó", "Ô", "Ô", "Õ", "Õ",
	"Ö", "Ö", "Ù", "Ù", "Ú", "Ú", "Û", "Û", "Ü", "Ü",
	"Ý", "Ý", "à", "à", "á", "á", "â", "â", "ã", "ã",
	"ä", "ä", "å", "å", "ç", "ç", "è", "è", "é", "é",
	"ê", "ê", "ë", "ë", "ì", "ì", "í", "í", "î", "î",
	"ï", "ï", "ñ", "ñ", "ò", "ò", "ó", "ó", "ô", "ô",
	"õ", "õ", "ö", "ö", "ù", "ù", "ú", "ú", "û", "û",
	"ü", "ü", "ý", "ý", "ÿ", "ÿ", "が", "が", "ぎ", "ぎ",
	"ぐ", "ぐ", "げ", "げ", "ご", "ご", "ざ", "ざ", "じ", "じ",
	"ず", "ず", "ぜ", "ぜ", "ぞ", "ぞ", "だ", "だ", "ぢ", "ぢ",
	"づ", "づ", "で", "で", "ど", "ど", "ば", "ば", "ぱ", "ぱ",
	"び", "び", "ぴ", "ぴ", "ぶ", "ぶ", "ぷ", "ぷ", "べ", "べ",
	"ぺ", "ぺ", "ぼ", "ぼ", "ぽ", "ぽ", "ゔ", "ゔ", "ゞ", "ゞ",
	"ガ", "ガ", "ギ", "ギ", "グ", "グ", "ゲ", "ゲ", "ゴ", "ゴ",
	"ザ", "ザ", "ジ", "ジ", "ズ", "ズ", "ゼ", "ゼ", "ゾ", "ゾ",
	"ダ", "ダ", "ヂ", "ヂ", "ヅ", "ヅ", "デ", "デ", "ド", "ド",
	"バ", "バ", "パ", "パ", "ビ", "ビ", "ピ", "ピ", "ブ", "ブ",
	"プ", "プ", "ベ", "ベ", "ペ", "ペ", "ボ", "ボ", "ポ", "ポ",
	"ヴ", "ヴ", "ヷ", "ヷ", "ヸ", "ヸ", "ヹ", "ヹ", "ヺ", "ヺ",
	"ヾ", "ヾ",
)

// SanitizeFilename strips unsafe characters from a user-provided profile name.
func SanitizeFilename(name, def string) string {
	if !utf8.ValidString(name) || controlRe.MatchString(name) || strings.ContainsAny(name, "/\\") || strings.TrimSpace(name) == ".." {
		return ""
	}
	name = composeName.Replace(name)
	cleaned := strings.Trim(safeNameRe.ReplaceAllString(strings.TrimSpace(name), "_"), " .")
	cleaned = strings.Trim(spacesRe.ReplaceAllString(cleaned, " "), " .")
	if len(cleaned) > 80 {
		end := 80
		for !utf8.RuneStart(cleaned[end]) {
			end--
		}
		cleaned = strings.Trim(cleaned[:end], " .")
	}
	if cleaned == "" || cleaned == "." || cleaned == ".." {
		return def
	}
	return cleaned
}

// ResolveOptions configures SafeResolveUnder checks.
type ResolveOptions struct {
	MustExist    bool
	ForbidExists bool
	ExpectFile   bool
}

// SafeResolveUnder resolves relPath strictly under root, rejecting symlinks and traversal.
func SafeResolveUnder(root, relPath string, opts ResolveOptions) (string, error) {
	rootInfo, err := os.Lstat(root)
	if err != nil {
		return "", NewError(500, fmt.Sprintf("Library directory does not exist: %s", root))
	}
	if rootInfo.Mode()&os.ModeSymlink != 0 || !rootInfo.IsDir() {
		return "", NewError(500, "Library directory is invalid or a symlink")
	}
	rootReal, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", NewError(500, fmt.Sprintf("Cannot resolve library directory: %v", err))
	}
	parts, err := ValidateRelPath(relPath)
	if err != nil {
		return "", err
	}

	cur := rootReal
	for _, part := range parts {
		cur = filepath.Join(cur, part)
		if linfo, lerr := os.Lstat(cur); lerr == nil {
			if linfo.Mode()&os.ModeSymlink != 0 {
				return "", NewError(400, fmt.Sprintf("Symlink rejected: %s", relPath))
			}
		} else if !errors.Is(lerr, fs.ErrNotExist) {
			return "", NewError(400, fmt.Sprintf("Cannot access path %s: %v", relPath, lerr))
		}
	}

	relCheck, err := filepath.Rel(rootReal, cur)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) || filepath.IsAbs(relCheck) {
		return "", NewError(400, fmt.Sprintf("Path escapes library directory: %s", relPath))
	}

	info, statErr := os.Lstat(cur)
	if opts.MustExist {
		if errors.Is(statErr, fs.ErrNotExist) {
			return "", NewError(404, fmt.Sprintf("File not found: %s", relPath))
		}
		if statErr != nil {
			return "", NewError(400, fmt.Sprintf("Cannot stat %s: %v", relPath, statErr))
		}
		if opts.ExpectFile && !info.Mode().IsRegular() {
			return "", NewError(400, fmt.Sprintf("Not a regular file: %s", relPath))
		}
	}
	if opts.ForbidExists && statErr == nil {
		return "", NewError(409, fmt.Sprintf("Target already exists (overwrite forbidden): %s", relPath))
	}
	return cur, nil
}

func openLocalFile(path string, limit int64) (*os.File, int64, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, 0, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, 0, fmt.Errorf("invalid file: %s", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) || actual.Size() > limit {
		f.Close()
		return nil, 0, fmt.Errorf("invalid file: %s", path)
	}
	return f, actual.Size(), nil
}

// ReadLocalFile reads a regular non-symlink file capped at maxBytes.
func ReadLocalFile(path string, maxBytes int64) ([]byte, error) {
	f, size, err := openLocalFile(path, maxBytes)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data := make([]byte, size+1)
	n, err := io.ReadFull(f, data)
	if int64(n) != size || (err != io.ErrUnexpectedEOF && err != io.EOF) {
		return nil, fmt.Errorf("file changed or unreadable: %s", path)
	}
	return data[:n], nil
}
