// Package config loads service configuration from environment variables.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// MinPollInterval is a hard floor. The FAA list endpoint is unauthenticated and
// we have no business hammering it; anything shorter is clamped up with a warning.
const MinPollInterval = 5 * time.Minute

// FilterMode selects how candidate TFRs are narrowed down.
type FilterMode string

const (
	// FilterFrontRange is the geometry-based check against REGION_GEOJSON_PATH.
	FilterFrontRange FilterMode = "front_range"
	// FilterState is the simpler fallback: the list entry's state field == "CO".
	FilterState FilterMode = "state"
)

// Config is the fully resolved service configuration.
type Config struct {
	TelegramBotToken  string
	TelegramChannelID string

	TemporalHostPort  string
	TemporalNamespace string
	TemporalTaskQueue string

	PollInterval time.Duration

	FilterMode        FilterMode
	RegionGeoJSONPath string
	RegionBufferNM    float64
	// RegionLabel is the area name shown in message headlines, e.g.
	// "New TFR — Front Range". It must describe what the filter actually
	// selects: state mode admits TFRs from anywhere in Colorado, so claiming
	// "Front Range" there would misdescribe where the restriction is.
	RegionLabel string

	DryRun   bool
	LogLevel string
}

// Load reads configuration from the environment, applying defaults. It returns
// the config plus any non-fatal warnings (e.g. a poll interval that was clamped).
func Load() (*Config, []string, error) {
	var warnings []string

	c := &Config{
		TelegramBotToken:  os.Getenv("TELEGRAM_BOT_TOKEN"),
		TelegramChannelID: os.Getenv("TELEGRAM_CHANNEL_ID"),
		TemporalHostPort:  envOr("TEMPORAL_HOSTPORT", "localhost:7233"),
		TemporalNamespace: envOr("TEMPORAL_NAMESPACE", "default"),
		TemporalTaskQueue: envOr("TEMPORAL_TASK_QUEUE", "tfr-notifier"),
		RegionGeoJSONPath: envOr("REGION_GEOJSON_PATH", "configs/front_range.geojson"),
		LogLevel:          envOr("LOG_LEVEL", "info"),
	}

	var err error
	if c.DryRun, err = envBool("DRY_RUN", false); err != nil {
		return nil, warnings, err
	}

	if c.PollInterval, err = envDuration("POLL_INTERVAL", MinPollInterval); err != nil {
		return nil, warnings, err
	}
	if c.PollInterval < MinPollInterval {
		warnings = append(warnings, fmt.Sprintf(
			"POLL_INTERVAL %s is below the %s floor; clamping to %s",
			c.PollInterval, MinPollInterval, MinPollInterval))
		c.PollInterval = MinPollInterval
	}

	switch mode := FilterMode(strings.ToLower(envOr("FILTER_MODE", string(FilterFrontRange)))); mode {
	case FilterFrontRange, FilterState:
		c.FilterMode = mode
	default:
		return nil, warnings, fmt.Errorf("FILTER_MODE must be %q or %q, got %q",
			FilterFrontRange, FilterState, mode)
	}

	if c.RegionBufferNM, err = envFloat("REGION_BUFFER_NM", 0); err != nil {
		return nil, warnings, err
	}
	if c.RegionBufferNM < 0 {
		return nil, warnings, fmt.Errorf("REGION_BUFFER_NM must be >= 0, got %v", c.RegionBufferNM)
	}

	// Default the headline label to whatever the active filter actually covers.
	defaultLabel := "Front Range"
	if c.FilterMode == FilterState {
		defaultLabel = "Colorado"
	}
	c.RegionLabel = envOr("REGION_LABEL", defaultLabel)

	return c, warnings, nil
}

// RequireTelegram checks the credentials needed to actually post.
//
// This is deliberately separate from Load: not every binary posts. The
// scheduler-setup command only talks to Temporal, and demanding a bot token
// before it will create a schedule would be a pointless obstacle. The worker
// calls this; the scheduler does not.
func (c *Config) RequireTelegram() error {
	if c.DryRun {
		return nil
	}
	if c.TelegramBotToken == "" {
		return fmt.Errorf("TELEGRAM_BOT_TOKEN is required unless DRY_RUN=true")
	}
	if c.TelegramChannelID == "" {
		return fmt.Errorf("TELEGRAM_CHANNEL_ID is required unless DRY_RUN=true")
	}
	return nil
}

func envOr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func envBool(key string, def bool) (bool, error) {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def, nil
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return false, fmt.Errorf("%s: %w", key, err)
	}
	return b, nil
}

func envFloat(key string, def float64) (float64, error) {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def, nil
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", key, err)
	}
	return f, nil
}

func envDuration(key string, def time.Duration) (time.Duration, error) {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", key, err)
	}
	return d, nil
}
