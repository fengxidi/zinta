// Package artifacts collects the regular files produced by a business task.
package artifacts

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
)

// MaxFiles bounds one task's deliverable manifest so a runaway output directory
// cannot make a runner end frame or project requirement unbounded.
const MaxFiles = 1000

// Scan returns sorted, slash-separated paths of regular files below root.
// Symlinks are never followed and are not included in the result.
func Scan(root string) ([]string, error) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, fmt.Errorf("artifacts: output directory %q: %w", root, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("artifacts: output directory %q is not a directory", root)
	}
	files := make([]string, 0, 16)
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == root {
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		if len(files) >= MaxFiles {
			return fmt.Errorf("artifacts: output directory contains more than %d files", MaxFiles)
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}
