package notifier

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/hemelo/filenotify/internal/watcher"
)

// RedactURL removes sensitive information (query params, user/pass) from a URL.
func RedactURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "invalid-url"
	}

	if u.RawQuery != "" {
		u.RawQuery = "redacted"
	}

	if u.User != nil {
		u.User = url.UserPassword("redacted", "redacted")
	}
	return u.String()
}

// Notifier defines the interface for sending notifications.
type Notifier interface {
	Send(event watcher.Event) error
	Start(ctx context.Context)
}

// WebhookNotifier implements the Notifier interface for HTTP webhooks.
type WebhookNotifier struct {
	url        string
	client     *http.Client
	queue      chan watcher.Event
	bufferSize int
}

// WebhookPayload represents the JSON payload sent to the webhook.
type WebhookPayload struct {
	Event     string    `json:"event_type"`
	FilePath  string    `json:"filepath"`
	Timestamp time.Time `json:"timestamp"`
	Host      string    `json:"host_machine"`
}

// NewWebhookNotifier creates a new WebhookNotifier.
// bufferSize determines how many events can be queued before dropping occurs.
func NewWebhookNotifier(url string, bufferSize int) *WebhookNotifier {
	return &WebhookNotifier{
		url: url,
		client: &http.Client{
			Timeout: 5 * time.Second,
		},
		queue:      make(chan watcher.Event, bufferSize),
		bufferSize: bufferSize,
	}
}

// Send queues an event to be sent asynchronously.
// It is non-blocking. If the queue is full, the event is dropped.
func (n *WebhookNotifier) Send(event watcher.Event) error {
	select {
	case n.queue <- event:
		return nil
	default:
		slog.Error("Webhook queue full, dropping event",
			slog.String("file", event.FilePath),
			slog.String("event", string(event.Type)))
		return fmt.Errorf("queue full")
	}
}

// Start begins the worker that processes the event queue.
func (n *WebhookNotifier) Start(ctx context.Context) {
	go n.worker(ctx)
}

func (n *WebhookNotifier) worker(ctx context.Context) {
	hostname, _ := os.Hostname()

	for {
		select {
		case <-ctx.Done():
			slog.Info("Webhook worker stopping")
			return
		case event := <-n.queue:
			n.sendHTTP(ctx, event, hostname)
		}
	}
}

func (n *WebhookNotifier) sendHTTP(ctx context.Context, event watcher.Event, hostname string) {
	payload := WebhookPayload{
		Event:     string(event.Type),
		FilePath:  event.FilePath,
		Timestamp: event.Time,
		Host:      hostname,
	}

	data, err := json.Marshal(payload)
	if err != nil {
		slog.Error("Failed to marshal webhook payload", slog.String("error", err.Error()))
		return
	}

	req, err := http.NewRequestWithContext(ctx, "POST", n.url, bytes.NewBuffer(data))
	if err != nil {
		slog.Error("Failed to create webhook request", slog.String("error", err.Error()))
		return
	}
	req.Header.Set("Content-Type", "application/json")

	start := time.Now()
	resp, err := n.client.Do(req)
	latency := time.Since(start)

	if err != nil {
		slog.Error("Webhook request failed",
			slog.String("url", RedactURL(n.url)),
			slog.String("error", err.Error()),
			slog.Duration("latency", latency))
		return
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			slog.Error("failed to close response body", "error", err)
		}
	}()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		slog.Info("Webhook sent successfully",
			slog.String("url", RedactURL(n.url)),
			slog.Int("status", resp.StatusCode),
			slog.Duration("latency", latency))
	} else {
		slog.Error("Webhook returned error status",
			slog.String("url", RedactURL(n.url)),
			slog.Int("status", resp.StatusCode),
			slog.Duration("latency", latency))
	}
}
