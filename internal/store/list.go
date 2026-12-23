package store

import (
	"github.com/edsuuu/blobyard/internal/core"
	"github.com/edsuuu/blobyard/internal/index"
)

// List devolve os objetos depois de query.After.
func (s *Store) List(bucket string, query core.Query) (core.Listing[Version], error) {
	var listing core.Listing[Version]
	if query.After != "" {
		query.From = query.After + "\x01"
	}
	err := s.index.View(func(tx *index.Tx) error {
		seek, err := tx.Seek(bucket)
		if err != nil {
			return err
		}
		listing, err = core.List(seek, query)
		return err
	})
	return listing, err
}

// ListVersions devolve versões e marcadores depois da versão versionMarker da chave query.After, ou
// depois da chave inteira se versionMarker vier vazio.
func (s *Store) ListVersions(bucket string, query core.Query, versionMarker string) (core.Listing[ListedVersion], error) {
	var listing core.Listing[ListedVersion]
	err := s.index.View(func(tx *index.Tx) (err error) {
		if query.After != "" {
			query.From, err = tx.VersionsFrom(bucket, query.After, versionMarker)
			if err != nil {
				return err
			}
		}
		seek, err := tx.SeekVersions(bucket)
		if err != nil {
			return err
		}
		listing, err = core.List(seek, query)
		return err
	})
	return listing, err
}
