package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultBaseURL       = "https://taxicollectif.stm.info"
	DefaultTimezone      = "America/Toronto"
	DefaultMorningCutoff = "12:00"
)

// Route identifies a specific STM Taxibus stop-to-stop direction.
type Route struct {
	ADP   string // Departure stop number (e.g. "10001")
	ADS   string // Destination stop number (e.g. "10002")
	LID   string // Line direction ID (e.g. "101")
	Label string // Optional human-readable route description
}

// Config holds runtime configuration loaded from environment variables.
type Config struct {
	Email             string
	Password          string
	BaseURL           string
	Timezone          string
	Location          *time.Location
	MorningCutoff     string
	MorningCutoffMins int
	Morning           Route
	Evening           Route
	Port              string
}

// Load reads and validates configuration from environment variables.
func Load() (*Config, error) {
	return LoadFromEnv(os.Getenv)
}

// LoadFromEnv reads and validates configuration using the supplied lookup function.
func LoadFromEnv(getenv func(string) string) (*Config, error) {
	email := strings.TrimSpace(getenv("STM_EMAIL"))
	if email == "" {
		return nil, fmt.Errorf("STM_EMAIL is required")
	}
	password := getenv("STM_PASSWORD")
	if password == "" {
		return nil, fmt.Errorf("STM_PASSWORD is required")
	}

	baseURL := strings.TrimRight(strings.TrimSpace(getenv("STM_BASE_URL")), "/")
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}

	tz := strings.TrimSpace(getenv("STM_TIMEZONE"))
	if tz == "" {
		tz = DefaultTimezone
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, fmt.Errorf("invalid STM_TIMEZONE %q: %w", tz, err)
	}

	cutoff := strings.TrimSpace(getenv("STM_MORNING_CUTOFF"))
	if cutoff == "" {
		cutoff = DefaultMorningCutoff
	}
	cutoffMins, normCutoff, err := ParseHHMM(cutoff)
	if err != nil {
		return nil, fmt.Errorf("invalid STM_MORNING_CUTOFF %q: %w", cutoff, err)
	}

	morning, err := loadRoute(getenv, "STM_MORNING")
	if err != nil {
		return nil, err
	}
	evening, err := loadRoute(getenv, "STM_EVENING")
	if err != nil {
		return nil, err
	}

	port := strings.TrimSpace(getenv("PORT"))
	if port != "" {
		if _, err := strconv.Atoi(port); err != nil {
			return nil, fmt.Errorf("invalid PORT %q: %w", port, err)
		}
	}

	return &Config{
		Email:             email,
		Password:          password,
		BaseURL:           baseURL,
		Timezone:          tz,
		Location:          loc,
		MorningCutoff:     normCutoff,
		MorningCutoffMins: cutoffMins,
		Morning:           morning,
		Evening:           evening,
		Port:              port,
	}, nil
}

func loadRoute(getenv func(string) string, prefix string) (Route, error) {
	adp := strings.TrimSpace(getenv(prefix + "_ADP"))
	ads := strings.TrimSpace(getenv(prefix + "_ADS"))
	lid := strings.TrimSpace(getenv(prefix + "_LID"))
	label := strings.TrimSpace(getenv(prefix + "_LABEL"))

	if adp == "" {
		return Route{}, fmt.Errorf("%s_ADP is required", prefix)
	}
	if ads == "" {
		return Route{}, fmt.Errorf("%s_ADS is required", prefix)
	}
	if lid == "" {
		return Route{}, fmt.Errorf("%s_LID is required", prefix)
	}
	if label == "" {
		label = fmt.Sprintf("#%s -> #%s (LID %s)", adp, ads, lid)
	}
	return Route{
		ADP:   adp,
		ADS:   ads,
		LID:   lid,
		Label: label,
	}, nil
}

// ParseHHMM parses an "H:MM" or "HH:MM" 24-hour time string into minutes since midnight
// and a normalized zero-padded "HH:MM" representation.
func ParseHHMM(raw string) (int, string, error) {
	s := strings.TrimSpace(raw)
	parts := strings.Split(s, ":")
	if len(parts) != 2 {
		return 0, "", fmt.Errorf("expected HH:MM format, got %q", raw)
	}
	h, err := strconv.Atoi(parts[0])
	if err != nil || h < 0 || h > 23 {
		return 0, "", fmt.Errorf("invalid hour in %q", raw)
	}
	m, err := strconv.Atoi(parts[1])
	if err != nil || m < 0 || m > 59 {
		return 0, "", fmt.Errorf("invalid minute in %q", raw)
	}
	return h*60 + m, fmt.Sprintf("%02d:%02d", h, m), nil
}

// RouteForTime selects the morning or evening route based on the direction argument
// ("auto", "morning", "evening") and the departure time in minutes since midnight.
func (c *Config) RouteForTime(direction string, timeMins int) (Route, string, error) {
	switch strings.ToLower(strings.TrimSpace(direction)) {
	case "", "auto":
		if timeMins < c.MorningCutoffMins {
			return c.Morning, "morning", nil
		}
		return c.Evening, "evening", nil
	case "morning":
		return c.Morning, "morning", nil
	case "evening":
		return c.Evening, "evening", nil
	default:
		return Route{}, "", fmt.Errorf("invalid direction %q: expected auto, morning, or evening", direction)
	}
}
