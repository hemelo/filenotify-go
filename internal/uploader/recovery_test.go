package uploader

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hemelo/filenotify/internal/store"
	_ "modernc.org/sqlite" // Driver for verification
)

func TestRecovery_MissingFile_RealDB(t *testing.T) {
	// 1. Setup Temp Dir and DB
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "recovery.db")

	// Initialize Store (Real SQLite)
	st, err := store.NewStore(dbPath)
	if err != nil {
		t.Fatalf("Failed to create store: %v", err)
	}
	defer func() { _ = st.Close() }()

	// 2. Seed Data (Simulate "Crash" state)
	// We want to verify that when we start, we pick up PENDING items.
	// Since we are using the public Store, Enqueue adds them as PENDING.

	tasks := []struct {
		Path   string
		Create bool
		Type   string // "ok", "missing"
	}{
		{"file_A.txt", true, "ok"},
		{"file_B_missing.txt", false, "missing"},
		{"file_C.txt", true, "ok"},
	}

	// We need to keep track of IDs. But Enqueue doesn't return ID.
	// We can query them back or just trust order if serial.
	// Let's rely on querying the DB at the end by Path.

	for _, task := range tasks {
		absPath := filepath.Join(tmpDir, task.Path)
		if task.Create {
			if err := os.WriteFile(absPath, []byte("content"), 0600); err != nil {
				t.Fatalf("Failed to create file: %v", err)
			}
		}
		if err := st.Enqueue(absPath); err != nil {
			t.Fatalf("Failed to enqueue: %v", err)
		}
	}

	// 3. Initialize Uploader with this Store
	// Note: newTestUploader uses MockQueue, but we want to pass our Real Store.
	// We can't use newTestUploader directly if it forces MockQueue type...
	// Check uploader_test.go: func newTestUploader(q JobQueue, ...)
	// JobQueue is an interface. Store implements it. So we are good!

	mockS3 := &MockPutObjectAPIClient{Fail: false}

	// Manually construct S3Uploader to leverage the real store
	// (Or use newTestUploader which does exactly that)
	u := newTestUploader(st, mockS3)
	// Override baseDir to match our temp dir so relative paths work if logic uses them
	u.baseDir = tmpDir
	u.workerCount = 1

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// 4. Start Worker
	go u.Start(ctx)

	// 5. Wait for processing
	// How do we know when it's done?
	// We can poll the DB until all states are NOT PENDING/PROCESSING.

	verifyDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("Failed to open db for verification: %v", err)
	}
	defer func() { _ = verifyDB.Close() }()

	timeout := time.After(5 * time.Second)
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()

	done := false
	for !done {
		select {
		case <-timeout:
			t.Fatal("Timeout waiting for recovery processing")
		case <-ticker.C:
			var pendingCount int
			err := verifyDB.QueryRow("SELECT COUNT(*) FROM uploads WHERE status IN ('PENDING', 'PROCESSING')").Scan(&pendingCount)
			if err != nil {
				t.Logf("Error querying db: %v", err)
				continue
			}
			if pendingCount == 0 {
				done = true
			}
		}
	}

	// 6. Verification
	// Check statuses
	// A and C should be DONE
	// B should be FAILED (and not just failed but "Failed Fast" ideally, but at least FAILED)

	// We query the DB
	rows, err := verifyDB.Query("SELECT filepath, status, attempts FROM uploads")
	if err != nil {
		t.Fatalf("Final query failed: %v", err)
	}
	defer func() { _ = rows.Close() }()

	found := 0
	for rows.Next() {
		var path, status string
		var attempts int
		if err := rows.Scan(&path, &status, &attempts); err != nil {
			t.Fatal(err)
		}

		// Map back to our inputs
		baseName := filepath.Base(path)
		found++

		switch baseName {
		case "file_A.txt", "file_C.txt":
			if status != "DONE" {
				t.Errorf("File %s expected DONE, got %s", baseName, status)
			}
		case "file_B_missing.txt":
			// Should be FAILED
			// And crucially, should not have consumed many attempts if we implemented Fail Fast for Missing Files
			// Current implementation for IsNotExist: calls MarkFailed(id, 0)
			// So Status should be "FAILED" (if 0 max retries makes it fail immediately?)
			// Let's check logic: MarkFailed(attempts++... if attempts >= max { Status=FAILED })
			// If maxRetries passed is 0, then 1 >= 0 is true. So it should be FAILED.

			if status != "FAILED" {
				t.Errorf("File %s expected FAILED, got %s", baseName, status)
			}
			// Optional: Check attempts. Usually it would be 1 (tried once, failed fatal).
			if attempts > 1 {
				t.Logf("Warning: File %s took %d attempts to fail (expected 1 for fail-fast)", baseName, attempts)
			}
		}
	}

	if found != 3 {
		t.Errorf("Expected 3 records, found %d", found)
	}
}
