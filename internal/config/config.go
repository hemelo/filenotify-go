package config

import (
	"flag"
	"os"
	"time"
)

// AppConfig holds the application configuration.
type AppConfig struct {
	Dir        string
	Interval   time.Duration
	JSONOutput bool
	Debug      bool
	WebhookURL string

	// S3 Configuration
	S3Bucket   string
	S3Region   string
	S3Endpoint string

	// Task Runner Key
	ExecCommand string
}

// Load reads configuration from flags and environment variables.
// Priority: Flag > Env > Default
func Load() *AppConfig {
	defaultDir := "."
	defaultInterval := 500 * time.Millisecond
	defaultJSON := false
	defaultDebug := false
	defaultWebhookURL := ""

	defaultS3Bucket := ""
	defaultS3Region := "us-east-1"
	defaultS3Endpoint := ""

	defaultExecCommand := ""

	// Check Environment Variables (Values become defaults for flags)
	if envDir := os.Getenv("MONITOR_DIR"); envDir != "" {
		defaultDir = envDir
	}

	if envInterval := os.Getenv("MONITOR_INTERVAL"); envInterval != "" {
		if d, err := time.ParseDuration(envInterval); err == nil {
			defaultInterval = d
		}
	}

	if os.Getenv("MONITOR_JSON") == "true" {
		defaultJSON = true
	}

	if os.Getenv("MONITOR_DEBUG") == "true" {
		defaultDebug = true
	}

	if envWebhook := os.Getenv("WEBHOOK_URL"); envWebhook != "" {
		defaultWebhookURL = envWebhook
	}

	if envBucket := os.Getenv("S3_BUCKET"); envBucket != "" {
		defaultS3Bucket = envBucket
	}

	if envRegion := os.Getenv("S3_REGION"); envRegion != "" {
		defaultS3Region = envRegion
	}

	if envEndpoint := os.Getenv("S3_ENDPOINT"); envEndpoint != "" {
		defaultS3Endpoint = envEndpoint
	}

	if envExec := os.Getenv("MONITOR_EXEC"); envExec != "" {
		defaultExecCommand = envExec
	}

	dirFlag := flag.String("dir", defaultDir, "Directory to monitor")
	intervalFlag := flag.Duration("interval", defaultInterval, "Polling interval")
	jsonFlag := flag.Bool("json", defaultJSON, "Output logs in JSON format")
	debugFlag := flag.Bool("debug", defaultDebug, "Enable debug logs")
	webhookFlag := flag.String("webhook-url", defaultWebhookURL, "URL to send webhook notifications using HTTP POST")

	s3BucketFlag := flag.String("s3-bucket", defaultS3Bucket, "S3 Bucket name to upload files")
	s3RegionFlag := flag.String("s3-region", defaultS3Region, "AWS Region for S3")
	s3EndpointFlag := flag.String("s3-endpoint", defaultS3Endpoint, "Custom S3 Endpoint (e.g., for MinIO)")

	execFlag := flag.String("exec", defaultExecCommand, "Command to execute and restart on file change")

	flag.Parse()

	return &AppConfig{
		Dir:         *dirFlag,
		Interval:    *intervalFlag,
		JSONOutput:  *jsonFlag,
		Debug:       *debugFlag,
		WebhookURL:  *webhookFlag,
		S3Bucket:    *s3BucketFlag,
		S3Region:    *s3RegionFlag,
		S3Endpoint:  *s3EndpointFlag,
		ExecCommand: *execFlag,
	}
}
