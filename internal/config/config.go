package config

import (
	"flag"
	"os"
	"time"
)

const strTrue = "true"

// AppConfig holds the application configuration.
type AppConfig struct {
	Dir        string
	Interval   time.Duration
	JSONOutput bool
	Debug      bool
	Headless   bool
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
func Load(args []string, getEnv func(string) string) (*AppConfig, error) {
	if getEnv == nil {
		getEnv = os.Getenv
	}

	fs := flag.NewFlagSet("filemonitor", flag.ContinueOnError)

	defaultDir := "."
	defaultInterval := 500 * time.Millisecond
	defaultJSON := false
	defaultDebug := false
	defaultHeadless := false
	defaultWebhookURL := ""
	defaultS3Bucket := ""
	defaultS3Region := "us-east-1"
	defaultS3Endpoint := ""
	defaultExecCommand := ""

	if envDir := getEnv("MONITOR_DIR"); envDir != "" {
		defaultDir = envDir
	}

	if envInterval := getEnv("MONITOR_INTERVAL"); envInterval != "" {
		if d, err := time.ParseDuration(envInterval); err == nil {
			defaultInterval = d
		}
	}

	if getEnv("MONITOR_JSON") == strTrue {
		defaultJSON = true
	}

	if getEnv("MONITOR_DEBUG") == strTrue {
		defaultDebug = true
	}

	if getEnv("MONITOR_HEADLESS") == strTrue {
		defaultHeadless = true
	}

	if envWebhook := getEnv("WEBHOOK_URL"); envWebhook != "" {
		defaultWebhookURL = envWebhook
	}

	if envBucket := getEnv("S3_BUCKET"); envBucket != "" {
		defaultS3Bucket = envBucket
	}

	if envRegion := getEnv("S3_REGION"); envRegion != "" {
		defaultS3Region = envRegion
	}

	if envEndpoint := getEnv("S3_ENDPOINT"); envEndpoint != "" {
		defaultS3Endpoint = envEndpoint
	}

	if envExec := getEnv("MONITOR_EXEC"); envExec != "" {
		defaultExecCommand = envExec
	}

	var (
		dir         = fs.String("dir", defaultDir, "Directory to monitor")
		interval    = fs.Duration("interval", defaultInterval, "Polling interval")
		jsonOutput  = fs.Bool("json", defaultJSON, "Output logs in JSON format")
		debug       = fs.Bool("debug", defaultDebug, "Enable debug logs")
		webhookURL  = fs.String("webhook-url", defaultWebhookURL, "URL to send webhook notifications using HTTP POST")
		s3Bucket    = fs.String("s3-bucket", defaultS3Bucket, "S3 Bucket name to upload files")
		s3Region    = fs.String("s3-region", defaultS3Region, "AWS Region for S3")
		s3Endpoint  = fs.String("s3-endpoint", defaultS3Endpoint, "Custom S3 Endpoint (e.g., for MinIO)")
		execCommand = fs.String("exec", defaultExecCommand, "Command to execute and restart on file change")
		headless    = fs.Bool("headless", defaultHeadless, "Run in headless mode (no TUI)")
	)

	if err := fs.Parse(args); err != nil {
		return nil, err
	}

	return &AppConfig{
		Dir:         *dir,
		Interval:    *interval,
		JSONOutput:  *jsonOutput,
		Debug:       *debug,
		WebhookURL:  *webhookURL,
		S3Bucket:    *s3Bucket,
		S3Region:    *s3Region,
		S3Endpoint:  *s3Endpoint,
		ExecCommand: *execCommand,
		Headless:    *headless,
	}, nil
}
