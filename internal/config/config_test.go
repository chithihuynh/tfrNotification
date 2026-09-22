package config

import (
	"testing"
	"time"
)

// setEnv sets the variables for one test and restores the environment after.
func setEnv(t *testing.T, kv map[string]string) {
	t.Helper()
	all := []string{
		"TELEGRAM_BOT_TOKEN", "TELEGRAM_CHANNEL_ID", "TEMPORAL_HOSTPORT",
		"TEMPORAL_NAMESPACE", "TEMPORAL_TASK_QUEUE", "POLL_INTERVAL",
		"FILTER_MODE", "REGION_GEOJSON_PATH", "REGION_BUFFER_NM", "REGION_LABEL",
		"DRY_RUN", "LOG_LEVEL",
	}
	for _, k := range all {
		t.Setenv(k, "")
	}
	for k, v := range kv {
		t.Setenv(k, v)
	}
}

func TestDefaults(t *testing.T) {
	setEnv(t, map[string]string{"DRY_RUN": "true"})

	cfg, warnings, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(warnings) != 0 {
		t.Errorf("unexpected warnings: %v", warnings)
	}

	if cfg.PollInterval != 5*time.Minute {
		t.Errorf("PollInterval = %v, want 5m", cfg.PollInterval)
	}
	if cfg.FilterMode != FilterFrontRange {
		t.Errorf("FilterMode = %v, want front_range", cfg.FilterMode)
	}
	if cfg.RegionBufferNM != 0 {
		t.Errorf("RegionBufferNM = %v, want 0", cfg.RegionBufferNM)
	}
	if cfg.TemporalHostPort != "localhost:7233" {
		t.Errorf("TemporalHostPort = %q", cfg.TemporalHostPort)
	}
	if cfg.TemporalNamespace != "default" {
		t.Errorf("TemporalNamespace = %q", cfg.TemporalNamespace)
	}
	if cfg.RegionGeoJSONPath != "configs/front_range.geojson" {
		t.Errorf("RegionGeoJSONPath = %q", cfg.RegionGeoJSONPath)
	}
}

// The poll interval floor protects the FAA's unauthenticated endpoint. It must
// be clamped rather than silently honoured.
func TestPollIntervalFloor(t *testing.T) {
	setEnv(t, map[string]string{"DRY_RUN": "true", "POLL_INTERVAL": "30s"})

	cfg, warnings, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.PollInterval != MinPollInterval {
		t.Errorf("PollInterval = %v, want it clamped to %v", cfg.PollInterval, MinPollInterval)
	}
	if len(warnings) == 0 {
		t.Error("clamping the poll interval should produce a warning")
	}
}

func TestPollIntervalAboveFloorIsKept(t *testing.T) {
	setEnv(t, map[string]string{"DRY_RUN": "true", "POLL_INTERVAL": "15m"})

	cfg, warnings, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.PollInterval != 15*time.Minute {
		t.Errorf("PollInterval = %v, want 15m", cfg.PollInterval)
	}
	if len(warnings) != 0 {
		t.Errorf("unexpected warnings: %v", warnings)
	}
}

func TestRequireTelegram(t *testing.T) {
	load := func(t *testing.T, env map[string]string) *Config {
		t.Helper()
		setEnv(t, env)
		cfg, _, err := Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		return cfg
	}

	if err := load(t, map[string]string{"DRY_RUN": "false"}).RequireTelegram(); err == nil {
		t.Error("want an error when posting is enabled but no token is set")
	}

	if err := load(t, map[string]string{
		"DRY_RUN": "false", "TELEGRAM_BOT_TOKEN": "tok",
	}).RequireTelegram(); err == nil {
		t.Error("want an error when the channel id is missing")
	}

	if err := load(t, map[string]string{
		"DRY_RUN": "false", "TELEGRAM_BOT_TOKEN": "tok", "TELEGRAM_CHANNEL_ID": "-100123",
	}).RequireTelegram(); err != nil {
		t.Errorf("a fully configured environment should pass: %v", err)
	}

	// Dry run needs no credentials at all, which is what makes it useful for
	// a first local run.
	if err := load(t, map[string]string{"DRY_RUN": "true"}).RequireTelegram(); err != nil {
		t.Errorf("dry run should not require Telegram credentials: %v", err)
	}
}

// Load itself must never demand Telegram credentials: scheduler-setup only
// talks to Temporal and has no business needing a bot token.
func TestLoadDoesNotRequireTelegram(t *testing.T) {
	setEnv(t, map[string]string{"DRY_RUN": "false"})
	if _, _, err := Load(); err != nil {
		t.Errorf("Load should succeed without Telegram credentials: %v", err)
	}
}

func TestFilterModeValidation(t *testing.T) {
	for _, mode := range []string{"front_range", "state", "FRONT_RANGE", "State"} {
		setEnv(t, map[string]string{"DRY_RUN": "true", "FILTER_MODE": mode})
		if _, _, err := Load(); err != nil {
			t.Errorf("FILTER_MODE=%q should be accepted: %v", mode, err)
		}
	}

	setEnv(t, map[string]string{"DRY_RUN": "true", "FILTER_MODE": "nonsense"})
	if _, _, err := Load(); err == nil {
		t.Error("want an error for an unrecognised FILTER_MODE")
	}
}

func TestRegionBufferValidation(t *testing.T) {
	setEnv(t, map[string]string{"DRY_RUN": "true", "REGION_BUFFER_NM": "5.5"})
	cfg, _, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.RegionBufferNM != 5.5 {
		t.Errorf("RegionBufferNM = %v, want 5.5", cfg.RegionBufferNM)
	}

	setEnv(t, map[string]string{"DRY_RUN": "true", "REGION_BUFFER_NM": "-1"})
	if _, _, err := Load(); err == nil {
		t.Error("want an error for a negative buffer")
	}

	setEnv(t, map[string]string{"DRY_RUN": "true", "REGION_BUFFER_NM": "abc"})
	if _, _, err := Load(); err == nil {
		t.Error("want an error for an unparseable buffer")
	}
}

// The headline label must describe what the filter actually selects. state mode
// admits TFRs from anywhere in Colorado, so it must not claim "Front Range".
func TestRegionLabelFollowsFilterMode(t *testing.T) {
	setEnv(t, map[string]string{"DRY_RUN": "true", "FILTER_MODE": "front_range"})
	cfg, _, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RegionLabel != "Front Range" {
		t.Errorf("front_range label = %q, want %q", cfg.RegionLabel, "Front Range")
	}

	setEnv(t, map[string]string{"DRY_RUN": "true", "FILTER_MODE": "state"})
	cfg, _, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RegionLabel != "Colorado" {
		t.Errorf("state label = %q, want %q", cfg.RegionLabel, "Colorado")
	}

	// An explicit override wins over both defaults.
	setEnv(t, map[string]string{
		"DRY_RUN": "true", "FILTER_MODE": "state", "REGION_LABEL": "Northern Colorado",
	})
	cfg, _, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RegionLabel != "Northern Colorado" {
		t.Errorf("label = %q, want the REGION_LABEL override", cfg.RegionLabel)
	}
}

func TestBadDurations(t *testing.T) {
	setEnv(t, map[string]string{"DRY_RUN": "true", "POLL_INTERVAL": "not-a-duration"})
	if _, _, err := Load(); err == nil {
		t.Error("want an error for an unparseable POLL_INTERVAL")
	}
}
