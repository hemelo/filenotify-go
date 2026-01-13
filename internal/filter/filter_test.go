package filter

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIgnoreList_Defaults(t *testing.T) {
	// Create a temp dir that serves as root
	tmpDir := t.TempDir()

	// Initialize without .monitorignore file
	il, err := NewIgnoreList(tmpDir)
	if err != nil {
		t.Fatalf("Failed to create IgnoreList: %v", err)
	}

	tests := []struct {
		path   string
		expect bool
	}{
		{filepath.Join(tmpDir, ".git"), true},
		{filepath.Join(tmpDir, ".git", "config"), true},
		{filepath.Join(tmpDir, "file.txt"), false},
		{filepath.Join(tmpDir, ".DS_Store"), true},
		{filepath.Join(tmpDir, "sub", "Desktop.ini"), true},
	}

	for _, tt := range tests {
		got := il.ShouldIgnore(tt.path)
		if got != tt.expect {
			t.Errorf("ShouldIgnore(%q) = %v; want %v", tt.path, got, tt.expect)
		}
	}
}

func TestIgnoreList_Custom(t *testing.T) {
	tmpDir := t.TempDir()

	// Create .monitorignore
	content := `
# Comments should be ignored

# Ignore logs and tmp
.*\.tmp$
.*\.log$

# Ignore specific dir
node_modules/.*
`
	err := os.WriteFile(filepath.Join(tmpDir, ".monitorignore"), []byte(content), 0600)
	if err != nil {
		t.Fatal(err)
	}

	il, err := NewIgnoreList(tmpDir)
	if err != nil {
		t.Fatalf("Failed to create IgnoreList: %v", err)
	}

	tests := []struct {
		path   string
		expect bool
	}{
		{filepath.Join(tmpDir, "file.tmp"), true},
		{filepath.Join(tmpDir, "app.log"), true},
		{filepath.Join(tmpDir, "test.log.txt"), false}, // ends with .txt
		{filepath.Join(tmpDir, "node_modules", "package.json"), true},
		{filepath.Join(tmpDir, "src", "main.go"), false},
	}

	for _, tt := range tests {
		got := il.ShouldIgnore(tt.path)
		if got != tt.expect {
			t.Errorf("ShouldIgnore(%q) = %v; want %v", tt.path, got, tt.expect)
		}
	}
}

func TestIgnoreList_RegexConsistency(t *testing.T) {
	// Test edge cases like valid files starting with dots not in ignore list
	tmpDir := t.TempDir()
	content := `^\..*` // Explicitly ignore hidden files start
	_ = os.WriteFile(filepath.Join(tmpDir, ".monitorignore"), []byte(content), 0600)

	il, _ := NewIgnoreList(tmpDir)

	if !il.ShouldIgnore(filepath.Join(tmpDir, ".hidden")) {
		t.Error("Should ignore .hidden")
	}
	if il.ShouldIgnore(filepath.Join(tmpDir, "visible")) {
		t.Error("Should not ignore visible")
	}
}
