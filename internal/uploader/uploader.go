package uploader

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/feature/s3/manager"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// Uploader defines the interface for uploading files.
type Uploader interface {
	Upload(ctx context.Context, filePath string) error
}

// S3Uploader implements Uploader for AWS S3.
// Safe for concurrent use by multiple goroutines.
type S3Uploader struct {
	client      *s3.Client
	uploader    *manager.Uploader
	bucket      string
	baseDir     string // Used to calculate relative path for S3 Key
	queue       chan string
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
func NewS3Uploader(ctx context.Context, cfg S3Config) (*S3Uploader, error) {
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
		queue:       make(chan string, 100),
		workerCount: cfg.WorkerCount,
	}, nil
}

// Upload uploads a single file to S3 using streaming.
func (u *S3Uploader) Upload(ctx context.Context, filePath string) error {
	file, err := os.Open(filePath)
	if err != nil {
		return fmt.Errorf("failed to open file %s: %w", filePath, err)
	}
	defer file.Close()

	// Calculate Relative Path for S3 Key
	relPath, err := filepath.Rel(u.baseDir, filePath)
	if err != nil {
		// Fallback to filename if rel fails
		relPath = filepath.Base(filePath)
	}
	// Normalize path separators to slashes for S3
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
- Fixed Size: Configured via WorkerCount (e.g., 5) to prevent resource exhaustion (goroutines, file descriptors, network bandwidth) and strictly control the blast radius on the upstream service (S3).
- Backpressure: Implemented via a buffered channel (queue). If the queue is full (e.g. consumers are slower than producers), new items are dropped (At-most-once strategy) to prevent blocking the file watcher loop.
*/
// Start initializes the worker pool to process upload jobs.
func (u *S3Uploader) Start(ctx context.Context) {
	for i := 0; i < u.workerCount; i++ {
		go u.worker(ctx, i)
	}
}

// worker consumes jobs from the queue.
func (u *S3Uploader) worker(ctx context.Context, id int) {
	slog.Debug("S3 Worker started", slog.Int("worker_id", id))
	for {
		select {
		case <-ctx.Done():
			return
		case filePath := <-u.queue:
			err := u.Upload(ctx, filePath)
			if err != nil {
				slog.Error("Failed to upload file",
					slog.Int("worker_id", id),
					slog.String("file", filePath),
					slog.String("error", err.Error()))
				// Here we could implement retry logic if not using SDK's internal retryer
				// The SDK already has default retry logic for network errors.
			} else {
				slog.Info("File uploaded successfully",
					slog.String("file", filePath))
			}
		}
	}
}

// Enqueue adds a file to the upload queue.
// It is non-blocking and drops the file if the queue is full.
func (u *S3Uploader) Enqueue(filePath string) {
	select {
	case u.queue <- filePath:
		// success
	default:
		slog.Warn("Upload queue full, dropping file", slog.String("file", filePath))
	}
}
