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
}

// Load loads the configuration from flags and environment variables.
// Priority: Flag > Env > Default
func Load() *AppConfig {
	// 1. Defaults
	defaultDir := "."
	defaultInterval := 500 * time.Millisecond
	defaultJSON := false
	defaultDebug := false

	// 2. Check Environment Variables (Values become defaults for flags)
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

	// 3. Define Flags (overriding defaults derived from Env)
	dirFlag := flag.String("dir", defaultDir, "Directory to monitor")
	intervalFlag := flag.Duration("interval", defaultInterval, "Polling interval")
	jsonFlag := flag.Bool("json", defaultJSON, "Output logs in JSON format")
	debugFlag := flag.Bool("debug", defaultDebug, "Enable debug logs")

	// 4. Parse Flags
	flag.Parse()

	return &AppConfig{
		Dir:        *dirFlag,
		Interval:   *intervalFlag,
		JSONOutput: *jsonFlag,
		Debug:      *debugFlag,
	}
}
