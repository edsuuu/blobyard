// Package core guarda as regras do S3 que não dependem de disco nem de rede.
package core

import (
	"errors"
	"net/netip"
	"regexp"
	"strings"
	"unicode/utf8"
)

const maxKeyLength = 1024

var (
	ErrInvalidBucketName = errors.New("nome de bucket inválido")
	ErrInvalidKey        = errors.New("chave de objeto inválida")
	ErrKeyTooLong        = errors.New("chave de objeto longa demais")
)

var bucketNamePattern = regexp.MustCompile(`\A[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]\z`)

func ValidateBucketName(name string) error {
	if !bucketNamePattern.MatchString(name) || strings.Contains(name, "..") {
		return ErrInvalidBucketName
	}
	if _, err := netip.ParseAddr(name); err == nil {
		return ErrInvalidBucketName
	}
	return nil
}

// ValidateKey recusa o byte zero porque ele separa a chave da sequência no índice.
func ValidateKey(key string) error {
	if len(key) > maxKeyLength {
		return ErrKeyTooLong
	}
	if key == "" || strings.Contains(key, "\x00") || !utf8.ValidString(key) {
		return ErrInvalidKey
	}
	return nil
}
