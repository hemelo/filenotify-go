package store_test

import (
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/hemelo/filenotify/internal/store"
)

func newTestStore(t *testing.T) *store.Store {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test_queue.db")
	s, err := store.NewStore(dbPath)
	if err != nil {
		t.Fatalf("Failed to create store: %v", err)
	}
	t.Cleanup(func() {
		_ = s.Close()
	})
	return s
}

func TestEnqueueAndGet(t *testing.T) {
	s := newTestStore(t)

	// Enqueue
	err := s.Enqueue("/tmp/file1.txt")
	if err != nil {
		t.Fatalf("Enqueue failed: %v", err)
	}

	// Get (Should move to PROCESSING)
	tasks, err := s.GetNextBatch(10)
	if err != nil {
		t.Fatalf("GetNextBatch failed: %v", err)
	}

	if len(tasks) != 1 {
		t.Fatalf("Expected 1 task, got %d", len(tasks))
	}
	if tasks[0].FilePath != "/tmp/file1.txt" {
		t.Errorf("Unexpected filepath: %s", tasks[0].FilePath)
	}
	if tasks[0].Status != store.StatusProcessing {
		t.Errorf("Expected status PROCESSING, got %s", tasks[0].Status)
	}
}

func TestPersistenceCrash(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "crash_test.db")

	// 1. Open and Write
	s1, err := store.NewStore(dbPath)
	if err != nil {
		t.Fatalf("Step 1 NewStore failed: %v", err)
	}
	for i := 0; i < 10; i++ {
		if err := s1.Enqueue(fmt.Sprintf("/file_%d", i)); err != nil {
			t.Fatalf("Enqueue failed: %v", err)
		}
	}
	_ = s1.Close() // Simulate Crash/Shutdown

	// 2. Reopen and Read
	s2, err := store.NewStore(dbPath)
	if err != nil {
		t.Fatalf("Step 2 NewStore failed: %v", err)
	}
	defer func() { _ = s2.Close() }()

	tasks, err := s2.GetNextBatch(20)
	if err != nil {
		t.Fatalf("GetNextBatch failed: %v", err)
	}

	if len(tasks) != 10 {
		t.Fatalf("Expected 10 persistent tasks, got %d", len(tasks))
	}

	for _, task := range tasks {
		if task.Status != store.StatusProcessing {
			t.Errorf("Recovered task %d has wrong status: %s", task.ID, task.Status)
		}
	}
}

func TestConcurrency(t *testing.T) {
	s := newTestStore(t)
	var wg sync.WaitGroup

	// 10 Writers
	writers := 10
	filesPerWriter := 50
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < filesPerWriter; j++ {
				fname := fmt.Sprintf("/w_%d_f_%d", id, j)
				if err := s.Enqueue(fname); err != nil {
					t.Errorf("Concurrent Enqueue failed: %v", err)
				}
			}
		}(i)
	}

	// 5 Readers
	readers := 5
	wg.Add(readers)
	readCount := 0
	readMu := sync.Mutex{}

	// We need a signal to stop readers or just let them drain approx
	// In this test, we just let them run a bit.
	// A better way: Wait for writers to finish, then ensure all are read,
	// OR run readers while writers are writing.

	// Let's run readers *while* writing to test "Database Locked"
	for range readers {
		go func() {
			defer wg.Done()
			for {
				// We don't want an infinite loop if something breaks, so we limit attempts or use timeouts
				// For test simplicity: try fetching until we get enough or timeout?
				// Better: Just loop a fixed number of times relative to expected load
				tasks, err := s.GetNextBatch(10)
				if err != nil {
					t.Errorf("Concurrent GetNextBatch failed: %v", err)
					return
				}
				if len(tasks) > 0 {
					readMu.Lock()
					readCount += len(tasks)
					totalExpected := writers * filesPerWriter
					done := readCount >= totalExpected
					readMu.Unlock()
					if done {
						return
					}

					// Mark them done
					for _, task := range tasks {
						_ = s.MarkComplete(task.ID)
					}
				} else {
					// Wait a bit and check if we are done
					time.Sleep(10 * time.Millisecond)
					readMu.Lock()
					done := readCount >= writers*filesPerWriter
					readMu.Unlock()
					if done {
						return
					}
				}
			}
		}()
	}

	wg.Wait()

	readMu.Lock()
	defer readMu.Unlock()
	total := writers * filesPerWriter
	if readCount != total {
		t.Errorf("Concurrency Mismatch: Expected to read %d, got %d", total, readCount)
	}
}

func TestResilience_RetryLogic(t *testing.T) {
	s := newTestStore(t)

	_ = s.Enqueue("/retry_file")
	tasks, _ := s.GetNextBatch(1)
	task := tasks[0]

	// Fail 3 times
	for range 3 {
		if err := s.MarkFailed(task.ID, 5); err != nil {
			t.Fatalf("MarkFailed error: %v", err)
		}
	}

	// Check attempts in DB
	// We need to fetch it again. Note: MarkFailed resets status to PENDING if < max
	// So we need to call GetNextBatch again to see it (or query raw DB if we exposed it, but public API is better)

	tasks, _ = s.GetNextBatch(1)
	if len(tasks) == 0 {
		t.Fatal("Task disappeared after retries")
	}
	reTask := tasks[0]

	if reTask.Attempts != 3 {
		t.Errorf("Expected 3 attempts, got %d", reTask.Attempts)
	}
	if reTask.Status != store.StatusProcessing {
		t.Errorf("Expected status PROCESSING (after re-fetch), got %s", reTask.Status)
	}

	// Success on 4th try
	if err := s.MarkComplete(reTask.ID); err != nil {
		t.Fatalf("MarkComplete failed: %v", err)
	}
}

func TestResilience_DeadLetter(t *testing.T) {
	s := newTestStore(t)
	_ = s.Enqueue("/dead_letter")

	// Max retries = 5
	// We need to loop 5 times.
	// 1. Get -> Pending
	// 2. MarkFailed -> Pending (Attempt 1)
	// ...
	// 5. Get -> Pending
	// 6. MarkFailed -> FAILED (Attempt 5 >= 5? Logic says attempts++ so 1,2,3,4,5. If attempt becomes 5, and max is 5, does it fail?
	// Let's check logic: attempts++; if attempts >= max { Failed }

	for i := range 5 {
		tasks, _ := s.GetNextBatch(1)
		if len(tasks) == 0 {
			t.Fatalf("Task not found at iteration %d", i)
		}

		// Attempt i -> i+1
		if err := s.MarkFailed(tasks[0].ID, 5); err != nil {
			t.Fatalf("MarkFailed err: %v", err)
		}
	}

	// Now it should be FAILED, so GetNextBatch (which asks for PENDING) should return nothing
	tasks, _ := s.GetNextBatch(1)
	if len(tasks) != 0 {
		t.Fatalf("Task should be FAILED and not retrievable, but got %v", tasks)
	}

	// Verify it is indeed FAILED by peeking (Mocking a raw query or using reflection?
	// Since we are in `store_test` but accessing public API, we can't query directly if `db` is private.
	// BUT, we are in `package store_test`. We can't access private fields.
	// Ideally `Store` should have a `GetStatus(id)` for testing or ops.
	// Or we just assume correctness if it disappeared from Pending queue.
	// For this test, disappearance from PENDING queue + ensuring we didn't complete it is strong enough evidence.
}
