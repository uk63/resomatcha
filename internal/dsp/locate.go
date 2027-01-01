package dsp

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// BinaryName is the internal C++ DSP executable invoked by resomatcha and resomatcha-studio.
const BinaryName = "resomatcha-dsp"

// DefaultLibexecRel is the relative directory from bindir to libexecdir.
// CMake overrides this via -ldflags -X for custom install layouts.
var DefaultLibexecRel = "../libexec/resomatcha"

// IsExecutableFile reports whether path exists as a regular file executable by the current process.
func IsExecutableFile(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 && CanExecute(path)
}

// ValidateBinary normalizes binPath to an absolute path and verifies that it points to an
// existing regular executable file. Directories and PATH lookups are never accepted.
func ValidateBinary(binPath string) (string, error) {
	trimmed := strings.TrimSpace(binPath)
	if trimmed == "" {
		return "", fmt.Errorf("missing %s executable path", BinaryName)
	}
	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return "", fmt.Errorf("cannot normalize %s path %q: %w", BinaryName, trimmed, err)
	}
	abs = filepath.Clean(abs)
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("missing %s at %s: %w", BinaryName, abs, err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("expected %s executable file, got directory %s", BinaryName, abs)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s at %s is not a regular file", BinaryName, abs)
	}
	if info.Mode().Perm()&0o111 == 0 || !CanExecute(abs) {
		return "", fmt.Errorf("%s at %s is not executable", BinaryName, abs)
	}
	return abs, nil
}

// ResolveBinary locates resomatcha-dsp as an absolute path without falling back to PATH.
// When explicitDir is non-empty, only explicitDir/resomatcha-dsp is checked.
// Otherwise, executable-relative libexecdir is checked first, followed by the
// executable's own directory (for running directly from a build tree).
func ResolveBinary(explicitDir string) (string, error) {
	if strings.TrimSpace(explicitDir) != "" {
		return ResolveBinaryFromExe("", explicitDir)
	}
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("cannot locate current executable to resolve %s: %w", BinaryName, err)
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	return ResolveBinaryFromExe(exe, "")
}

// ResolveBinaryFromExe resolves resomatcha-dsp as an absolute path relative to exePath or
// explicitDir, never falling back to PATH.
func ResolveBinaryFromExe(exePath, explicitDir string) (string, error) {
	if dir := strings.TrimSpace(explicitDir); dir != "" {
		absDir, err := filepath.Abs(dir)
		if err != nil {
			return "", fmt.Errorf("cannot normalize %s directory %q: %w", BinaryName, dir, err)
		}
		return ValidateBinary(filepath.Join(absDir, BinaryName))
	}
	if strings.TrimSpace(exePath) == "" {
		return "", fmt.Errorf("cannot resolve %s: missing executable path", BinaryName)
	}
	absExe, err := filepath.Abs(exePath)
	if err != nil {
		return "", fmt.Errorf("cannot normalize executable path %q: %w", exePath, err)
	}
	exeDir := filepath.Dir(filepath.Clean(absExe))
	candidates := []string{
		filepath.Clean(filepath.Join(exeDir, DefaultLibexecRel, BinaryName)),
		filepath.Clean(filepath.Join(exeDir, BinaryName)),
	}
	for _, c := range candidates {
		if valid, err := ValidateBinary(c); err == nil {
			return valid, nil
		}
	}
	return "", fmt.Errorf(
		"missing or non-executable %s (checked %s and %s; install CLI component into the same prefix or specify --build-dir)",
		BinaryName, candidates[0], candidates[1],
	)
}

// ResolveConfigured resolves resomatcha-dsp for Studio services.
// When pinnedBin is configured (e.g. resolved at Studio startup), only that exact executable
// path is validated so runtime removal or permission loss is detected immediately rather than
// falling back to another location or PATH.
func ResolveConfigured(pinnedBin, explicitDir string) (string, error) {
	if strings.TrimSpace(pinnedBin) != "" {
		return ValidateBinary(pinnedBin)
	}
	if strings.TrimSpace(explicitDir) != "" {
		return ResolveBinaryFromExe("", explicitDir)
	}
	return ResolveBinary("")
}
