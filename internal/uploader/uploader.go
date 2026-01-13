package uploader

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/feature/s3/manager"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/hemelo/filenotify/internal/store"
)

// JobQueue defines the interface for the persistent task queue.
// This allows testing S3Uploader without a real SQLite database.
type JobQueue interface {
	Enqueue(path string) error
	GetNextBatch(limit int) ([]store.UploadTask, error)
	MarkComplete(id int64) error
	MarkFailed(id int64, maxRetries int) error
}

// S3Uploader implements Uploader for AWS S3.
// Safe for concurrent use by multiple goroutines.
type S3Uploader struct {
	client      *s3.Client
	uploader    *manager.Uploader
	bucket      string
	baseDir     string // Used to calculate relative path for S3 Key
	queue       JobQueue
	workerCount int
}

// S3Config holds configuration for the S3Uploader.
type S3Config struct {
	Bucket      string
	Region      string
	Endpoint    string // Optional: for MinIO/LocalStack
	BaseDir     string // Directory being monitored
	WorkerCount int    // Number of concurrent uploads
}

// NewS3Uploader initializes a new S3Uploader.
func NewS3Uploader(ctx context.Context, cfg S3Config, q JobQueue) (*S3Uploader, error) {
	awsCfg, err := config.LoadDefaultConfig(ctx,
		config.WithRegion(cfg.Region),
	)
	if err != nil {
		return nil, fmt.Errorf("unable to load SDK config: %w", err)
	}

	// Configure Custom Endpoint if provided (e.g. MinIO)
	if cfg.Endpoint != "" {
		awsCfg.BaseEndpoint = aws.String(cfg.Endpoint)
		// For MinIO/Local implementations, we might need to force path style
		// But in v2 this is often handled by the resolver or specific valid options.
		// We'll keep it simple for now as requested.
	}

	client := s3.NewFromConfig(awsCfg, func(o *s3.Options) {
		if cfg.Endpoint != "" {
			o.UsePathStyle = true // Often needed for MinIO
		}
	})

	managerUploader := manager.NewUploader(client)

	return &S3Uploader{
		client:      client,
		uploader:    managerUploader,
		bucket:      cfg.Bucket,
		baseDir:     cfg.BaseDir,
		queue:       q,
		workerCount: cfg.WorkerCount,
	}, nil
}

// Upload uploads a single file to S3 using streaming.
func (u *S3Uploader) Upload(ctx context.Context, filePath string) error {
	// Security Check: Symlinks are forbidden
	info, err := os.Lstat(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("failed to stat file: %w", err)
		}
		// Other stat errors might be transient or permission
		return fmt.Errorf("failed to stat file: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("security: file is a symlink")
	}

	file, err := os.Open(filepath.Clean(filePath))
	if err != nil {
		return fmt.Errorf("failed to open file %s: %w", filePath, err)
	}
	defer func() {
		if err := file.Close(); err != nil {
			slog.Error("failed to close file", "error", err)
		}
	}()

	relPath, err := filepath.Rel(u.baseDir, filePath)
	if err != nil {
		// Fallback to filename if rel fails
		relPath = filepath.Base(filePath)
	}

	key := filepath.ToSlash(relPath)

	slog.Debug("Uploading file to S3",
		slog.String("bucket", u.bucket),
		slog.String("key", key),
		slog.String("path", filePath))

	_, err = u.uploader.Upload(ctx, &s3.PutObjectInput{
		Bucket: aws.String(u.bucket),
		Key:    aws.String(key),
		Body:   file,
	})

	if err != nil {
		return fmt.Errorf("failed to upload to s3: %w", err)
	}

	return nil
}

/*
Concurrency Model:
We use a fixed-size Worker Pool pattern to limit the number of concurrent S3 uploads.
- Fixed Size: Configured via WorkerCount.
- Persistence: Queue is backed by SQLite via `store.GetNextBatch`.
- Retries: Failures are tracked in DB.
*/
// Start initializes the worker pool to process upload jobs.
func (u *S3Uploader) Start(ctx context.Context) {
	for i := 0; i < u.workerCount; i++ {
		go u.worker(ctx, i)
	}
}

// worker consumes jobs from the persistent store.
func (u *S3Uploader) worker(ctx context.Context, id int) {
	slog.Debug("S3 Worker started", slog.Int("worker_id", id))
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:

			tasks, err := u.queue.GetNextBatch(1) // Fetch 1 task per worker per tick
			if err != nil {
				slog.Error("Failed to fetch pending tasks", slog.String("error", err.Error()))
				continue
			}

			if len(tasks) == 0 {
				continue // No work
			}

			task := tasks[0]

			// Exponential Backoff for retries
			// If we just fetched it, and it has attempts > 0, it means it failed previously.
			// Since our DB doesn't track "NextRetryTime", we sleep here to prevent tight loops.
			if task.Attempts > 0 {
				// 200ms base, max 30s
				// 1 -> 400ms, 2 -> 800ms, 3 -> 1.6s, 4 -> 3.2s, 5 -> 6.4s
				backoff := time.Duration(200*(1<<task.Attempts)) * time.Millisecond
				if backoff > 30*time.Second {
					backoff = 30 * time.Second
				}
				slog.Debug("Retrying task with backoff",
					slog.Int64("id", task.ID),
					slog.Int("attempts", task.Attempts),
					slog.Duration("backoff", backoff))

				select {
				case <-time.After(backoff):
				case <-ctx.Done():
					return
				}
			}

			err = u.Upload(ctx, task.FilePath)
			if err != nil {
				slog.Error("Failed to upload file",
					slog.Int("worker_id", id),
					slog.String("file", task.FilePath),
					slog.String("error", err.Error()))

				// Check if error is permanent (File Not Found)
				isPermanent := false
				if errors.Is(err, os.ErrNotExist) {
					isPermanent = true
					slog.Error("File does not exist, marking permanently failed", slog.String("file", task.FilePath))
				} else if errors.Is(err, os.ErrPermission) {
					isPermanent = true
					slog.Error("Permission denied, marking permanently failed", slog.String("file", task.FilePath))
				} else if strings.Contains(err.Error(), "security: file is a symlink") {
					isPermanent = true
					slog.Error("Symlink detected (Security), marking permanently failed", slog.String("file", task.FilePath))
				} else if strings.Contains(err.Error(), "Forbidden") || strings.Contains(err.Error(), "Access Denied") || strings.Contains(err.Error(), "403") {
					isPermanent = true
					slog.Error("S3 Access Denied (Fatal), marking permanently failed", slog.String("file", task.FilePath), slog.String("error", err.Error()))
				}

				if isPermanent {
					if dbErr := u.queue.MarkFailed(task.ID, 0); dbErr != nil { // 0 max retries force fails it
						slog.Error("Failed to update task status", slog.String("error", dbErr.Error()))
					}
					continue
				}

				if dbErr := u.queue.MarkFailed(task.ID, 5); dbErr != nil {
					slog.Error("Failed to update task status", slog.String("error", dbErr.Error()))
				}
			} else {

				if dbErr := u.queue.MarkComplete(task.ID); dbErr != nil {
					slog.Error("Failed to mark task complete", slog.String("error", dbErr.Error()))
				}
				slog.Info("File uploaded successfully",
					slog.String("file", task.FilePath))
			}
		}
	}
}

// Enqueue adds a file to the persistent upload queue.
func (u *S3Uploader) Enqueue(filePath string) {
	if err := u.queue.Enqueue(filePath); err != nil {
		slog.Error("Failed to enqueue file", slog.String("file", filePath), slog.String("error", err.Error()))
	} else {
		slog.Debug("Enqueued file for upload", slog.String("file", filePath))
	}
}
