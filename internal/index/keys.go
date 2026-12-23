package index

import (
	"errors"
	"fmt"
	"time"

	"go.etcd.io/bbolt"
)

var ErrNoSuchAccessKey = errors.New("chave de acesso não existe")

// Key guarda o segredo em claro porque o SigV4 precisa dele para refazer a assinatura.
type Key struct {
	AccessKey string    `json:"-"`
	Secret    string    `json:"secret"`
	Buckets   []string  `json:"buckets"`
	ReadOnly  bool      `json:"readOnly,omitempty"`
	Created   time.Time `json:"created"`
}

func (t *Tx) PutKey(key Key) error {
	raw, err := encode(key)
	if err != nil {
		return err
	}
	return t.keys().Put([]byte(key.AccessKey), raw)
}

func (t *Tx) Key(accessKey string) (Key, error) {
	raw := t.keys().Get([]byte(accessKey))
	if raw == nil {
		return Key{}, ErrNoSuchAccessKey
	}
	return decodeKey([]byte(accessKey), raw)
}

func (t *Tx) Keys() ([]Key, error) {
	keys := []Key{}
	err := t.keys().ForEach(func(accessKey, raw []byte) error {
		key, err := decodeKey(accessKey, raw)
		keys = append(keys, key)
		return err
	})
	return keys, err
}

func (t *Tx) DeleteKey(accessKey string) error {
	if t.keys().Get([]byte(accessKey)) == nil {
		return ErrNoSuchAccessKey
	}
	return t.keys().Delete([]byte(accessKey))
}

func (t *Tx) keys() *bbolt.Bucket {
	return t.bolt.Bucket([]byte(keysName))
}

func decodeKey(accessKey, raw []byte) (Key, error) {
	key := Key{AccessKey: string(accessKey)}
	if err := decode(raw, &key); err != nil {
		return Key{}, fmt.Errorf("chave de acesso %s: %w", accessKey, err)
	}
	return key, nil
}
