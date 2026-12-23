package store

import (
	"cmp"
	"errors"
	"time"

	"github.com/edsuuu/blobyard/internal/core"
	"github.com/edsuuu/blobyard/internal/index"
)

// Target é o que um DELETE pede. VersionID vazio não escolhe versão.
type Target struct {
	Key       string
	VersionID string
}

// Deletion é o que aconteceu com um Target. Version é o marcador criado ou a versão apagada de vez,
// zero se não havia o que apagar.
type Deletion struct {
	Version Version
	Err     error
}

func (s *Store) SetVersioning(bucket, versioning string) error {
	return s.index.Batch(func(tx *index.Tx) error { return tx.SetVersioning(bucket, versioning) })
}

func (s *Store) Delete(bucket, key, versionID string) (Version, error) {
	deletions, err := s.DeleteMany(bucket, []Target{{Key: key, VersionID: versionID}})
	if err != nil {
		return Version{}, err
	}
	return deletions[0].Version, deletions[0].Err
}

// DeleteMany apaga tudo em uma transação, com um fsync só. Um registro ilegível falha apenas no alvo
// dele; qualquer outro erro desfaz o lote.
func (s *Store) DeleteMany(bucket string, targets []Target) ([]Deletion, error) {
	var deletions []Deletion
	var released []index.Segment
	err := s.index.Batch(func(tx *index.Tx) error {
		found, err := tx.Bucket(bucket)
		if err != nil {
			return err
		}
		deletions, released = make([]Deletion, len(targets)), nil
		for position, target := range targets {
			affected, segments, err := deleteTarget(tx, found, target)
			if err != nil && !errors.Is(err, index.ErrCorruptRecord) {
				return err
			}
			deletions[position] = Deletion{Version: affected, Err: err}
			released = append(released, segments...)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.removeSegments(released)
	return deletions, nil
}

// deleteTarget devolve em released os segmentos que deixam de ter referência.
func deleteTarget(tx *index.Tx, bucket Bucket, target Target) (affected Version, released []index.Segment, err error) {
	if target.VersionID != "" || !core.LeavesMarker(bucket.Versioning) {
		affected, err = removeVersion(tx, bucket.Name, target.Key, cmp.Or(target.VersionID, nullVersion))
		return affected, affected.Segments, err
	}

	marker := Version{Marker: true, Modified: time.Now().UTC()}
	var replaced Version
	if core.ReplacesNull(bucket.Versioning) {
		marker.ID = nullVersion
		replaced, err = removeVersion(tx, bucket.Name, target.Key, nullVersion)
		if err != nil {
			return Version{}, nil, err
		}
	}
	if err := tx.AddVersion(bucket.Name, target.Key, &marker); err != nil {
		return Version{}, nil, err
	}
	return marker, replaced.Segments, nil
}

// removeVersion apaga a versão com esse id e a devolve. Sem ela, não faz nada.
func removeVersion(tx *index.Tx, bucket, key, versionID string) (Version, error) {
	version, err := tx.Find(bucket, key, versionID)
	if errors.Is(err, index.ErrNoSuchVersion) {
		return Version{}, nil
	}
	if err != nil {
		return Version{}, err
	}
	return version, tx.DeleteVersion(bucket, key, version)
}
