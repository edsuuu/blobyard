package auth

import (
	"errors"
	"testing"
)

func newAuth(t *testing.T) *Auth {
	t.Helper()
	root, err := NewRoot("BLOBYARDTESTE", "blobyard-teste-segredo")
	if err != nil {
		t.Fatal(err)
	}
	return New(root, openIndex(t))
}

func createKey(t *testing.T, keys *Auth, buckets []string, mode Mode) Key {
	t.Helper()
	key, err := keys.Create(buckets, mode)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func TestAuthorize(t *testing.T) {
	keys := newAuth(t)
	accessKeys := map[string]string{
		"root": "BLOBYARDTESTE",
		"rw":   createKey(t, keys, []string{"foto", "video"}, Write).AccessKey,
		"ro":   createKey(t, keys, []string{"foto"}, Read).AccessKey,
		"none": "OUTRA",
	}
	tests := []struct {
		key    string
		bucket string
		mode   Mode
		denied bool
	}{
		{key: "root", bucket: "nota", mode: Write},
		{key: "root", mode: Read},
		{key: "rw", bucket: "foto", mode: Read},
		{key: "rw", bucket: "foto", mode: Write},
		{key: "rw", bucket: "video", mode: Write},
		{key: "rw", bucket: "nota", mode: Read, denied: true},
		{key: "rw", bucket: "nota", mode: Write, denied: true},
		{key: "rw", mode: Read},
		{key: "rw", mode: Write, denied: true},
		{key: "ro", bucket: "foto", mode: Read},
		{key: "ro", bucket: "foto", mode: Write, denied: true},
		{key: "ro", bucket: "foto-2", mode: Read, denied: true},
		{key: "none", bucket: "foto", mode: Read, denied: true},
		{key: "none", mode: Read, denied: true},
	}
	for _, tt := range tests {
		err := keys.Authorize(accessKeys[tt.key], tt.bucket, tt.mode)
		if tt.denied && !errors.Is(err, ErrDenied) || !tt.denied && err != nil {
			t.Errorf("%s on %q, mode %d: %v", tt.key, tt.bucket, tt.mode, err)
		}
	}
}

func TestRevokedKeyStopsAtOnce(t *testing.T) {
	keys := newAuth(t)
	key := createKey(t, keys, []string{"foto"}, Write)
	if secret, err := keys.Secret(key.AccessKey); err != nil || secret != key.Secret || len(secret) < minSecretLength {
		t.Fatalf("Secret() = %q, %v", secret, err)
	}
	if listed, err := keys.List(); err != nil || len(listed) != 1 || listed[0].AccessKey != key.AccessKey {
		t.Errorf("List() = %+v, %v", listed, err)
	}

	if err := keys.Revoke(key.AccessKey); err != nil {
		t.Fatal(err)
	}
	if _, err := keys.Secret(key.AccessKey); !errors.Is(err, ErrUnknownKey) {
		t.Errorf("Secret: %v, want ErrUnknownKey", err)
	}
	if err := keys.Authorize(key.AccessKey, "foto", Read); !errors.Is(err, ErrDenied) {
		t.Errorf("Authorize: %v, want ErrDenied", err)
	}
	if err := keys.Revoke(key.AccessKey); !errors.Is(err, ErrUnknownKey) {
		t.Errorf("second Revoke: %v, want ErrUnknownKey", err)
	}
}

func TestCreateRefusesKeyWithoutScope(t *testing.T) {
	keys := newAuth(t)
	for _, buckets := range [][]string{nil, {""}, {"foto", "NOME_RUIM"}} {
		if _, err := keys.Create(buckets, Read); err == nil {
			t.Errorf("Create(%q) accepted", buckets)
		}
	}
	first, second := createKey(t, keys, []string{"foto"}, Read), createKey(t, keys, []string{"foto"}, Read)
	if first.AccessKey == second.AccessKey || first.Secret == second.Secret {
		t.Error("two keys are equal")
	}
}

func TestDamagedIndexIsNotAnUnknownKey(t *testing.T) {
	keys := newAuth(t)
	keys.index.Close()
	if _, err := keys.Secret("BLOBYARDX"); err == nil || errors.Is(err, ErrUnknownKey) {
		t.Errorf("Secret: %v", err)
	}
	if err := keys.Authorize("BLOBYARDX", "foto", Read); err == nil || errors.Is(err, ErrDenied) {
		t.Errorf("Authorize: %v", err)
	}
}
