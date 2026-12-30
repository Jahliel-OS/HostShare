package config

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// EnvDataDir overrides the default OS-specific HostShare persistent data directory.
const EnvDataDir = "HOSTSHARING_DATA_DIR"

const appDirName = "HostShare"

// StoragePaths holds resolved filesystem locations for persistent state and regenerable caches.
type StoragePaths struct {
	DataDir       string
	DBPath        string
	TSNetStateDir string
	ThumbCacheDir string
}

// ResolveStoragePaths resolves permanent OS-specific paths (or a portable --data-dir / HOSTSHARING_DATA_DIR override).
func ResolveStoragePaths(dataDirOverride string) (StoragePaths, error) {
	override := strings.TrimSpace(dataDirOverride)
	if override != "" {
		abs, err := filepath.Abs(override)
		if err != nil {
			return StoragePaths{}, fmt.Errorf("config: resolve data dir %q: %w", override, err)
		}
		dataDir := filepath.Clean(abs)
		return StoragePaths{
			DataDir:       dataDir,
			DBPath:        filepath.Join(dataDir, "hostshare.db"),
			TSNetStateDir: filepath.Join(dataDir, "tsnet"),
			ThumbCacheDir: filepath.Join(dataDir, "cache", "thumbs"),
		}, nil
	}

	userCfgDir, err := os.UserConfigDir()
	if err != nil || strings.TrimSpace(userCfgDir) == "" {
		return StoragePaths{}, fmt.Errorf("config: resolve user config dir: %w", err)
	}
	dataDir := filepath.Clean(filepath.Join(userCfgDir, appDirName))

	thumbDir := filepath.Join(dataDir, "cache", "thumbs")
	if userCacheDir, cacheErr := os.UserCacheDir(); cacheErr == nil && strings.TrimSpace(userCacheDir) != "" {
		thumbDir = filepath.Clean(filepath.Join(userCacheDir, appDirName, "thumbs"))
	}

	return StoragePaths{
		DataDir:       dataDir,
		DBPath:        filepath.Join(dataDir, "hostshare.db"),
		TSNetStateDir: filepath.Join(dataDir, "tsnet"),
		ThumbCacheDir: thumbDir,
	}, nil
}

// MigrateLegacyState performs a safe, one-time copy of legacy CWD/executable-dir state
// (hostshare.db and .hostshare-tsnet) into target when target is uninitialized.
// Existing files in target are never overwritten.
func MigrateLegacyState(target StoragePaths, extraLegacyDirs ...string) ([]string, error) {
	candidates := uniqueCleanDirs(append([]string{"."}, extraLegacyDirs...)...)
	var migrated []string

	if !fileExists(target.DBPath) {
		targetDBDir := filepath.Clean(filepath.Dir(target.DBPath))
		for _, dir := range candidates {
			if dir == targetDBDir {
				continue
			}
			legacyDB := filepath.Join(dir, "hostshare.db")
			if !fileExists(legacyDB) {
				continue
			}
			if err := os.MkdirAll(targetDBDir, 0o700); err != nil {
				return migrated, fmt.Errorf("config: create db dir %q: %w", targetDBDir, err)
			}
			if err := copyFileAtomic(legacyDB, target.DBPath, 0o600); err != nil {
				return migrated, fmt.Errorf("config: migrate db from %q: %w", legacyDB, err)
			}
			for _, suffix := range []string{"-wal", "-shm"} {
				srcSidecar := legacyDB + suffix
				dstSidecar := target.DBPath + suffix
				if fileExists(srcSidecar) && !fileExists(dstSidecar) {
					if err := copyFileAtomic(srcSidecar, dstSidecar, 0o600); err != nil {
						return migrated, fmt.Errorf("config: migrate db sidecar %q: %w", srcSidecar, err)
					}
				}
			}
			migrated = append(migrated, fmt.Sprintf("migrated database %s -> %s", legacyDB, target.DBPath))
			break
		}
	}

	if dirEmptyOrMissing(target.TSNetStateDir) {
		targetTSNet := filepath.Clean(target.TSNetStateDir)
		for _, dir := range candidates {
			legacyTSNet := filepath.Clean(filepath.Join(dir, ".hostshare-tsnet"))
			if legacyTSNet == targetTSNet || dirEmptyOrMissing(legacyTSNet) {
				continue
			}
			if err := copyDirMissing(legacyTSNet, targetTSNet); err != nil {
				return migrated, fmt.Errorf("config: migrate tsnet state from %q: %w", legacyTSNet, err)
			}
			migrated = append(migrated, fmt.Sprintf("migrated tsnet state %s -> %s", legacyTSNet, targetTSNet))
			break
		}
	}

	return migrated, nil
}

func uniqueCleanDirs(dirs ...string) []string {
	seen := make(map[string]struct{}, len(dirs))
	out := make([]string, 0, len(dirs))
	for _, raw := range dirs {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		abs, err := filepath.Abs(trimmed)
		if err != nil {
			continue
		}
		clean := filepath.Clean(abs)
		if _, ok := seen[clean]; ok {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
	}
	return out
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func dirEmptyOrMissing(path string) bool {
	entries, err := os.ReadDir(path)
	if err != nil {
		return true
	}
	return len(entries) == 0
}

func copyFileAtomic(src, dst string, mode fs.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}

	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

func copyDirMissing(srcDir, dstDir string) error {
	return filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil {
			return err
		}
		dstPath := filepath.Join(dstDir, rel)
		if d.IsDir() {
			return os.MkdirAll(dstPath, 0o700)
		}
		if fileExists(dstPath) {
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(dstPath), 0o700); err != nil {
			return err
		}
		return copyFileAtomic(path, dstPath, 0o600)
	})
}
