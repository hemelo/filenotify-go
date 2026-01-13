package filter

import (
	"bufio"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// IgnoreList holds the compiled regexes for file ignoring.
type IgnoreList struct {
	patterns        []*regexp.Regexp
	root            string
	HasCustomConfig bool
}

// NewIgnoreList creates a new IgnoreList by reading .monitorignore from the root.
// If the file does not exist, it loads default patterns.
func NewIgnoreList(root string) (*IgnoreList, error) {
	il := &IgnoreList{
		root: root,
	}

	configPath := filepath.Join(root, ".monitorignore")

	// Check if file exists
	if _, err := os.Stat(configPath); os.IsNotExist(err) {
		il.loadDefaults()
		return il, nil
	} else if err != nil {
		// If other error (permission, etc), log and load defaults safest?
		// Or return error? The prompt says "Se o arquivo não existir...", implies defaults on missing.
		// Robustness: Let's log warning and load defaults if we can't read it.
		slog.Warn("Could not stat .monitorignore, using defaults", slog.String("error", err.Error()))
		il.loadDefaults()
		return il, nil
	}

	il.HasCustomConfig = true
	err := il.load(configPath)
	return il, err
}

// loadDefaults sets hardcoded patterns.
func (il *IgnoreList) loadDefaults() {
	// Defaults: .git/, .DS_Store, Desktop.ini
	// We use regex that matches these specifically.
	// Note: We match against relative paths usually.
	defaultPatterns := []string{
		`^\.git.*`,        // .git folder or file at root/subpath (if rel path)
		`.*\.DS_Store$`,   // Mac metadata
		`.*Desktop\.ini$`, // Windows metadata
	}

	for _, p := range defaultPatterns {
		il.addPattern(p)
	}
	slog.Info("Loaded default ignore patterns")
}

// load reads the file and compiles patterns.
func (il *IgnoreList) load(path string) error {
	file, err := os.Open(filepath.Clean(path))
	if err != nil {
		slog.Warn("Failed to open .monitorignore, using defaults", slog.String("error", err.Error()))
		il.loadDefaults()
		return nil // Not returning error to allow app to start with defaults
	}
	defer func() {
		if err := file.Close(); err != nil {
			slog.Error("failed to close file", "error", err)
		}
	}()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())

		// Ignore empty lines and comments
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		il.addPattern(line)
	}

	if err := scanner.Err(); err != nil {
		slog.Error("Error reading .monitorignore", slog.String("error", err.Error()))
		return err
	}

	slog.Info("Loaded ignore patterns from .monitorignore", slog.Int("count", len(il.patterns)))
	return nil
}

// addPattern compiles and appends a regex.
func (il *IgnoreList) addPattern(pattern string) {
	// Performance: MustCompile panics, but here we want robustness.
	// Since user input (file) can be invalid regex, we should use Compile and log error instead of crashing.
	re, err := regexp.Compile(pattern)
	if err != nil {
		slog.Warn("Skipping invalid regex in .monitorignore", slog.String("pattern", pattern), slog.String("error", err.Error()))
		return
	}
	il.patterns = append(il.patterns, re)
}

// ShouldIgnore checks if the given path matches any of the ignore patterns.
// It calculates the relative path from the root before checking.
func (il *IgnoreList) ShouldIgnore(absPath string) bool {
	// Optimization check: If patterns is empty, nothing to ignore (unless defaults always present)
	if len(il.patterns) == 0 {
		return false
	}

	relPath, err := filepath.Rel(il.root, absPath)
	if err != nil {
		// Fallback: Check against basename if rel fails? Or just log?
		// If we can't determine relation, safest might be NOT to ignore, or log warning.
		// For robustness, let's try to match against the full path if Rel fails (unlikely if proper root)
		// Or just return false.
		return false
	}

	// Normalize path separators to forward slashes for regex consistency (optional but good for cross-platform regex)
	// especially if users use `/` in regex (like `node_modules/.*`)
	// Windows returns backslashes.
	relPath = filepath.ToSlash(relPath)

	for _, re := range il.patterns {
		if re.MatchString(relPath) {
			return true
		}
	}
	return false
}
