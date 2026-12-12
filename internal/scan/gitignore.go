package scan

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	ignore "github.com/sabhiram/go-gitignore"
)

// GitIgnoreCache keeps one compiled ruleset per directory. Concurrent indexing
// jobs reread the rules at publication, but only compile changed contents.
type GitIgnoreCache struct {
	rules sync.Map // directory -> cachedIgnore
}

type cachedIgnore struct {
	text    string
	matcher *ignore.GitIgnore
}

// LoadGitIgnore loads the root .gitignore file if it exists.
func LoadGitIgnore(dir string) (*ignore.GitIgnore, error) {
	return loadGitIgnore(dir, nil)
}

func loadGitIgnore(dir string, cache *GitIgnoreCache) (*ignore.GitIgnore, error) {
	f, _, err := OpenRegular(filepath.Join(dir, ".gitignore"))
	if os.IsNotExist(err) || errors.Is(err, errNotRegular) {
		if cache != nil {
			cache.rules.Delete(dir)
		}
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	if cache != nil {
		if entry, ok := cache.rules.Load(dir); ok {
			cached := entry.(cachedIgnore)
			if cached.text == string(data) {
				return cached.matcher, nil
			}
		}
	}
	text := string(data)
	matcher := ignore.CompileIgnoreLines(strings.Split(text, "\n")...)
	if cache != nil {
		cache.rules.Store(dir, cachedIgnore{text, matcher})
	}
	return matcher, nil
}

// Matches checks the current root and nested rules for a single file.
func (c *GitIgnoreCache) Matches(root, path string) (bool, error) {
	return matchesAnyGitIgnore(root, path, func(dir string) (*ignore.GitIgnore, error) {
		return loadGitIgnore(dir, c)
	})
}

// Walking, watching and individual jobs all apply each directory's rules
// relative to that directory, from the root down to the file's parent.
func matchesAnyGitIgnore(root, path string, lookup func(string) (*ignore.GitIgnore, error)) (bool, error) {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." {
		return false, err
	}
	if !filepath.IsLocal(rel) {
		return true, nil
	}
	for dir := root; ; {
		gi, err := lookup(dir)
		if err != nil {
			return false, err
		}
		if gi != nil && gi.MatchesPath(rel) {
			return true, nil
		}
		part, rest, nested := strings.Cut(rel, string(filepath.Separator))
		if !nested {
			return false, nil
		}
		dir, rel = filepath.Join(dir, part), rest
	}
}

// GitIgnoreMatcher applies the root .gitignore plus any nested .gitignore files
// discovered while walking or watching the tree.
type GitIgnoreMatcher struct {
	rootDir  string
	matchers map[string]*ignore.GitIgnore
}

func NewGitIgnoreMatcher(rootDir string, root *ignore.GitIgnore) *GitIgnoreMatcher {
	matchers := make(map[string]*ignore.GitIgnore)
	if root != nil {
		matchers[rootDir] = root
	}

	return &GitIgnoreMatcher{
		rootDir:  rootDir,
		matchers: matchers,
	}
}

func (m *GitIgnoreMatcher) Load(dir string) {
	m.Reload(dir)
}

func (m *GitIgnoreMatcher) Reload(dir string) {
	if matcher, err := LoadGitIgnore(dir); err == nil && matcher != nil {
		m.matchers[dir] = matcher
	} else {
		delete(m.matchers, dir)
	}
}

func (m *GitIgnoreMatcher) Remove(dir string) {
	for path := range m.matchers {
		if path == dir || strings.HasPrefix(path, dir+string(filepath.Separator)) {
			delete(m.matchers, path)
		}
	}
}

func (m *GitIgnoreMatcher) Matches(path string) bool {
	matched, _ := matchesAnyGitIgnore(m.rootDir, path, func(dir string) (*ignore.GitIgnore, error) {
		return m.matchers[dir], nil
	})
	return matched
}

func IsHiddenName(name string) bool {
	return strings.HasPrefix(name, ".")
}
