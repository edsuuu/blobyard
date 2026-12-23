package main

import (
	"math"
	"testing"
	"time"
)

func TestParseSize(t *testing.T) {
	good := map[string]uint64{"0": 0, "1048576": 1 << 20, "3KiB": 3 << 10, "512MiB": 512 << 20, "1GiB": 1 << 30, "2TiB": 2 << 40, "9223372036854775807": math.MaxInt64}
	for text, want := range good {
		if got, err := parseSize(text); err != nil || got != want {
			t.Errorf("parseSize(%q) = %d, %v, want %d", text, got, err, want)
		}
	}
	for _, text := range []string{"", "GiB", "-1", "1G", "1GB", "1 GiB", "1.5GiB", "9223372036854775808", "8388608TiB"} {
		if got, err := parseSize(text); err == nil {
			t.Errorf("parseSize(%q) = %d, want an error", text, got)
		}
	}
}

func TestParseOptions(t *testing.T) {
	parsed, err := parseOptions([]string{"--data", "x"})
	if err != nil || parsed.reserve != 1<<30 || parsed.scrubInterval != 7*24*time.Hour || parsed.uploadExpiry != 7*24*time.Hour {
		t.Errorf("defaults = %+v, %v", parsed, err)
	}
	parsed, err = parseOptions([]string{"--data", "x", "--reserve", "2MiB", "--scrub-interval", "0", "--upload-expiry", "36h"})
	if err != nil || parsed.reserve != 2<<20 || parsed.scrubInterval != 0 || parsed.uploadExpiry != 36*time.Hour {
		t.Errorf("parsed = %+v, %v", parsed, err)
	}
	for _, arguments := range [][]string{{"--scrub-interval", "-1s"}, {"--upload-expiry", "-1s"}, {"--reserve", "muito"}} {
		if _, err := parseOptions(append(arguments, "--data", "x")); err == nil {
			t.Errorf("%q was accepted", arguments)
		}
	}
}
