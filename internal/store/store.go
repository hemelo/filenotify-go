package store

import (
	"database/sql"
	"fmt"
	"log/slog"
	"time"

	_ "modernc.org/sqlite" // Pure Go SQLite driver
)

// TaskStatus defines the status of an upload task.
type TaskStatus string

const (
	StatusPending    TaskStatus = "PENDING"
	StatusProcessing TaskStatus = "PROCESSING"
	StatusFailed     TaskStatus = "FAILED"
	StatusDone       TaskStatus = "DONE"
)

// UploadTask represents a row in the uploads table.
type UploadTask struct {
	ID        int64
	FilePath  string
	Status    TaskStatus
	Attempts  int
	CreatedAt time.Time
}

// Store manages the persistent queue using SQLite.
type Store struct {
	db *sql.DB
}

// NewStore initializes the SQLite database and creates the schema.
func NewStore(dbPath string) (*Store, error) {
	// Set busy_timeout to avoid "database is locked" errors
	dsn := fmt.Sprintf("%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)", dbPath)

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("failed to open sqlite db: %w", err)
	}

	// Limit to 1 connection to avoid "database is locked" during high concurrency
	// even with WAL, this is safer for simple queue usage.
	db.SetMaxOpenConns(1)

	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("failed to ping db: %w", err)
	}

	s := &Store{db: db}
	if err := s.initSchema(); err != nil {
		if closeErr := db.Close(); closeErr != nil {
			slog.Error("failed to close db", "error", closeErr)
		}
		return nil, err
	}

	return s, nil
}

// initSchema creates the uploads table if it doesn't exist.
func (s *Store) initSchema() error {
	query := `
	CREATE TABLE IF NOT EXISTS uploads (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		filepath TEXT NOT NULL,
		status TEXT NOT NULL,
		attempts INTEGER DEFAULT 0,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP
	);
	CREATE INDEX IF NOT EXISTS idx_status ON uploads(status);
	`
	_, err := s.db.Exec(query)
	if err != nil {
		return fmt.Errorf("failed to create schema: %w", err)
	}
	return nil
}

// Close closes the database connection.
func (s *Store) Close() error {
	return s.db.Close()
}

// Enqueue adds a file to the upload queue.
func (s *Store) Enqueue(filePath string) error {
	query := `INSERT INTO uploads (filepath, status, attempts) VALUES (?, ?, ?)`
	_, err := s.db.Exec(query, filePath, StatusPending, 0)
	if err != nil {
		return fmt.Errorf("failed to enqueue file %s: %w", filePath, err)
	}
	slog.Debug("Enqueued file for upload", slog.String("file", filePath))
	return nil
}

// GetPending fetches a batch of pending tasks and marks them as PROCESSING.
// This is done in a transaction to ensure atomic reservation.
func (s *Store) GetNextBatch(limit int) ([]UploadTask, error) {
	// Use IMMEDIATE transaction to prevent busy errors during upgrade
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() {
		if err := tx.Rollback(); err != nil && err != sql.ErrTxDone {
			slog.Error("failed to rollback transaction", "error", err)
		}
	}()

	// 1. Select items that are PENDING
	rows, err := tx.Query(`
		SELECT id, filepath, status, attempts, created_at 
		FROM uploads 
		WHERE status = ? 
		ORDER BY created_at ASC 
		LIMIT ?`, StatusPending, limit)

	if err != nil {
		return nil, err
	}
	defer func() {
		if err := rows.Close(); err != nil {
			slog.Error("failed to close rows", "error", err)
		}
	}()

	var tasks []UploadTask
	var ids []int64

	for rows.Next() {
		var t UploadTask
		if err := rows.Scan(&t.ID, &t.FilePath, &t.Status, &t.Attempts, &t.CreatedAt); err != nil {
			if closeErr := rows.Close(); closeErr != nil {
				slog.Error("failed to close rows", "error", closeErr)
			}
			return nil, err
		}
		tasks = append(tasks, t)
		ids = append(ids, t.ID)
	}
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("failed to close rows: %w", err)
	}

	if len(tasks) == 0 {
		return nil, nil // No work
	}

	// 2. Mark them as PROCESSING
	// Constructing IN clause
	stmtStr := "UPDATE uploads SET status = ? WHERE id IN ("
	args := []interface{}{StatusProcessing}
	for i, id := range ids {
		if i > 0 {
			stmtStr += ","
		}
		stmtStr += "?"
		args = append(args, id)

		// Update in-memory task status to reflect the change
		tasks[i].Status = StatusProcessing
	}
	stmtStr += ")"

	if _, err := tx.Exec(stmtStr, args...); err != nil {
		return nil, fmt.Errorf("failed to mark tasks as processing: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	return tasks, nil
}

// MarkComplete marks a task as DONE.
func (s *Store) MarkComplete(id int64) error {
	_, err := s.db.Exec(`UPDATE uploads SET status = ? WHERE id = ?`, StatusDone, id)
	return err
}

// MarkFailed increments attempts. If attempts > max, mark FAILED. Else reset to PENDING for retry.
func (s *Store) MarkFailed(id int64, maxRetries int) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() {
		if err := tx.Rollback(); err != nil && err != sql.ErrTxDone {
			slog.Error("failed to rollback transaction", "error", err)
		}
	}()

	var attempts int
	err = tx.QueryRow("SELECT attempts FROM uploads WHERE id = ?", id).Scan(&attempts)
	if err != nil {
		return err
	}

	attempts++
	newStatus := StatusPending
	if attempts >= maxRetries {
		newStatus = StatusFailed
		slog.Error("Task permanently failed after retries", slog.Int64("id", id))
	}

	_, err = tx.Exec(`UPDATE uploads SET attempts = ?, status = ? WHERE id = ?`, attempts, newStatus, id)
	if err != nil {
		return err
	}

	return tx.Commit()
}
