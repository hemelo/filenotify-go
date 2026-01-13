package uploader

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/hemelo/filenotify/internal/store"
)

// TestSecurity_Symlink verifies that the worker refuses to upload symlinks.
func TestSecurity_Symlink(t *testing.T) {
	// Symlinks on Windows require special privileges. Skip if creation fails.
	tmpDir := t.TempDir()

	targetFile := filepath.Join(tmpDir, "target.txt")
	if err := os.WriteFile(targetFile, []byte("secret data"), 0600); err != nil {
		t.Fatal(err)
	}

	symlinkPath := filepath.Join(tmpDir, "link.txt")
	if err := os.Symlink(targetFile, symlinkPath); err != nil {
		t.Skipf("Skipping symlink test: %v", err)
	}

	// Setup Uploader
	q := &MockQueue{tasks: []store.UploadTask{}} // Empty initially

	// Create mock with fail expectations
	// We expect NO upload
	mockS3 := &MockPutObjectAPIClient{Fail: false}

	u := newTestUploader(q, mockS3)
	u.baseDir = tmpDir

	// Manually inject the task (MockQueue doesn't persist, so we put it in)
	q.tasks = []store.UploadTask{
		{ID: 1, FilePath: symlinkPath, Attempts: 0},
	}

	// Run Worker
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go u.worker(ctx, 0)
	time.Sleep(200 * time.Millisecond)

	// Verify Results
	// 1. S3 Upload should NOT be called
	if mockS3.PutObjectCallCount > 0 {
		t.Errorf("Security Violation: Symlink was uploaded! Calls: %d", mockS3.PutObjectCallCount)
	}

	// 2. Task should be marked FAILED (Permanent)
	// Expect MarkFailed called with MaxRetry=0
	if len(q.failCalls) != 1 {
		t.Fatalf("Expected 1 failure call, got %d", len(q.failCalls))
	}
	if q.failCalls[0].MaxRetry != 0 {
		t.Errorf("Expected Fatal Failure (MaxRetry=0), got %d", q.failCalls[0].MaxRetry)
	}
}

// TestEdge_Permission verifies handling of unreadable files.
func TestEdge_Permission(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Skipping Permission test on Windows (chmod 000 does not prevent read)")
	}

	tmpDir := t.TempDir()
	secretFile := filepath.Join(tmpDir, "secret.txt")
	if err := os.WriteFile(secretFile, []byte("root data"), 0600); err != nil {
		t.Fatal(err)
	}

	// Make unreadable
	if err := os.Chmod(secretFile, 0000); err != nil {
		t.Fatal(err)
	}
	// Attempt cleanup of permission later
	defer func() { _ = os.Chmod(secretFile, 0600) }()

	q := &MockQueue{
		tasks: []store.UploadTask{
			{ID: 2, FilePath: secretFile, Attempts: 0},
		},
	}
	mockS3 := &MockPutObjectAPIClient{Fail: false}

	u := newTestUploader(q, mockS3)
	u.baseDir = tmpDir

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go u.worker(ctx, 0)
	time.Sleep(200 * time.Millisecond)

	// Verify
	// S3 Upload should fail (or not be called if os.Open fails first)
	// u.Upload calls os.Open. If that fails, it returns error.
	// Worker handles error. Checks if os.ErrPermission.

	if mockS3.PutObjectCallCount > 0 {
		t.Error("File should not be uploaded if unreadable")
	}

	if len(q.failCalls) != 1 {
		t.Fatalf("Expected 1 failure call, got %d", len(q.failCalls))
	}
	// Should be Fatal
	if q.failCalls[0].MaxRetry != 0 {
		t.Errorf("Expected Fatal Failure for Permission Error, got %d", q.failCalls[0].MaxRetry)
	}
}
