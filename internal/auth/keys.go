package auth

import (
	"crypto/rand"
	"errors"
	"fmt"
	"time"

	"github.com/edsuuu/blobyard/internal/core"
	"github.com/edsuuu/blobyard/internal/index"
)

type Key = index.Key

// Create sorteia uma chave que só enxerga buckets. O segredo só sai daqui e do índice.
func (a *Auth) Create(buckets []string, mode Mode) (Key, error) {
	if len(buckets) == 0 {
		return Key{}, errors.New("escolha ao menos um bucket para a chave")
	}
	for _, bucket := range buckets {
		if err := core.ValidateBucketName(bucket); err != nil {
			return Key{}, fmt.Errorf("bucket %q: %w", bucket, err)
		}
	}
	key := Key{
		AccessKey: "BLOBYARD" + rand.Text()[:12],
		Secret:    rand.Text() + rand.Text(),
		Buckets:   buckets,
		ReadOnly:  mode == Read,
		Created:   time.Now().UTC(),
	}
	if err := a.index.Batch(func(tx *index.Tx) error { return tx.PutKey(key) }); err != nil {
		return Key{}, fmt.Errorf("gravar chave: %w", err)
	}
	return key, nil
}

// Revoke vale para a requisição seguinte: toda requisição consulta o índice.
func (a *Auth) Revoke(accessKey string) error {
	err := a.index.Batch(func(tx *index.Tx) error { return tx.DeleteKey(accessKey) })
	if errors.Is(err, index.ErrNoSuchAccessKey) {
		return ErrUnknownKey
	}
	return err
}

func (a *Auth) List() ([]Key, error) {
	var keys []Key
	err := a.index.View(func(tx *index.Tx) (err error) {
		keys, err = tx.Keys()
		return err
	})
	return keys, err
}

func (a *Auth) find(accessKey string) (Key, error) {
	var key Key
	err := a.index.View(func(tx *index.Tx) (err error) {
		key, err = tx.Key(accessKey)
		return err
	})
	if errors.Is(err, index.ErrNoSuchAccessKey) {
		return Key{}, ErrUnknownKey
	}
	return key, err
}
