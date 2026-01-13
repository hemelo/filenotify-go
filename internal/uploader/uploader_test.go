package uploader

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/feature/s3/manager"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/hemelo/filenotify/internal/store"
	"go.uber.org/goleak"
)

// MockQueue implements JobQueue for testing
type MockQueue struct {
	tasks        []store.UploadTask
	enqueueCalls int
	failCalls    []struct {
		ID       int64
		MaxRetry int
	}
	completeCalls []int64
	// New field for Idempotency Test
	failMarkCompleteFirst bool
	// New field for Chaos Test
	AutoRequeue bool
}

func (m *MockQueue) Enqueue(path string) error {
	m.enqueueCalls++
	return nil
}

func (m *MockQueue) GetNextBatch(limit int) ([]store.UploadTask, error) {
	if len(m.tasks) == 0 {
		return nil, nil
	}
	if limit > len(m.tasks) {
		limit = len(m.tasks)
	}
	batch := m.tasks[:limit]
	m.tasks = m.tasks[limit:]
	return batch, nil
}

func (m *MockQueue) MarkComplete(id int64) error {
	if m.failMarkCompleteFirst {
		m.failMarkCompleteFirst = false // Reset so next time it succeeds
		return errors.New("simulated db error on complete")
	}
	m.completeCalls = append(m.completeCalls, id)
	return nil
}

func (m *MockQueue) MarkFailed(id int64, maxRetries int) error {
	m.failCalls = append(m.failCalls, struct {
		ID       int64
		MaxRetry int
	}{id, maxRetries})

	// Simulate DB: If failed, it should be available again for GetNextBatch?
	// But `worker` loop fetches batch.
	// For Intermittent failure test, we NEED the worker to pick it up again.
	// We'll append a new task to m.tasks representing this retry.
	// But only if maxRetries > 0 (not fatal)
	// And we need to find the original task attributes (path).
	// Since MockQueue is simple, we'll hardcode a "Retry Task" or just assume the test setup needs it.
	// Better: The test setup for Intermittent503 uses this queue.
	// Let's add a generic "Retry" capability.

	if maxRetries > 0 {
		// Just put a placeholder task back or rely on test specific logic?
		// To be correct, we should look up the task.
		// Let's iterate tasks? No they are popped.
		// We can't look it up easily unless we tracked it.
		// Hack for testing: The caller (test) should have put enough items OR we enable "AutoRequeue".

		// Let's add a field `AutoRequeue bool` to MockQueue
		if m.AutoRequeue {
			// Create a task with higher attempts
			// We don't have the Path here easily without storage.
			// Let's assume the ID matches and we can use a dummy path or "flaky.txt" since that's what we test.
			// Ideally we fetch from a map.
			m.tasks = append(m.tasks, store.UploadTask{
				ID:       id,
				FilePath: "flaky.txt", // Hardcoded for this test context, or make it dynamic?
				Attempts: 1,           // Just enough to trigger backoff
			})
		}
	}

	return nil
}

// MockS3Client implements the necessary interface for manager.NewUploader
type MockS3Client struct {
	// Embed to satisfy interface, implementing only needed methods
	*s3.Client
	FailUpload bool
}

// UploadPart needed? No, manager uses PutObject for small files or specialized calls.
// Using a mock that satisfies the PutObjectAPIClient interface.

// MockPutObjectAPIClient implements the necessary interface for manager.NewUploader
type MockPutObjectAPIClient struct {
	Fail               bool
	ErrMsg             string
	PutObjectCallCount int
}

func (m *MockPutObjectAPIClient) PutObject(ctx context.Context, params *s3.PutObjectInput, optFns ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	m.PutObjectCallCount++
	if m.Fail {
		msg := "simulated s3 error"
		if m.ErrMsg != "" {
			msg = m.ErrMsg
		}
		return nil, errors.New(msg)
	}
	return &s3.PutObjectOutput{}, nil
}

func TestWorker_Idempotency_DoubleUpload(t *testing.T) {
	// Scenario:
	// 1. Worker picks up task.
	// 2. Uploads to S3 (Success).
	// 3. Tries to MarkComplete (Fail).
	// 4. Worker loop continues... Next tick.
	// 5. Worker picks up task AGAIN (Queue should give it back if it wasn't completed? MockQueue logic needs to support this re-giving or we manually push it back?)
	//    Wait, MockQueue.GetNextBatch pops items. If MarkComplete fails, the item is technically "lost" in our simple MockQueue unless we explicitly put it back or redundant tasks are in queue.
	//    Real SQLite Store behavior: If MarkComplete fails, the task stays with status PENDING/PROCESSING (timeout logic usually resets it, or we just fetch it again if query logic allows).
	//    For this test, let's configure MockQueue to return the task TWICE.

	task := store.UploadTask{ID: 10, FilePath: "double_upload.txt", Attempts: 0}

	// MockQueue logic update: GetNextBatch pops. So we need to provide the task twice in the list?
	// Or better, let's just put 2 copies of the task in the queue to simulate "Persistence Layer gave it to us again".
	// Because the worker logic is: Fetch -> Process -> Mark. If Mark fails, it loops. Next fetch gets next batch.

	q := &MockQueue{
		tasks:                 []store.UploadTask{task, task}, // Task appears twice (simulating refetch after failure)
		failMarkCompleteFirst: true,
	}

	// Create file
	f, _ := os.Create("double_upload.txt")
	_ = f.Close()
	defer func() { _ = os.Remove("double_upload.txt") }()

	mockS3 := &MockPutObjectAPIClient{Fail: false}
	u := newTestUploader(q, mockS3)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go u.worker(ctx, 0)

	// Wait enough for 2 loops (200ms tick * 3 = 600ms+)
	time.Sleep(600 * time.Millisecond)

	// Assertions

	// 1. S3 Upload should be called TWICE
	if mockS3.PutObjectCallCount != 2 {
		t.Errorf("Expected 2 S3 uploads (overwrite), got %d", mockS3.PutObjectCallCount)
	}

	// 2. MarkComplete should eventually succeed (once)
	if len(q.completeCalls) != 1 {
		t.Errorf("Expected 1 successful completion, got %d", len(q.completeCalls))
	}

	if q.completeCalls[0] != 10 {
		t.Errorf("Expected task 10 to be completed, got %d", q.completeCalls[0])
	}
}

func (m *MockPutObjectAPIClient) UploadPart(ctx context.Context, params *s3.UploadPartInput, optFns ...func(*s3.Options)) (*s3.UploadPartOutput, error) {
	return &s3.UploadPartOutput{}, nil
}

func (m *MockPutObjectAPIClient) CreateMultipartUpload(ctx context.Context, params *s3.CreateMultipartUploadInput, optFns ...func(*s3.Options)) (*s3.CreateMultipartUploadOutput, error) {
	return &s3.CreateMultipartUploadOutput{}, nil
}

func (m *MockPutObjectAPIClient) CompleteMultipartUpload(ctx context.Context, params *s3.CompleteMultipartUploadInput, optFns ...func(*s3.Options)) (*s3.CompleteMultipartUploadOutput, error) {
	return &s3.CompleteMultipartUploadOutput{}, nil
}

func (m *MockPutObjectAPIClient) AbortMultipartUpload(ctx context.Context, params *s3.AbortMultipartUploadInput, optFns ...func(*s3.Options)) (*s3.AbortMultipartUploadOutput, error) {
	return &s3.AbortMultipartUploadOutput{}, nil
}

// Helper to create uploader with mocks
func newTestUploader(q JobQueue, s3Client manager.UploadAPIClient) *S3Uploader {
	return &S3Uploader{
		uploader:    manager.NewUploader(s3Client),
		bucket:      "test-bucket",
		baseDir:     "/tmp",
		queue:       q,
		workerCount: 1,
	}
}

func TestWorker_Backoff(t *testing.T) {
	// Logic:
	// 1. Queue has 1 task with Attempts=2.
	// 2. Worker should sleep 200 * 2^2 = 800ms.
	// 3. We can't easily measure sleep inside the function without modifying it to use a clock interface.
	//    But we can verify it doesn't crash and processes it.
	//    Since we modified the code to strictly check Attempts > 0, we trust the logic if the integration works.
	//    Here we just verify it processes the task.

	q := &MockQueue{
		tasks: []store.UploadTask{
			{ID: 1, FilePath: "test_file.txt", Attempts: 2},
		},
	}

	// We need a real file to exist for Upload to not fail with IsNotExist immediately
	f, _ := os.Create("test_file.txt")
	_ = f.Close()
	defer func() { _ = os.Remove("test_file.txt") }()

	mockS3 := &MockPutObjectAPIClient{Fail: false}
	u := newTestUploader(q, mockS3)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Run worker for a bit
	// Start in goroutine
	go u.worker(ctx, 0)

	// Sleep > backoff (800ms) + tick (200ms)
	time.Sleep(1200 * time.Millisecond)

	if len(q.completeCalls) != 1 {
		t.Errorf("Expected 1 completion, got %d", len(q.completeCalls))
	}
}

func TestWorker_PermanentFail_FileNotFound(t *testing.T) {
	q := &MockQueue{
		tasks: []store.UploadTask{
			{ID: 2, FilePath: "non_existent_file.txt", Attempts: 0},
		},
	}

	mockS3 := &MockPutObjectAPIClient{Fail: false}
	u := newTestUploader(q, mockS3)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go u.worker(ctx, 0)
	time.Sleep(300 * time.Millisecond) // Wait for tick

	if len(q.failCalls) != 1 {
		t.Fatalf("Expected 1 fail call, got %d", len(q.failCalls))
	}

	// Check that MaxRetries was 0 (indicating permanent failure force)
	if q.failCalls[0].MaxRetry != 0 {
		t.Errorf("Expected MaxRetry=0 for permanent fail, got %d", q.failCalls[0].MaxRetry)
	}
}

func TestWorker_FatalError_403(t *testing.T) {
	q := &MockQueue{
		tasks: []store.UploadTask{
			{ID: 3, FilePath: "forbidden.txt", Attempts: 0},
		},
	}
	// Create file so os.Open succeeds
	f, _ := os.Create("forbidden.txt")
	_ = f.Close()
	defer func() { _ = os.Remove("forbidden.txt") }()

	// Mock S3 returning 403
	mockS3 := &MockPutObjectAPIClient{Fail: true, ErrMsg: "403 Forbidden"}
	u := newTestUploader(q, mockS3)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go u.worker(ctx, 0)
	time.Sleep(300 * time.Millisecond)

	if len(q.failCalls) != 1 {
		t.Fatalf("Expected 1 fail call, got %d", len(q.failCalls))
	}

	// Should be fatal (MaxRetry 0)
	if q.failCalls[0].MaxRetry != 0 {
		t.Errorf("Expected MaxRetry=0 (Fast Fail) for 403, got %d", q.failCalls[0].MaxRetry)
	}
}

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}
