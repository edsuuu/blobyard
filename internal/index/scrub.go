package index

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.etcd.io/bbolt"
)

const scrubKey = "scrub"

// Scrub é o resultado da última verificação concluída.
type Scrub struct {
	Finished time.Time `json:"finished"`
	Versions int       `json:"versions"`
	Corrupt  int       `json:"corrupt"`
	// Unverified soma os registros ilegíveis e as versões que não deu para ler por falha que não é dano.
	Unverified int `json:"unverified"`
	Orphans    int `json:"orphans"`
	// Uploads são os envios em partes abortados por ficarem parados.
	Uploads int `json:"uploads"`
}

type Object struct {
	Bucket  string
	Key     string
	Version Version
}

func (t *Tx) state() *bbolt.Bucket {
	return t.bolt.Bucket([]byte(stateName))
}

// LastScrub devolve zero se nenhuma verificação terminou.
func (t *Tx) LastScrub() (Scrub, error) {
	raw := t.state().Get([]byte(scrubKey))
	if raw == nil {
		return Scrub{}, nil
	}
	var last Scrub
	if err := decode(raw, &last); err != nil {
		return Scrub{}, fmt.Errorf("última verificação: %w", err)
	}
	return last, nil
}

func (t *Tx) SaveScrub(finished Scrub) error {
	raw, err := encode(finished)
	if err != nil {
		return err
	}
	return t.state().Put([]byte(scrubKey), raw)
}

// corruptKey nunca colide com scrubKey: nome de bucket não tem byte zero.
func corruptKey(bucket, key string, sequence uint64) []byte {
	return append([]byte(bucket+"\x00"), versionKey(key, sequence)...)
}

// Current devolve a versão como está agora. exists é falso se ela saiu do índice. Os segmentos
// entram na comparação porque um bucket apagado e recriado recomeça a sequência: a mesma chave
// com a mesma sequência pode ser outro objeto.
func (t *Tx) Current(object Object) (current Version, exists bool, err error) {
	objects, err := t.objects(object.Bucket)
	if errors.Is(err, ErrNoSuchBucket) {
		return Version{}, false, nil
	}
	if err != nil {
		return Version{}, false, err
	}
	name := versionKey(object.Key, object.Version.Sequence)
	raw := objects.Get(name)
	if raw == nil {
		return Version{}, false, nil
	}
	_, current, err = decodeVersion(name, raw)
	if err != nil {
		return Version{}, false, err
	}
	return current, slices.Equal(current.Segments, object.Version.Segments), nil
}

// SetCorrupt não faz nada se a versão saiu do índice.
func (t *Tx) SetCorrupt(object Object, isCorrupt bool) (exists bool, err error) {
	version, exists, err := t.Current(object)
	if err != nil || !exists {
		return false, err
	}
	version.Corrupt = isCorrupt
	raw, err := encode(version)
	if err != nil {
		return false, err
	}
	objects, err := t.objects(object.Bucket)
	if err != nil {
		return false, err
	}
	if err := objects.Put(versionKey(object.Key, version.Sequence), raw); err != nil {
		return false, fmt.Errorf("gravar versão: %w", err)
	}

	mark := corruptKey(object.Bucket, object.Key, version.Sequence)
	if isCorrupt {
		return true, t.state().Put(mark, []byte{})
	}
	return true, t.state().Delete(mark)
}

// Corrupted lista as versões marcadas. De registro que ficou ilegível depois da marca só vem a sequência.
func (t *Tx) Corrupted() ([]Object, error) {
	marked := []Object{}
	err := t.state().ForEach(func(name, _ []byte) error {
		bucket, versionName, isMark := bytes.Cut(name, []byte{0})
		if !isMark {
			return nil
		}
		key, sequence, err := splitVersionKey(versionName)
		if err != nil {
			return err
		}
		objects, err := t.objects(string(bucket))
		if err != nil {
			return err
		}
		_, version, err := decodeVersion(versionName, objects.Get(versionName))
		if err != nil {
			version = Version{Sequence: sequence}
		}
		marked = append(marked, Object{Bucket: string(bucket), Key: key, Version: version})
		return nil
	})
	return marked, err
}

// Position é o ponto de parada entre duas páginas de VersionsAfter. O valor zero é o começo.
type Position struct {
	bucket string
	record []byte
}

// VersionsAfter devolve as versões de todos os buckets, no máximo limit registros por chamada.
// Registro ilegível vai para damaged e não esconde os seguintes. more diz se ainda há o que ler.
func (t *Tx) VersionsAfter(last Position, limit int) (page []Object, damaged []error, next Position, more bool) {
	names := t.bolt.Cursor()
	for name, _ := names.Seek(objectsName(last.bucket)); bytes.HasPrefix(name, objectsName("")); name, _ = names.Next() {
		bucket := strings.TrimPrefix(string(name), string(objectsName("")))
		if bucket != last.bucket {
			last = Position{bucket: bucket}
		}
		records := t.bolt.Bucket(name).Cursor()
		record, raw := records.Seek(last.record)
		if last.record != nil && bytes.Equal(record, last.record) {
			record, raw = records.Next()
		}
		for ; record != nil; record, raw = records.Next() {
			if len(page)+len(damaged) == limit {
				return page, damaged, last, true
			}
			last.record = bytes.Clone(record)
			key, version, err := decodeVersion(record, raw)
			if err != nil {
				damaged = append(damaged, fmt.Errorf("bucket %s: %w", bucket, err))
				continue
			}
			page = append(page, Object{Bucket: bucket, Key: key, Version: version})
		}
	}
	return page, damaged, last, false
}

// References passa por todo segmento citado em o/ e em u/. Um registro ilegível interrompe com
// erro: os segmentos dele não apareceriam, e quem procura órfãos os apagaria.
func (t *Tx) References(visit func(id string)) error {
	return t.bolt.ForEach(func(name []byte, records *bbolt.Bucket) error {
		if !bytes.HasPrefix(name, objectsName("")) && !bytes.HasPrefix(name, uploadsName("")) {
			return nil
		}
		return records.ForEach(func(record, raw []byte) error {
			segments, err := Refs(raw)
			if err != nil {
				return fmt.Errorf("registro %q de %s: %w", record, name, err)
			}
			for _, segment := range segments {
				visit(segment.ID)
			}
			return nil
		})
	})
}
