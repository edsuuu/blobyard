package auth

import (
	"errors"
	"slices"
)

type Mode int

const (
	Read Mode = iota
	Write
)

// Authorize é a única checagem de permissão. bucket vazio é o serviço inteiro: chave extra pode
// ler, e quem lista os buckets mostra só os que passam aqui.
func (a *Auth) Authorize(accessKey, bucket string, mode Mode) error {
	if accessKey == a.root.accessKey {
		return nil
	}
	key, err := a.find(accessKey)
	if errors.Is(err, ErrUnknownKey) {
		return ErrDenied
	}
	if err != nil {
		return err
	}
	if mode == Write && key.ReadOnly {
		return ErrDenied
	}
	isServiceRead := bucket == "" && mode == Read
	if !isServiceRead && !slices.Contains(key.Buckets, bucket) {
		return ErrDenied
	}
	return nil
}
