package uploader

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hemelo/filenotify/internal/store"
)

// TestChaos_Slowloris verifies that the uploader respects context timeouts
// when the server is unresponsive (Latency).
func TestChaos_Slowloris(t *testing.T) {
	// Set dummy credentials to prevent "missing credentials" errors/timeouts
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	t.Setenv("AWS_REGION", "us-east-1")
	// 1. Start a slow server
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * time.Second) // Sleep longer than client timeout
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	// 2. Setup Uploader with this endpoint
	q := &MockQueue{
		tasks: []store.UploadTask{},
	}
	cfg := S3Config{
		Bucket:      "test-bucket",
		Region:      "us-east-1",
		Endpoint:    ts.URL,
		BaseDir:     ".",
		WorkerCount: 1,
	}

	// We use real NewS3Uploader to get real S3 client behavior (not mocks)
	// This will use the httptest URL as endpoint.
	u, err := NewS3Uploader(context.Background(), cfg, q)
	if err != nil {
		t.Fatalf("Failed to create uploader: %v", err)
	}

	// Ensure file exists for upload
	testFile := "slowloris.txt"
	if err := os.WriteFile(testFile, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Remove(testFile) }()

	// 3. Call Upload with short timeout
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	err = u.Upload(ctx, testFile)

	// 4. Assert Timeout Error
	if err == nil {
		t.Fatal("Expected timeout error, got success")
	}

	// Check if error relates to context deadline
	// S3 SDK usually wraps it.
	if !errors.Is(err, context.DeadlineExceeded) && !errors.Is(context.Cause(ctx), context.DeadlineExceeded) {
		// Sometimes errors.Is(err, context.DeadlineExceeded) works directly.
		// If not, checked string.
		t.Logf("Got error: %v", err)
		if ctx.Err() != context.DeadlineExceeded {
			t.Errorf("Expected context.DeadlineExceeded, got %v", ctx.Err())
		}
	}
}

// TestChaos_Intermittent503 verifies that the system eventually succeeds
// even if the server returns 503s initially.
func TestChaos_Intermittent503(t *testing.T) {
	// Set dummy credentials
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	t.Setenv("AWS_REGION", "us-east-1")
	var attempts int32

	// 1. Start a flaky server
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count := atomic.AddInt32(&attempts, 1)

		// Fail the first 3 times with 503 (matches assertions expecting > 3 attempts)
		if count <= 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("Service Unavailable"))
			return
		}

		// Then succeed
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	// 2. Setup Uploader
	// Queue has 1 task with Attempts=0
	q := &MockQueue{
		tasks: []store.UploadTask{
			{ID: 1, FilePath: "flaky.txt", Attempts: 0},
		},
		AutoRequeue: true,
	}

	cfg := S3Config{
		Bucket:      "test-bucket",
		Region:      "us-east-1",
		Endpoint:    ts.URL,
		BaseDir:     ".",
		WorkerCount: 1,
	}

	u, err := NewS3Uploader(context.Background(), cfg, q)
	if err != nil {
		t.Fatalf("Failed to create uploader: %v", err)
	}

	// Ensure file exists
	testFile := "flaky.txt"
	if err := os.WriteFile(testFile, []byte("persistent data"), 0600); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Remove(testFile) }()

	// 3. Run Worker
	// The AWS SDK v2 has built-in retries (default 3).
	// If our specific config doesn't disable them, the SDK might handle all 3 failures internally
	// and invoke the handler 4 times within a single u.Upload call!
	// That counts as success for us.
	// If SDK gives up, error returns to worker, and worker loop retries.

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go u.worker(ctx, 0)

	// Wait for success
	// Poll MockQueue for completion
	success := false
	for i := 0; i < 60; i++ { // Wait up to 6 seconds (100ms * 60)
		time.Sleep(100 * time.Millisecond)
		if len(q.completeCalls) == 1 {
			success = true
			break
		}
	}

	if !success {
		t.Fatalf("Worker failed to complete task after chaos. Attempts made: %d", atomic.LoadInt32(&attempts))
	}

	// Verify we actually hit the server multiple times
	count := atomic.LoadInt32(&attempts)
	if count < 4 {
		t.Errorf("Expected at least 4 attempts (3 fails + 1 success), got %d", count)
	}
}
