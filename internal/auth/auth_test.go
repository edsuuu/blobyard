package auth

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edsuuu/blobyard/internal/index"
)

func openIndex(t *testing.T) *index.Index {
	t.Helper()
	opened, err := index.Open(filepath.Join(t.TempDir(), "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { opened.Close() })
	return opened
}

func TestNewRoot(t *testing.T) {
	tests := []struct {
		name      string
		accessKey string
		secret    string
		mentions  string
	}{
		{name: "valid", accessKey: "BLOBYARDTESTE", secret: "blobyard-teste-segredo"},
		{name: "no access key", secret: "blobyard-teste-segredo", mentions: "BLOBYARD_ROOT_ACCESS_KEY"},
		{name: "no secret", accessKey: "BLOBYARDTESTE", mentions: "BLOBYARD_ROOT_SECRET_KEY"},
		{name: "short secret", accessKey: "BLOBYARDTESTE", secret: "123456789012345", mentions: "16"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewRoot(tt.accessKey, tt.secret)
			if tt.mentions == "" && err != nil {
				t.Fatal(err)
			}
			if tt.mentions != "" && (err == nil || !strings.Contains(err.Error(), tt.mentions)) {
				t.Errorf("err = %v, want mention of %s", err, tt.mentions)
			}
		})
	}
}

func TestSecret(t *testing.T) {
	root, err := NewRoot("BLOBYARDTESTE", "blobyard-teste-segredo")
	if err != nil {
		t.Fatal(err)
	}
	keys := New(root, openIndex(t))
	if secret, err := keys.Secret("BLOBYARDTESTE"); err != nil || secret != "blobyard-teste-segredo" {
		t.Errorf("Secret() = %q, %v", secret, err)
	}
	if _, err := keys.Secret("OUTRA"); !errors.Is(err, ErrUnknownKey) {
		t.Errorf("err = %v, want ErrUnknownKey", err)
	}
	if err := keys.Authorize("OUTRA", "bucket", Read); !errors.Is(err, ErrDenied) {
		t.Errorf("err = %v, want ErrDenied", err)
	}
}
