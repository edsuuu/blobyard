package index

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/edsuuu/blobyard/internal/core"
	"go.etcd.io/bbolt"
)

var ErrNoSuchUpload = errors.New("envio em partes não existe")

// uploadIDLength separa o registro do envio dos registros das partes dele, que têm um sufixo.
const uploadIDLength = 48

// Upload é um envio em partes em andamento. Key e ID saem da chave do registro.
type Upload struct {
	Key      string            `json:"-"`
	ID       string            `json:"-"`
	Created  time.Time         `json:"created"`
	Headers  map[string]string `json:"headers,omitempty"`
	Metadata map[string]string `json:"metadata,omitempty"`
	// Algorithm é o do checksum do objeto. Vazio quando o cliente não pediu nenhum.
	Algorithm    string `json:"algorithm,omitempty"`
	IsFullObject bool   `json:"fullObject,omitempty"`
}

type Part struct {
	Number    int               `json:"-"`
	Size      int64             `json:"size"`
	ETag      string            `json:"etag"`
	Modified  time.Time         `json:"modified"`
	Checksums map[string]string `json:"checksums,omitempty"`
	Segments  []Segment         `json:"segs"`
}

// uploadName começa pela chave do objeto para a listagem sair em ordem; dentro da chave, o id começa
// pela sequência do bucket, e a ordem é a de criação.
func uploadName(key, id string) []byte {
	return []byte(key + "\x00" + id)
}

func partName(key, id string, number int) []byte {
	return binary.BigEndian.AppendUint16(append(uploadName(key, id), 0), uint16(number))
}

func (t *Tx) uploads(bucket string) (*bbolt.Bucket, error) {
	uploads := t.bolt.Bucket(uploadsName(bucket))
	if uploads == nil {
		return nil, ErrNoSuchBucket
	}
	return uploads, nil
}

// findUpload devolve o registro bruto: quem aborta não precisa que ele esteja legível.
func (t *Tx) findUpload(bucket, key, id string) (uploads *bbolt.Bucket, raw []byte, err error) {
	uploads, err = t.uploads(bucket)
	if err != nil {
		return nil, nil, err
	}
	raw = uploads.Get(uploadName(key, id))
	if raw == nil || len(id) != uploadIDLength {
		return nil, nil, ErrNoSuchUpload
	}
	return uploads, raw, nil
}

// AddUpload preenche o ID. O sorteio impede que um id antigo valha em um bucket apagado e recriado, que
// recomeça a sequência.
func (t *Tx) AddUpload(bucket string, upload *Upload) error {
	uploads, err := t.uploads(bucket)
	if err != nil {
		return err
	}
	sequence, err := uploads.NextSequence()
	if err != nil {
		return fmt.Errorf("escolher sequência do envio em partes: %w", err)
	}
	random := make([]byte, uploadIDLength/2-sequenceSize)
	rand.Read(random)
	upload.ID = hex.EncodeToString(append(binary.BigEndian.AppendUint64(nil, sequence), random...))
	raw, err := encode(upload)
	if err != nil {
		return err
	}
	if err := uploads.Put(uploadName(upload.Key, upload.ID), raw); err != nil {
		return fmt.Errorf("gravar envio em partes: %w", err)
	}
	return nil
}

func (t *Tx) Upload(bucket, key, id string) (Upload, error) {
	_, raw, err := t.findUpload(bucket, key, id)
	if err != nil {
		return Upload{}, err
	}
	return decodeUpload(key, id, raw)
}

func decodeUpload(key, id string, raw []byte) (Upload, error) {
	upload := Upload{Key: key, ID: id}
	if err := decode(raw, &upload); err != nil {
		return Upload{}, fmt.Errorf("envio em partes %s: %w", id, err)
	}
	return upload, nil
}

// PutPart devolve os segmentos da parte de mesmo número que saiu do lugar.
func (t *Tx) PutPart(bucket, key, id string, part Part) (replaced []Segment, err error) {
	uploads, _, err := t.findUpload(bucket, key, id)
	if err != nil {
		return nil, err
	}
	name := partName(key, id, part.Number)
	if old := uploads.Get(name); old != nil {
		replaced, err = Refs(old)
		if err != nil {
			return nil, fmt.Errorf("parte %d: %w", part.Number, err)
		}
	}
	raw, err := encode(part)
	if err != nil {
		return nil, err
	}
	if err := uploads.Put(name, raw); err != nil {
		return nil, fmt.Errorf("gravar parte: %w", err)
	}
	return replaced, nil
}

// Parts devolve todas as partes, em ordem de número.
func (t *Tx) Parts(bucket, key, id string) ([]Part, error) {
	uploads, _, err := t.findUpload(bucket, key, id)
	if err != nil {
		return nil, err
	}
	parts := []Part{}
	err = eachPart(uploads, key, id, func(name, raw []byte) error {
		part := Part{Number: int(binary.BigEndian.Uint16(name[len(name)-2:]))}
		if err := decode(raw, &part); err != nil {
			return fmt.Errorf("parte %d: %w", part.Number, err)
		}
		parts = append(parts, part)
		return nil
	})
	return parts, err
}

func eachPart(uploads *bbolt.Bucket, key, id string, visit func(name, raw []byte) error) error {
	prefix := append(uploadName(key, id), 0)
	cursor := uploads.Cursor()
	for name, raw := cursor.Seek(prefix); bytes.HasPrefix(name, prefix); name, raw = cursor.Next() {
		if err := visit(name, raw); err != nil {
			return err
		}
	}
	return nil
}

// DeleteUpload apaga o envio com as partes e devolve os segmentos delas. Parte ilegível também sai: o
// segmento dela vira órfão, e o registro deixa de impedir a coleta.
func (t *Tx) DeleteUpload(bucket, key, id string) (released []Segment, err error) {
	uploads, _, err := t.findUpload(bucket, key, id)
	if err != nil {
		return nil, err
	}
	names := [][]byte{uploadName(key, id)}
	err = eachPart(uploads, key, id, func(name, raw []byte) error {
		names = append(names, bytes.Clone(name))
		segments, err := Refs(raw)
		if err == nil {
			released = append(released, segments...)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		if err := uploads.Delete(name); err != nil {
			return nil, fmt.Errorf("apagar envio em partes: %w", err)
		}
	}
	return released, nil
}

// SeekUploads percorre os envios, por chave e, dentro dela, do mais antigo para o mais novo. A posição é
// o nome do registro.
func (t *Tx) SeekUploads(bucket string) (core.SeekFunc[Upload], error) {
	uploads, err := t.uploads(bucket)
	if err != nil {
		return nil, err
	}
	cursor := uploads.Cursor()
	return func(from string) (core.Entry[Upload], bool, error) {
		for name, raw := cursor.Seek([]byte(from)); name != nil; name, raw = cursor.Seek([]byte(from)) {
			key, id, _ := strings.Cut(string(name), "\x00")
			if len(id) > uploadIDLength {
				from = AfterUpload(key, id[:uploadIDLength])
				continue
			}
			upload, err := decodeUpload(key, id, raw)
			if err != nil {
				return core.Entry[Upload]{}, false, err
			}
			return core.Entry[Upload]{Key: key, Value: upload, Next: AfterUpload(key, id)}, true, nil
		}
		return core.Entry[Upload]{}, false, nil
	}, nil
}

// AfterUpload é a posição depois do envio e das partes dele, exista ele ou não. id vazio pula a chave.
func AfterUpload(key, id string) string {
	if id == "" {
		return key + "\x01"
	}
	return string(uploadName(key, id)) + "\x01"
}
