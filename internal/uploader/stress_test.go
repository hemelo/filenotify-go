package uploader

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/hemelo/filenotify/internal/store"
)

// StressQueue is a thread-safe queue for stress testing
type StressQueue struct {
	mu       sync.Mutex
	tasks    []store.UploadTask
	finished int
}

func (q *StressQueue) Enqueue(path string) error { return nil }

func (q *StressQueue) GetNextBatch(limit int) ([]store.UploadTask, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if len(q.tasks) == 0 {
		return nil, nil
	}

	if limit > len(q.tasks) {
		limit = len(q.tasks)
	}

	batch := make([]store.UploadTask, limit)
	copy(batch, q.tasks[:limit])
	q.tasks = q.tasks[limit:]

	return batch, nil
}

func (q *StressQueue) MarkComplete(id int64) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.finished++
	return nil
}

func (q *StressQueue) MarkFailed(id int64, maxRetries int) error {
	// In stress test we don't expect failures unless FD limit hit
	return nil
}

func (q *StressQueue) FinishedCount() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.finished
}

func TestResource_Stress_FD(t *testing.T) {
	tmpDir := t.TempDir()
	fileCount := 1000

	// 1. Generate many files
	var tasks []store.UploadTask
	for i := 0; i < fileCount; i++ {
		name := filepath.Join(tmpDir, fmt.Sprintf("stress_%d.txt", i))
		if err := os.WriteFile(name, []byte("data"), 0600); err != nil {
			t.Fatal(err)
		}
		tasks = append(tasks, store.UploadTask{
			ID:       int64(i),
			FilePath: name,
			Attempts: 0,
		})
	}

	// 2. Setup Uploader
	q := &StressQueue{
		tasks: tasks,
	}

	// Create mock s3 client
	mockS3 := &MockPutObjectAPIClient{Fail: false}

	// Helper from uploader_test.go
	uTest := newTestUploader(q, mockS3)
	uTest.workerCount = 50 // High concurrency
	uTest.baseDir = tmpDir

	// 3. Run
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	uTest.Start(ctx)

	// Wait for completion
	done := make(chan bool)
	go func() {
		for {
			if q.FinishedCount() >= fileCount {
				done <- true
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()

	select {
	case <-done:
		// Success
	case <-time.After(10 * time.Second):
		t.Fatalf("Timeout processing %d files. Finished: %d", fileCount, q.FinishedCount())
	}
}
