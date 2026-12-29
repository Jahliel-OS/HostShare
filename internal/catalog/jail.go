package catalog

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
)

var (
	// ErrPathEscape indicates a path attempted to escape its approved shared root.
	ErrPathEscape = errors.New("path escapes shared root")
	// ErrNotRegularFile indicates a resolved path is not a regular file.
	ErrNotRegularFile = errors.New("not a regular file")
)

// CanonicalRoot validates and resolves an approved shared root directory.
func CanonicalRoot(rootPath string) (string, error) {
	if strings.TrimSpace(rootPath) == "" {
		return "", fmt.Errorf("catalog: empty root path")
	}
	abs, err := filepath.Abs(rootPath)
	if err != nil {
		return "", fmt.Errorf("catalog: abs root %q: %w", rootPath, err)
	}
	resolved, err := filepath.EvalSymlinks(filepath.Clean(abs))
	if err != nil {
		return "", fmt.Errorf("catalog: eval root symlinks %q: %w", rootPath, err)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", fmt.Errorf("catalog: stat root %q: %w", resolved, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("catalog: root %q is not a directory", resolved)
	}
	return filepath.Clean(resolved), nil
}

// ResolveSafePath canonicalizes relPath inside rootPath and verifies symlink containment.
func ResolveSafePath(rootPath, relPath string) (string, os.FileInfo, error) {
	if strings.TrimSpace(relPath) == "" || strings.ContainsRune(relPath, '\x00') {
		return "", nil, fmt.Errorf("catalog: invalid relative path: %w", ErrPathEscape)
	}
	slashRel := filepath.ToSlash(relPath)
	if strings.HasPrefix(slashRel, "/") || filepath.IsAbs(relPath) {
		return "", nil, fmt.Errorf("catalog: absolute relative path %q: %w", relPath, ErrPathEscape)
	}
	for _, seg := range strings.Split(slashRel, "/") {
		if seg == ".." {
			return "", nil, fmt.Errorf("catalog: traversal segment in %q: %w", relPath, ErrPathEscape)
		}
	}

	realRoot, err := CanonicalRoot(rootPath)
	if err != nil {
		return "", nil, err
	}

	candidate := filepath.Clean(filepath.Join(realRoot, filepath.FromSlash(slashRel)))
	if err := ensureContained(realRoot, candidate); err != nil {
		return "", nil, err
	}

	realTarget, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", nil, fmt.Errorf("catalog: resolve target %q: %w", relPath, err)
	}
	realTarget = filepath.Clean(realTarget)
	if err := ensureContained(realRoot, realTarget); err != nil {
		return "", nil, err
	}

	info, err := os.Stat(realTarget)
	if err != nil {
		return "", nil, fmt.Errorf("catalog: stat target %q: %w", relPath, err)
	}
	if !info.Mode().IsRegular() {
		return "", nil, fmt.Errorf("catalog: %q: %w", relPath, ErrNotRegularFile)
	}
	return realTarget, info, nil
}

func ensureContained(realRoot, target string) error {
	if !strings.EqualFold(filepath.VolumeName(realRoot), filepath.VolumeName(target)) {
		return fmt.Errorf("catalog: volume mismatch: %w", ErrPathEscape)
	}
	rel, err := filepath.Rel(realRoot, target)
	if err != nil {
		return fmt.Errorf("catalog: rel check: %w", ErrPathEscape)
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("catalog: resolved path %q outside root: %w", rel, ErrPathEscape)
	}
	return nil
}

// NormalizeRelDir extracts a normalized, forward-slash-separated relative subfolder path
// from a root-relative file path (returning "" for files directly inside the shared root).
func NormalizeRelDir(relPath string) string {
	slash := strings.ReplaceAll(strings.TrimSpace(relPath), "\\", "/")
	if slash == "" {
		return ""
	}
	cleaned := path.Clean(slash)
	if cleaned == "." || cleaned == "/" || cleaned == "" {
		return ""
	}
	dir := path.Dir(cleaned)
	if dir == "." || dir == "/" {
		return ""
	}
	dir = strings.Trim(dir, "/")
	if dir == "" || dir == "." || dir == ".." || strings.HasPrefix(dir, "../") {
		return ""
	}
	return dir
}
