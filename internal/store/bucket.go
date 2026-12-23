package store

import (
	"time"

	"github.com/edsuuu/blobyard/internal/index"
)

func (s *Store) CreateBucket(name string) error {
	created := time.Now().UTC()
	return s.index.Batch(func(tx *index.Tx) error { return tx.CreateBucket(name, created) })
}

func (s *Store) DeleteBucket(name string) error {
	return s.index.Batch(func(tx *index.Tx) error { return tx.DeleteBucket(name) })
}

func (s *Store) Bucket(name string) (Bucket, error) {
	var bucket Bucket
	err := s.index.View(func(tx *index.Tx) (err error) {
		bucket, err = tx.Bucket(name)
		return err
	})
	return bucket, err
}

func (s *Store) Buckets() ([]Bucket, error) {
	var buckets []Bucket
	err := s.index.View(func(tx *index.Tx) (err error) {
		buckets, err = tx.Buckets()
		return err
	})
	return buckets, err
}
