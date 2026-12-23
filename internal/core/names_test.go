package core

import (
	"errors"
	"strings"
	"testing"
)

func TestValidateBucketName(t *testing.T) {
	valid := []string{"abc", "meu-bucket.2026", "0a0", strings.Repeat("a", 63)}
	for _, name := range valid {
		if err := ValidateBucketName(name); err != nil {
			t.Errorf("ValidateBucketName(%q) = %v, want nil", name, err)
		}
	}

	invalid := []string{"", "ab", strings.Repeat("a", 64), "Abc", "a_b", "-abc", "abc-", "a..b", "192.168.0.1", "a/b", "a\x00b", "abc\n"}
	for _, name := range invalid {
		if err := ValidateBucketName(name); !errors.Is(err, ErrInvalidBucketName) {
			t.Errorf("ValidateBucketName(%q) = %v, want ErrInvalidBucketName", name, err)
		}
	}
}

func TestValidateKey(t *testing.T) {
	tests := []struct {
		name string
		key  string
		want error
	}{
		{name: "1024 bytes", key: strings.Repeat("a", 1024)},
		{name: "literal dots and slashes", key: "/a/../b//./"},
		{name: "accent and plus", key: "ação + 100%"},
		{name: "1025 bytes", key: strings.Repeat("a", 1025), want: ErrKeyTooLong},
		{name: "bytes, not letters", key: strings.Repeat("ã", 513), want: ErrKeyTooLong},
		{name: "empty", key: "", want: ErrInvalidKey},
		{name: "null byte", key: "a\x00b", want: ErrInvalidKey},
		{name: "not utf-8", key: "a\xff", want: ErrInvalidKey},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := ValidateKey(tt.key); !errors.Is(err, tt.want) {
				t.Errorf("ValidateKey() = %v, want %v", err, tt.want)
			}
		})
	}
}
