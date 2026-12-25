package seed

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	assetsRoot        = "assets"
	companyDirName    = "company"
	projectsDirName   = "projects"
	productManualFile = "product-manual.md"
	productManualRel  = companyDirName + "/" + productManualFile
	dirPerm           = 0o750
	filePerm          = 0o644
)

//go:embed all:assets
var assetsFS embed.FS

// EnsureInitialized materializes embedded seed files into dataDir when company/product-manual.md is absent.
func EnsureInitialized(dataDir string) (bool, error) {
	sub, err := fs.Sub(assetsFS, assetsRoot)
	if err != nil {
		return false, fmt.Errorf("open embedded assets: %w", err)
	}
	return ensureInitializedFromFS(dataDir, sub)
}

// Reset removes company/ and projects/ under dataDir and re-materializes the factory seed assets.
func Reset(dataDir string) error {
	sub, err := fs.Sub(assetsFS, assetsRoot)
	if err != nil {
		return fmt.Errorf("open embedded assets: %w", err)
	}
	return resetFromFS(dataDir, sub)
}

func ensureInitializedFromFS(dataDir string, srcFS fs.FS) (bool, error) {
	root, err := cleanDataDir(dataDir)
	if err != nil {
		return false, err
	}

	exists, err := hasValidSeedMarker(root)
	if err != nil {
		return false, err
	}
	if exists {
		return false, nil
	}

	if err := materializeFromFS(root, srcFS); err != nil {
		return false, err
	}
	return true, nil
}

func resetFromFS(dataDir string, srcFS fs.FS) error {
	root, err := cleanDataDir(dataDir)
	if err != nil {
		return err
	}

	realRoot, err := ensureRootDir(root)
	if err != nil {
		return err
	}

	for _, name := range []string{companyDirName, projectsDirName} {
		target, err := verifySafeRelPath(realRoot, name)
		if err != nil {
			return fmt.Errorf("validate %s: %w", name, err)
		}
		if err := os.RemoveAll(target); err != nil {
			return fmt.Errorf("remove %s: %w", name, err)
		}
	}

	return materializeFromFS(root, srcFS)
}

func cleanDataDir(dataDir string) (string, error) {
	if strings.TrimSpace(dataDir) == "" {
		return "", errors.New("dataDir must not be empty")
	}
	return filepath.Clean(dataDir), nil
}

func ensureRootDir(root string) (string, error) {
	if err := os.MkdirAll(root, dirPerm); err != nil {
		return "", fmt.Errorf("create data dir: %w", err)
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("resolve data dir: %w", err)
	}
	info, err := os.Stat(realRoot)
	if err != nil {
		return "", fmt.Errorf("stat data dir: %w", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("data dir %q is not a directory", root)
	}
	return realRoot, nil
}

func hasValidSeedMarker(root string) (bool, error) {
	info, err := os.Stat(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("stat data dir: %w", err)
	}
	if !info.IsDir() {
		return false, fmt.Errorf("data dir %q is not a directory", root)
	}

	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false, fmt.Errorf("resolve data dir: %w", err)
	}

	manualPath, err := verifySafeRelPath(realRoot, productManualRel)
	if err != nil {
		return false, fmt.Errorf("validate seed marker: %w", err)
	}

	markerInfo, err := os.Lstat(manualPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("stat seed marker: %w", err)
	}
	if markerInfo.IsDir() {
		return false, fmt.Errorf("seed marker %q is a directory", manualPath)
	}
	return true, nil
}

func materializeFromFS(root string, srcFS fs.FS) error {
	realRoot, err := ensureRootDir(root)
	if err != nil {
		return err
	}
	if err := mkdirAllConfined(realRoot, projectsDirName); err != nil {
		return fmt.Errorf("create projects dir: %w", err)
	}

	var dirs []string
	var files []string
	hasManual := false

	err = fs.WalkDir(srcFS, ".", func(rel string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if rel == "." {
			return nil
		}
		if err := validateCanonicalRel(rel); err != nil {
			return fmt.Errorf("invalid embedded path %q: %w", rel, err)
		}
		if d.IsDir() {
			dirs = append(dirs, rel)
			return nil
		}
		if rel == productManualRel {
			hasManual = true
			return nil
		}
		files = append(files, rel)
		return nil
	})
	if err != nil {
		return err
	}
	if !hasManual {
		return fmt.Errorf("embedded seed assets missing %s", productManualRel)
	}

	for _, rel := range dirs {
		if err := mkdirAllConfined(realRoot, rel); err != nil {
			return fmt.Errorf("create seed dir %s: %w", rel, err)
		}
	}

	for _, rel := range files {
		if err := copySeedFile(realRoot, srcFS, rel); err != nil {
			return err
		}
	}

	// Publish product-manual.md last so a partial initialization failure never marks the workspace as initialized.
	return copySeedFile(realRoot, srcFS, productManualRel)
}

func copySeedFile(realRoot string, srcFS fs.FS, rel string) error {
	data, err := fs.ReadFile(srcFS, rel)
	if err != nil {
		return fmt.Errorf("read embedded file %s: %w", rel, err)
	}
	if err := writeFileAtomicConfined(realRoot, rel, data); err != nil {
		return fmt.Errorf("write seed file %s: %w", rel, err)
	}
	return nil
}

func validateCanonicalRel(rel string) error {
	if rel == "" || strings.TrimSpace(rel) != rel || strings.HasPrefix(rel, "/") || strings.Contains(rel, "\\") {
		return errors.New("path must be a clean relative slash path")
	}
	if path.Clean(rel) != rel {
		return errors.New("path must be canonical")
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return errors.New("path contains forbidden segment")
		}
	}
	return nil
}

// verifySafeRelPath checks every existing component under realRoot and rejects symlinks or root escapes.
func verifySafeRelPath(realRoot, rel string) (string, error) {
	if err := validateCanonicalRel(rel); err != nil {
		return "", err
	}

	cur := realRoot
	for _, seg := range strings.Split(rel, "/") {
		next := filepath.Join(cur, seg)
		info, err := os.Lstat(next)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				cur = next
				continue
			}
			return "", err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("symlink %q is not allowed inside workspace root", next)
		}
		cur = next
	}

	if !isWithinRoot(realRoot, cur) {
		return "", fmt.Errorf("path %q escapes workspace root", rel)
	}
	return cur, nil
}

func mkdirAllConfined(realRoot, rel string) error {
	if rel == "." || rel == "" {
		return nil
	}
	if err := validateCanonicalRel(rel); err != nil {
		return err
	}

	cur := realRoot
	for _, seg := range strings.Split(rel, "/") {
		next := filepath.Join(cur, seg)
		info, err := os.Lstat(next)
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("symlink %q is not allowed inside workspace root", next)
			}
			if !info.IsDir() {
				return fmt.Errorf("path %q exists and is not a directory", next)
			}
			cur = next
			continue
		}
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := os.Mkdir(next, dirPerm); err != nil {
			return err
		}
		cur = next
	}

	resolved, err := filepath.EvalSymlinks(cur)
	if err != nil {
		return err
	}
	if !isWithinRoot(realRoot, resolved) {
		return fmt.Errorf("directory %q escapes workspace root", rel)
	}
	return nil
}

func writeFileAtomicConfined(realRoot, rel string, data []byte) error {
	dst, err := verifySafeRelPath(realRoot, rel)
	if err != nil {
		return err
	}
	parentRel := path.Dir(rel)
	if err := mkdirAllConfined(realRoot, parentRel); err != nil {
		return err
	}

	parentDir := filepath.Dir(dst)
	resolvedParent, err := filepath.EvalSymlinks(parentDir)
	if err != nil {
		return err
	}
	if !isWithinRoot(realRoot, resolvedParent) {
		return fmt.Errorf("parent directory for %q escapes workspace root", rel)
	}

	tmp, err := os.CreateTemp(resolvedParent, ".seed-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	//nolint:gosec // G302: Slice M1 seed contract (#7) requires 0644 permissions on materialized files.
	if err := tmp.Chmod(filePerm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}

	if _, err := verifySafeRelPath(realRoot, rel); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, filepath.Join(resolvedParent, filepath.Base(dst))); err != nil {
		return err
	}
	committed = true
	return nil
}

func isWithinRoot(realRoot, candidate string) bool {
	rel, err := filepath.Rel(realRoot, candidate)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}
