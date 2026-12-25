package seed

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	assetsRoot        = "assets"
	companyDirName    = "company"
	projectsDirName   = "projects"
	productManualFile = "product-manual.md"
	dirPerm           = 0o750
	filePerm          = 0o644
)

//go:embed all:assets
var assetsFS embed.FS

// EnsureInitialized materializes embedded seed files into dataDir when company/product-manual.md is absent.
func EnsureInitialized(dataDir string) (bool, error) {
	root, err := cleanDataDir(dataDir)
	if err != nil {
		return false, err
	}

	manualPath := filepath.Join(root, companyDirName, productManualFile)
	info, err := os.Stat(manualPath)
	if err == nil {
		if info.IsDir() {
			return false, fmt.Errorf("seed marker %q is a directory", manualPath)
		}
		return false, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("stat seed marker: %w", err)
	}

	if err := materialize(root); err != nil {
		return false, err
	}
	return true, nil
}

// Reset removes company/ and projects/ under dataDir and re-materializes the factory seed assets.
func Reset(dataDir string) error {
	root, err := cleanDataDir(dataDir)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(root, dirPerm); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}

	for _, name := range []string{companyDirName, projectsDirName} {
		target := filepath.Join(root, name)
		if err := os.RemoveAll(target); err != nil {
			return fmt.Errorf("remove %s: %w", name, err)
		}
	}

	return materialize(root)
}

func cleanDataDir(dataDir string) (string, error) {
	if strings.TrimSpace(dataDir) == "" {
		return "", errors.New("dataDir must not be empty")
	}
	return filepath.Clean(dataDir), nil
}

func materialize(root string) error {
	if err := os.MkdirAll(root, dirPerm); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(root, projectsDirName), dirPerm); err != nil {
		return fmt.Errorf("create projects dir: %w", err)
	}

	sub, err := fs.Sub(assetsFS, assetsRoot)
	if err != nil {
		return fmt.Errorf("open embedded assets: %w", err)
	}

	return fs.WalkDir(sub, ".", func(rel string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if rel == "." {
			return nil
		}

		dst := filepath.Join(root, filepath.FromSlash(rel))
		if d.IsDir() {
			if err := os.MkdirAll(dst, dirPerm); err != nil {
				return fmt.Errorf("create seed dir %s: %w", rel, err)
			}
			return nil
		}

		if err := os.MkdirAll(filepath.Dir(dst), dirPerm); err != nil {
			return fmt.Errorf("create parent dir for %s: %w", rel, err)
		}

		data, err := fs.ReadFile(sub, rel)
		if err != nil {
			return fmt.Errorf("read embedded file %s: %w", rel, err)
		}

		if err := os.WriteFile(dst, data, filePerm); err != nil {
			return fmt.Errorf("write seed file %s: %w", rel, err)
		}
		return nil
	})
}
