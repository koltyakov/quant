package scan

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/koltyakov/quant/internal/logx"
	ignore "github.com/sabhiram/go-gitignore"
)

// Result describes a discovered file and its last modification time.
type Result struct {
	Path       string
	ModifiedAt time.Time
}

// Visitor is called for each file discovered during a scan.
type Visitor func(Result) error

// Scan walks the directory tree, respecting .gitignore files at every level
// and skipping hidden directories.
func Scan(dir string, gi *ignore.GitIgnore) ([]Result, error) {
	var results []Result
	err := Walk(dir, gi, func(result Result) error {
		results = append(results, result)
		return nil
	})
	return results, err
}

// Walk streams file results to visit without materializing the full result set.
// It respects .gitignore files at every level and skips hidden directories.
func Walk(dir string, gi *ignore.GitIgnore, visit Visitor) error {
	if _, err := os.Stat(dir); err != nil {
		return fmt.Errorf("walking %s: %w", dir, err)
	}

	matcher := NewGitIgnoreMatcher(dir, gi)

	return filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			logx.Warn("skipping unreadable path", "path", path, "err", err)
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		if !d.IsDir() && !d.Type().IsRegular() {
			return nil
		}

		if d.IsDir() {
			if path == dir {
				return nil
			}
			if IsHiddenName(d.Name()) {
				return filepath.SkipDir
			}
			if matcher.Matches(path) {
				return filepath.SkipDir
			}
			matcher.Load(path)
			return nil
		}

		if matcher.Matches(path) {
			return nil
		}

		info, err := d.Info()
		if err != nil {
			logx.Warn("skipping path with unreadable metadata", "path", path, "err", err)
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}

		return visit(Result{
			Path:       path,
			ModifiedAt: info.ModTime(),
		})
	})
}

var errNotRegular = errors.New("not a regular file")

// OpenRegular rejects special files before open, then verifies the opened file
// is still the one we inspected.
func OpenRegular(path string) (*os.File, os.FileInfo, error) {
	before, err := os.Lstat(path)
	if err != nil {
		return nil, nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("%w: %s", errNotRegular, path)
	}
	// #nosec G304 -- callers select local paths under the watch root.
	f, err := os.OpenFile(path, os.O_RDONLY|regularOpenFlags, 0)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	if !info.Mode().IsRegular() || !os.SameFile(before, info) {
		_ = f.Close()
		return nil, nil, fmt.Errorf("file changed while opening: %s", path)
	}
	return f, info, nil
}

func FileHash(path string) (string, error) {
	f, _, err := OpenRegular(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}

	// Sum into a stack array and hex-encode directly; fmt.Sprintf("%x", ...)
	// costs an extra allocation and a reflection-based format pass per file.
	var sum [sha256.Size]byte
	return hex.EncodeToString(h.Sum(sum[:0])), nil
}
