package index

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/edsuuu/blobyard/internal/core"
	"go.etcd.io/bbolt"
)

const (
	sequenceSize = 8
	// NullVersion é o id da versão gravada sem o versionamento ligado.
	NullVersion = "null"
)

// Version é uma versão de objeto. Sequence sai da chave do registro, não do valor. Corrupt só
// informa: a leitura confere os blocos com ou sem ele.
type Version struct {
	Sequence  uint64            `json:"-"`
	ID        string            `json:"id"`
	Marker    bool              `json:"marker,omitempty"`
	Size      int64             `json:"size"`
	ETag      string            `json:"etag"`
	Modified  time.Time         `json:"modified"`
	Headers   map[string]string `json:"headers,omitempty"`
	Metadata  map[string]string `json:"metadata,omitempty"`
	Checksums map[string]string `json:"checksums,omitempty"`
	Corrupt   bool              `json:"corrupt,omitempty"`
	Segments  []Segment         `json:"segs"`
}

// versionKey inverte a sequência para a versão mais nova ser a primeira da chave.
func versionKey(key string, sequence uint64) []byte {
	raw := append([]byte(key), 0)
	return binary.BigEndian.AppendUint64(raw, ^sequence)
}

func splitVersionKey(raw []byte) (string, uint64, error) {
	separator := len(raw) - sequenceSize - 1
	if separator < 1 || raw[separator] != 0 {
		return "", 0, fmt.Errorf("%w: chave %q", ErrCorruptRecord, raw)
	}
	return string(raw[:separator]), ^binary.BigEndian.Uint64(raw[separator+1:]), nil
}

func (t *Tx) objects(bucket string) (*bbolt.Bucket, error) {
	objects := t.bolt.Bucket(objectsName(bucket))
	if objects == nil {
		return nil, ErrNoSuchBucket
	}
	return objects, nil
}

// ListedVersion é uma linha da listagem de versões.
type ListedVersion struct {
	Version
	IsLatest bool
}

// Position identifica o lugar da versão na listagem, mesmo depois de apagada. Para a versão "null",
// que não traz a sequência no id, é o que permite continuar de onde a página parou.
func (v Version) Position() string {
	return fmt.Sprintf("%016x", v.Sequence)
}

func parsePosition(id string) (sequence uint64, isPosition bool) {
	sequence, err := strconv.ParseUint(id, 16, 64)
	return sequence, err == nil && len(id) == 2*sequenceSize
}

// AddVersion escolhe a sequência, que nunca depende do relógio. ID vazio recebe o que sai dela.
func (t *Tx) AddVersion(bucket, key string, version *Version) error {
	objects, err := t.objects(bucket)
	if err != nil {
		return err
	}
	version.Sequence, err = objects.NextSequence()
	if err != nil {
		return fmt.Errorf("escolher sequência da versão: %w", err)
	}
	if version.ID == "" {
		version.ID = version.Position()
	}
	raw, err := encode(version)
	if err != nil {
		return err
	}
	if err := objects.Put(versionKey(key, version.Sequence), raw); err != nil {
		return fmt.Errorf("gravar versão: %w", err)
	}
	return t.count(bucket, 1, version.Size)
}

func (t *Tx) DeleteVersion(bucket, key string, version Version) error {
	objects, err := t.objects(bucket)
	if err != nil {
		return err
	}
	if err := objects.Delete(versionKey(key, version.Sequence)); err != nil {
		return fmt.Errorf("apagar versão: %w", err)
	}
	if err := t.state().Delete(corruptKey(bucket, key, version.Sequence)); err != nil {
		return fmt.Errorf("apagar marca da versão: %w", err)
	}
	return t.count(bucket, -1, -version.Size)
}

func (t *Tx) Latest(bucket, key string) (Version, error) {
	objects, err := t.objects(bucket)
	if err != nil {
		return Version{}, err
	}
	prefix := append([]byte(key), 0)
	name, raw := objects.Cursor().Seek(prefix)
	if !bytes.HasPrefix(name, prefix) {
		return Version{}, ErrNoSuchKey
	}
	_, version, err := decodeVersion(name, raw)
	return version, err
}

// Find devolve a versão da chave com esse id.
// ponytail: a versão "null" é achada varrendo as versões da chave; com milhares delas e o
// versionamento suspenso, cada escrita percorre todas. Saída: guardar a sequência dela à parte.
func (t *Tx) Find(bucket, key, id string) (Version, error) {
	objects, err := t.objects(bucket)
	if err != nil {
		return Version{}, err
	}
	if sequence, isPosition := parsePosition(id); isPosition {
		name := versionKey(key, sequence)
		raw := objects.Get(name)
		if raw == nil {
			return Version{}, ErrNoSuchVersion
		}
		_, version, err := decodeVersion(name, raw)
		if err == nil && version.ID != id {
			return Version{}, ErrNoSuchVersion
		}
		return version, err
	}
	if id != NullVersion {
		return Version{}, ErrNoSuchVersion
	}

	prefix := append([]byte(key), 0)
	cursor := objects.Cursor()
	for name, raw := cursor.Seek(prefix); bytes.HasPrefix(name, prefix); name, raw = cursor.Next() {
		_, version, err := decodeVersion(name, raw)
		if err != nil || version.ID == NullVersion {
			return version, err
		}
	}
	return Version{}, ErrNoSuchVersion
}

// Seek percorre os objetos: a versão mais nova de cada chave, sem as que são marcador de exclusão. A
// posição é a própria chave.
func (t *Tx) Seek(bucket string) (core.SeekFunc[Version], error) {
	objects, err := t.objects(bucket)
	if err != nil {
		return nil, err
	}
	cursor := objects.Cursor()
	return func(from string) (core.Entry[Version], bool, error) {
		for name, raw := cursor.Seek([]byte(from)); name != nil; name, raw = cursor.Seek([]byte(from)) {
			key, version, err := decodeVersion(name, raw)
			if err != nil {
				return core.Entry[Version]{}, false, err
			}
			from = key + "\x01"
			if !version.Marker {
				return core.Entry[Version]{Key: key, Value: version, Next: from}, true, nil
			}
		}
		return core.Entry[Version]{}, false, nil
	}, nil
}

// SeekVersions percorre todas as versões e marcadores, por chave e, dentro dela, da mais nova para a
// mais antiga. A posição é o nome do registro.
func (t *Tx) SeekVersions(bucket string) (core.SeekFunc[ListedVersion], error) {
	objects, err := t.objects(bucket)
	if err != nil {
		return nil, err
	}
	cursor, newest := objects.Cursor(), objects.Cursor()
	return func(from string) (core.Entry[ListedVersion], bool, error) {
		name, raw := cursor.Seek([]byte(from))
		if name == nil {
			return core.Entry[ListedVersion]{}, false, nil
		}
		key, version, err := decodeVersion(name, raw)
		if err != nil {
			return core.Entry[ListedVersion]{}, false, err
		}
		latest, _ := newest.Seek(append([]byte(key), 0))
		listed := ListedVersion{Version: version, IsLatest: bytes.Equal(latest, name)}
		return core.Entry[ListedVersion]{Key: key, Value: listed, Next: string(name) + "\x00"}, true, nil
	}, nil
}

// VersionsFrom devolve a posição onde SeekVersions continua depois da versão id da chave, que pode já
// ter sido apagada. id vazio pula a chave inteira. Uma "null" que sumiu recomeça a chave: repetir
// linhas é melhor que pular.
func (t *Tx) VersionsFrom(bucket, key, id string) (string, error) {
	if id == "" {
		return key + "\x01", nil
	}
	sequence, isPosition := parsePosition(id)
	if !isPosition {
		version, err := t.Find(bucket, key, id)
		if errors.Is(err, ErrNoSuchVersion) && id == NullVersion {
			return key, nil
		}
		if err != nil {
			return "", err
		}
		sequence = version.Sequence
	}
	return string(versionKey(key, sequence)) + "\x00", nil
}

func decodeVersion(name, raw []byte) (string, Version, error) {
	key, sequence, err := splitVersionKey(name)
	if err != nil {
		return "", Version{}, err
	}
	version := Version{Sequence: sequence}
	if err := decode(raw, &version); err != nil {
		return "", Version{}, fmt.Errorf("chave %q: %w", strings.ToValidUTF8(key, "?"), err)
	}
	return key, version, nil
}
