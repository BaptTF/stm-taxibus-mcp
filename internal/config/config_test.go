package config

import (
	"testing"
)

func baseEnv() map[string]string {
	return map[string]string{
		"STM_EMAIL":       "rider@example.com",
		"STM_PASSWORD":    "secret-pass",
		"STM_MORNING_ADP": "10001",
		"STM_MORNING_ADS": "10002",
		"STM_MORNING_LID": "101",
		"STM_EVENING_ADP": "10002",
		"STM_EVENING_ADS": "10001",
		"STM_EVENING_LID": "102",
	}
}

func TestLoadFromEnvDefaults(t *testing.T) {
	env := baseEnv()
	cfg, err := LoadFromEnv(func(k string) string { return env[k] })
	if err != nil {
		t.Fatalf("LoadFromEnv unexpected error: %v", err)
	}
	if cfg.BaseURL != DefaultBaseURL {
		t.Errorf("BaseURL = %q, want %q", cfg.BaseURL, DefaultBaseURL)
	}
	if cfg.Timezone != DefaultTimezone {
		t.Errorf("Timezone = %q, want %q", cfg.Timezone, DefaultTimezone)
	}
	if cfg.MorningCutoff != "12:00" || cfg.MorningCutoffMins != 720 {
		t.Errorf("MorningCutoff = %q (%d), want 12:00 (720)", cfg.MorningCutoff, cfg.MorningCutoffMins)
	}
}

func TestRouteForTimeAuto(t *testing.T) {
	env := baseEnv()
	env["STM_MORNING_CUTOFF"] = "12:00"
	cfg, err := LoadFromEnv(func(k string) string { return env[k] })
	if err != nil {
		t.Fatalf("LoadFromEnv: %v", err)
	}

	cases := []struct {
		name      string
		direction string
		hhmm      string
		wantDir   string
		wantLID   string
	}{
		{"morning auto", "auto", "08:55", "morning", "101"},
		{"just before cutoff", "", "11:59", "morning", "101"},
		{"at cutoff", "auto", "12:00", "evening", "102"},
		{"evening auto", "auto", "17:15", "evening", "102"},
		{"explicit morning in afternoon", "morning", "17:15", "morning", "101"},
		{"explicit evening in morning", "evening", "08:55", "evening", "102"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mins, _, err := ParseHHMM(tc.hhmm)
			if err != nil {
				t.Fatalf("ParseHHMM(%q): %v", tc.hhmm, err)
			}
			route, dir, err := cfg.RouteForTime(tc.direction, mins)
			if err != nil {
				t.Fatalf("RouteForTime: %v", err)
			}
			if dir != tc.wantDir || route.LID != tc.wantLID {
				t.Errorf("got (%s, LID=%s), want (%s, LID=%s)", dir, route.LID, tc.wantDir, tc.wantLID)
			}
		})
	}
}

func TestParseHHMM(t *testing.T) {
	mins, norm, err := ParseHHMM("8:05")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if mins != 485 || norm != "08:05" {
		t.Errorf("got (%d, %q), want (485, 08:05)", mins, norm)
	}

	for _, bad := range []string{"", "25:00", "12:60", "abc", "12:00:00"} {
		if _, _, err := ParseHHMM(bad); err == nil {
			t.Errorf("ParseHHMM(%q) expected error, got nil", bad)
		}
	}
}

func TestLoadFromEnvValidation(t *testing.T) {
	for _, missing := range []string{"STM_EMAIL", "STM_PASSWORD", "STM_MORNING_ADP", "STM_EVENING_LID"} {
		env := baseEnv()
		delete(env, missing)
		if _, err := LoadFromEnv(func(k string) string { return env[k] }); err == nil {
			t.Errorf("expected error when %s is missing", missing)
		}
	}
}
