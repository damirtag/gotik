// Package config reads the API server settings from the environment.
package config

import (
	"fmt"
	"log/slog"
	"math"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Config holds the effective server and upstream settings.
type Config struct {
	Port, APIKey                  string
	LogLevel                      slog.Level
	Concurrency, Redirects, Burst int
	BodyLimit                     int64
	RPS                           float64
	Timeout                       time.Duration
}

// Load applies environment overrides to the service defaults.
func Load() (Config, error) {
	c := Config{
		Port:        "8080",
		Concurrency: 20,
		Redirects:   5,
		Burst:       20,
		BodyLimit:   10 << 20,
		RPS:         10,
		Timeout:     10 * time.Second,
		APIKey:      os.Getenv("API_KEY"),
	}
	if err := c.validateAPIKey(); err != nil {
		return c, err
	}
	if v, ok := os.LookupEnv("PORT"); ok {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 65535 {
			return c, fmt.Errorf("invalid PORT")
		}
		c.Port = v
	}
	if v, ok := os.LookupEnv("LOG_LEVEL"); ok {
		if err := c.LogLevel.UnmarshalText([]byte(v)); err != nil {
			return c, err
		}
	}
	if err := c.loadCounts(); err != nil {
		return c, err
	}
	if err := c.loadDurations(); err != nil {
		return c, err
	}
	err := c.loadRequestLimits()
	return c, err
}

func (c *Config) loadCounts() error {
	for k, dest := range map[string]*int{
		"MAX_CONCURRENT_REQUESTS": &c.Concurrency,
		"MAX_REDIRECTS":           &c.Redirects,
		"RATE_LIMIT_BURST":        &c.Burst,
	} {
		if v, ok := os.LookupEnv(k); ok {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 || (n == 0 && k != "MAX_REDIRECTS") {
				return fmt.Errorf("invalid %s", k)
			}
			*dest = n
		}
	}
	return nil
}

func (c *Config) loadDurations() error {
	if v, ok := os.LookupEnv("HTTP_TIMEOUT"); ok {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			return fmt.Errorf("invalid HTTP_TIMEOUT")
		}
		c.Timeout = d
	}
	return nil
}

func (c *Config) loadRequestLimits() error {
	if v, ok := os.LookupEnv("RATE_LIMIT_RPS"); ok {
		n, err := strconv.ParseFloat(v, 64)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || n <= 0 {
			return fmt.Errorf("invalid RATE_LIMIT_RPS")
		}
		c.RPS = n
	}
	if v, ok := os.LookupEnv("MAX_RESPONSE_SIZE"); ok {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 || n == math.MaxInt64 {
			return fmt.Errorf("invalid MAX_RESPONSE_SIZE")
		}
		c.BodyLimit = n
	}
	return nil
}

func (c *Config) validateAPIKey() error {
	if c.APIKey != "" && (len(c.APIKey) < 32 || strings.IndexFunc(c.APIKey, unicode.IsSpace) >= 0) {
		return fmt.Errorf("API_KEY must have at least 32 characters without whitespace")
	}
	return nil
}
