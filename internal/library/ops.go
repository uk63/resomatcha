package library

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// RenameResult matches the JSON payload of POST /api/profiles/rename.
type RenameResult struct {
	OK        bool   `json:"ok"`
	OldPath   string `json:"old_path"`
	Path      string `json:"path"`
	Name      string `json:"name"`
	Unchanged bool   `json:"unchanged"`
}

// RenameProfile atomically renames a profile using os.Link + os.Remove.
func (s *Service) RenameProfile(relPath, newName string) (*RenameResult, error) {
	root, err := s.EnsureLibraryDir()
	if err != nil {
		return nil, err
	}
	rootReal, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, NewError(500, err.Error())
	}

	s.renameMu.Lock()
	defer s.renameMu.Unlock()

	srcPath, err := SafeResolveUnder(rootReal, relPath, ResolveOptions{MustExist: true, ExpectFile: true})
	if err != nil {
		return nil, err
	}
	ext := filepath.Ext(srcPath)
	extLow := strings.ToLower(ext)
	if extLow != ".gtprofile" && extLow != ".txt" {
		return nil, NewError(400, "Only .gtprofile or .txt profile files can be renamed")
	}

	raw := strings.TrimSpace(newName)
	if raw == "" {
		return nil, NewError(400, "New profile name is required")
	}
	if strings.HasSuffix(strings.ToLower(raw), extLow) {
		raw = strings.TrimSpace(raw[:len(raw)-len(ext)])
	}
	safeStem := SanitizeFilename(raw, "")
	if safeStem == "" {
		return nil, NewError(400, "Invalid profile name")
	}

	relSrc, err := filepath.Rel(rootReal, srcPath)
	if err != nil {
		return nil, NewError(500, err.Error())
	}
	relSrcPosix := filepath.ToSlash(relSrc)
	parentPosix := path.Dir(relSrcPosix)
	var relDest string
	if parentPosix == "." {
		relDest = safeStem + ext
	} else {
		relDest = parentPosix + "/" + safeStem + ext
	}
	if relDest == relSrcPosix {
		return &RenameResult{
			OK:        true,
			OldPath:   relSrcPosix,
			Path:      relDest,
			Name:      safeStem,
			Unchanged: true,
		}, nil
	}

	destPath, err := SafeResolveUnder(rootReal, relDest, ResolveOptions{ForbidExists: true})
	if err != nil {
		return nil, err
	}
	if err := linkProfile(srcPath, destPath); err != nil {
		if errors.Is(err, os.ErrExist) {
			return nil, NewError(409, fmt.Sprintf("Target already exists (overwrite forbidden): %s", relDest))
		}
		return nil, NewError(500, fmt.Sprintf("Non-replacing rename failed: %v", err))
	}
	if err := os.Remove(srcPath); err != nil {
		_ = os.Remove(destPath)
		return nil, NewError(500, fmt.Sprintf("Failed to finalize rename: %v", err))
	}

	s.cacheMu.Lock()
	delete(s.inspectCache, relSrcPosix)
	s.cacheMu.Unlock()

	return &RenameResult{
		OK:        true,
		OldPath:   relSrcPosix,
		Path:      relDest,
		Name:      safeStem,
		Unchanged: false,
	}, nil
}

// MoveRoleResult matches the JSON payload of POST /api/profiles/move-role.
type MoveRoleResult struct {
	OK        bool   `json:"ok"`
	OldPath   string `json:"old_path"`
	Path      string `json:"path"`
	Role      string `json:"role"`
	Unchanged bool   `json:"unchanged"`
}

// MoveProfileRole moves a profile between Source and Target folders without overwriting.
func (s *Service) MoveProfileRole(relPath, targetRole string) (*MoveRoleResult, error) {
	if targetRole != "Source" && targetRole != "Target" {
		return nil, NewError(400, "role must be 'Source' or 'Target'")
	}
	root, err := s.EnsureLibraryDir()
	if err != nil {
		return nil, err
	}
	rootReal, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, NewError(500, err.Error())
	}

	s.renameMu.Lock()
	defer s.renameMu.Unlock()

	srcPath, err := SafeResolveUnder(rootReal, relPath, ResolveOptions{MustExist: true, ExpectFile: true})
	if err != nil {
		return nil, err
	}
	extLow := strings.ToLower(filepath.Ext(srcPath))
	if extLow != ".gtprofile" && extLow != ".txt" {
		return nil, NewError(400, "Only .gtprofile or .txt profile files can be moved")
	}

	relSrc, err := filepath.Rel(rootReal, srcPath)
	if err != nil {
		return nil, NewError(500, err.Error())
	}
	relSrcPosix := filepath.ToSlash(relSrc)
	parts := strings.Split(relSrcPosix, "/")
	var relDest string
	if len(parts) >= 2 && (strings.EqualFold(parts[0], "source") || strings.EqualFold(parts[0], "target")) {
		rest := append([]string{targetRole}, parts[1:]...)
		relDest = strings.Join(rest, "/")
	} else {
		relDest = targetRole + "/" + path.Base(relSrcPosix)
	}
	if relDest == relSrcPosix {
		return &MoveRoleResult{
			OK:        true,
			OldPath:   relSrcPosix,
			Path:      relDest,
			Role:      targetRole,
			Unchanged: true,
		}, nil
	}

	destPath, err := SafeResolveUnder(rootReal, relDest, ResolveOptions{ForbidExists: true})
	if err != nil {
		return nil, err
	}
	shared, err := sharedDestination(filepath.Dir(destPath))
	if err != nil {
		return nil, NewError(500, err.Error())
	}
	if err := makeDirs(filepath.Dir(destPath), shared); err != nil {
		return nil, NewError(500, err.Error())
	}
	if err := linkProfile(srcPath, destPath); err != nil {
		if errors.Is(err, os.ErrExist) {
			return nil, NewError(409, fmt.Sprintf("Target already exists (overwrite forbidden): %s", relDest))
		}
		return nil, NewError(500, fmt.Sprintf("Non-replacing move failed: %v", err))
	}
	if err := os.Remove(srcPath); err != nil {
		_ = os.Remove(destPath)
		return nil, NewError(500, fmt.Sprintf("Failed to finalize move: %v", err))
	}

	s.cacheMu.Lock()
	delete(s.inspectCache, relSrcPosix)
	s.cacheMu.Unlock()

	return &MoveRoleResult{
		OK:        true,
		OldPath:   relSrcPosix,
		Path:      relDest,
		Role:      targetRole,
		Unchanged: false,
	}, nil
}

// DeleteResult matches the JSON payload of POST /api/profiles/delete.
type DeleteResult struct {
	OK   bool   `json:"ok"`
	Path string `json:"path"`
}

// DeleteProfile safely removes a single .gtprofile or .txt file inside LibraryDir.
func (s *Service) DeleteProfile(relPath string) (*DeleteResult, error) {
	root, err := s.EnsureLibraryDir()
	if err != nil {
		return nil, err
	}
	rootReal, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, NewError(500, err.Error())
	}

	s.renameMu.Lock()
	defer s.renameMu.Unlock()

	srcPath, err := SafeResolveUnder(rootReal, relPath, ResolveOptions{MustExist: true, ExpectFile: true})
	if err != nil {
		return nil, err
	}
	extLow := strings.ToLower(filepath.Ext(srcPath))
	if extLow != ".gtprofile" && extLow != ".txt" {
		return nil, NewError(400, "Only .gtprofile or .txt profile files can be deleted")
	}
	relSrc, err := filepath.Rel(rootReal, srcPath)
	if err != nil {
		return nil, NewError(500, err.Error())
	}
	relSrcPosix := filepath.ToSlash(relSrc)
	if err := os.Remove(srcPath); err != nil {
		return nil, NewError(500, fmt.Sprintf("Failed to delete profile: %v", err))
	}

	s.cacheMu.Lock()
	delete(s.inspectCache, relSrcPosix)
	s.cacheMu.Unlock()

	return &DeleteResult{
		OK:   true,
		Path: relSrcPosix,
	}, nil
}

// MergeResult matches the JSON payload of POST /api/profiles/merge.
type MergeResult struct {
	OK      bool   `json:"ok"`
	Path    string `json:"path"`
	Message string `json:"message"`
}

// MergeProfilesToFile merges 2+ distinct profiles into a new file without overwriting or unlinking on failure.
func (s *Service) MergeProfilesToFile(mode string, sources []string, outputName, role, subdir string) (*MergeResult, error) {
	root, err := s.EnsureLibraryDir()
	if err != nil {
		return nil, err
	}
	if mode != "merge" && mode != "merge-positions" {
		return nil, NewError(400, "mode must be 'merge' or 'merge-positions'")
	}
	if len(sources) < 2 {
		return nil, NewError(400, "Select at least two profiles to merge")
	}
	resolvedSources := make([]string, 0, len(sources))
	for _, src := range sources {
		p, err := SafeResolveUnder(root, src, ResolveOptions{MustExist: true, ExpectFile: true})
		if err != nil {
			return nil, err
		}
		resolvedSources = append(resolvedSources, p)
	}
	if role != "Source" && role != "Target" {
		return nil, NewError(400, "role must be 'Source' or 'Target'")
	}
	relDir := strings.TrimSpace(subdir)
	if relDir == "" {
		relDir = role
	}
	safeName := SanitizeFilename(outputName, "Merged Profile")
	if safeName == "" {
		return nil, NewError(400, "Invalid profile name.")
	}
	if !strings.HasSuffix(strings.ToLower(safeName), ".gtprofile") {
		safeName += ".gtprofile"
	}
	relOut := relDir + "/" + safeName
	destPath, err := SafeResolveUnder(root, relOut, ResolveOptions{ForbidExists: true})
	if err != nil {
		return nil, err
	}

	payload, msg, err := mergeFiles(mode, resolvedSources)
	if err != nil {
		return nil, NewError(400, err.Error())
	}

	// Atomic no-overwrite publish; never unlink destPath on failure.
	if err := Publish(destPath, payload, false); err != nil {
		return nil, NewError(400, err.Error())
	}
	rootReal, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, NewError(500, err.Error())
	}
	relSaved, err := filepath.Rel(rootReal, destPath)
	if err != nil {
		return nil, NewError(500, err.Error())
	}
	return &MergeResult{
		OK:      true,
		Path:    filepath.ToSlash(relSaved),
		Message: msg,
	}, nil
}

// PackLibrary zips all valid profiles in the library and returns (zipBytes, filename).
func (s *Service) PackLibrary() ([]byte, string, error) {
	root, err := s.EnsureLibraryDir()
	if err != nil {
		return nil, "", err
	}
	data, _, err := packLibrary(root)
	if err != nil {
		return nil, "", NewError(400, err.Error())
	}
	ts := time.Now().UTC().Format("20060102-150405")
	return data, fmt.Sprintf("resomatcha-library-%s.zip", ts), nil
}

// UnpackResult matches the JSON payload of POST /api/library/unpack.
type UnpackResult struct {
	OK        bool   `json:"ok"`
	TargetDir string `json:"target_dir"`
	Message   string `json:"message"`
}

// UnpackLibrary restores a library backup ZIP into a brand-new subdirectory.
func (s *Service) UnpackLibrary(archive io.ReaderAt, size int64, targetSubdir string) (*UnpackResult, error) {
	root, err := s.EnsureLibraryDir()
	if err != nil {
		return nil, err
	}
	if size <= 0 || size > MaxLibraryBytes {
		return nil, NewError(400, "Empty or oversized backup archive")
	}
	relDest := strings.TrimSpace(targetSubdir)
	if relDest == "" {
		relDest = "Restored-" + time.Now().UTC().Format("20060102-150405")
	}
	destDir, err := SafeResolveUnder(root, relDest, ResolveOptions{ForbidExists: true})
	if err != nil {
		return nil, err
	}

	entries, err := readBackup(archive, size)
	if err != nil {
		return nil, NewError(400, err.Error())
	}
	parentDir := filepath.Dir(destDir)
	shared, err := sharedDestination(parentDir)
	if err != nil {
		return nil, NewError(500, err.Error())
	}
	if err := makeDirs(parentDir, shared); err != nil {
		return nil, NewError(500, err.Error())
	}
	if err := restoreBackup(entries, destDir, root); err != nil {
		if errors.Is(err, os.ErrExist) {
			return nil, NewError(409, err.Error())
		}
		return nil, NewError(500, err.Error())
	}

	rootReal, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, NewError(500, err.Error())
	}
	relTarget, err := filepath.Rel(rootReal, destDir)
	if err != nil {
		return nil, NewError(500, err.Error())
	}
	return &UnpackResult{
		OK:        true,
		TargetDir: filepath.ToSlash(relTarget),
		Message:   fmt.Sprintf("Restored %d profiles", len(entries)),
	}, nil
}
