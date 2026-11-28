package config

import (
	"os"
	"strings"
	"testing"
)

func TestLoadAPIKey(t *testing.T) {
	key := strings.Repeat("a", 32)
	for _, tc := range []struct {
		name, value    string
		unset, invalid bool
	}{
		{name: "unset", unset: true},
		{name: "empty"},
		{name: "configured", value: key},
		{name: "too short", value: "short", invalid: true},
		{name: "whitespace", value: key + " ", invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("API_KEY", tc.value)
			if tc.unset {
				if err := os.Unsetenv("API_KEY"); err != nil {
					t.Fatal(err)
				}
			}
			cfg, err := Load()
			if tc.invalid {
				if err == nil || !strings.HasPrefix(err.Error(), "API_KEY ") {
					t.Fatal("invalid API_KEY did not produce a configuration error")
				}
				return
			}
			if err != nil || cfg.APIKey != tc.value {
				t.Fatal("API_KEY was not loaded as expected")
			}
		})
	}
}
