// Package auth sabe quais chaves existem e o que cada uma pode fazer.
package auth

import (
	"errors"
	"fmt"

	"github.com/edsuuu/blobyard/internal/index"
)

const minSecretLength = 16

var (
	ErrUnknownKey = errors.New("chave de acesso desconhecida")
	ErrDenied     = errors.New("acesso negado")
)

type Root struct {
	accessKey string
	secret    string
}

// NewRoot não aceita padrão: quem não define a chave raiz não sobe o servidor.
func NewRoot(accessKey, secret string) (Root, error) {
	if accessKey == "" {
		return Root{}, errors.New("defina BLOBYARD_ROOT_ACCESS_KEY com a chave de acesso raiz")
	}
	if len(secret) < minSecretLength {
		return Root{}, fmt.Errorf("defina BLOBYARD_ROOT_SECRET_KEY com %d caracteres ou mais", minSecretLength)
	}
	return Root{accessKey: accessKey, secret: secret}, nil
}

type Auth struct {
	root  Root
	index *index.Index
}

// New recebe o índice, onde ficam as chaves extras. A raiz nunca é gravada.
func New(root Root, opened *index.Index) *Auth {
	return &Auth{root: root, index: opened}
}

func (a *Auth) Secret(accessKey string) (string, error) {
	if accessKey == a.root.accessKey {
		return a.root.secret, nil
	}
	key, err := a.find(accessKey)
	return key.Secret, err
}
