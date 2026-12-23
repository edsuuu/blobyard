package index

import (
	"fmt"
	"time"

	"go.etcd.io/bbolt"
)

type Bucket struct {
	Name       string    `json:"-"`
	Created    time.Time `json:"created"`
	Versioning string    `json:"versioning,omitempty"`
	Objects    int64     `json:"objects"`
	Bytes      int64     `json:"bytes"`
}

func objectsName(bucket string) []byte {
	return []byte("o/" + bucket)
}

func uploadsName(bucket string) []byte {
	return []byte("u/" + bucket)
}

func (t *Tx) CreateBucket(name string, created time.Time) error {
	if t.records().Get([]byte(name)) != nil {
		return ErrBucketExists
	}
	for _, child := range [][]byte{objectsName(name), uploadsName(name)} {
		if _, err := t.bolt.CreateBucket(child); err != nil {
			return fmt.Errorf("criar bucket %s: %w", name, err)
		}
	}
	return t.putBucket(Bucket{Name: name, Created: created})
}

func (t *Tx) Bucket(name string) (Bucket, error) {
	raw := t.records().Get([]byte(name))
	if raw == nil {
		return Bucket{}, ErrNoSuchBucket
	}
	bucket := Bucket{Name: name}
	if err := decode(raw, &bucket); err != nil {
		return Bucket{}, fmt.Errorf("bucket %s: %w", name, err)
	}
	return bucket, nil
}

func (t *Tx) Buckets() ([]Bucket, error) {
	buckets := []Bucket{}
	err := t.records().ForEach(func(name, raw []byte) error {
		bucket := Bucket{Name: string(name)}
		if err := decode(raw, &bucket); err != nil {
			return fmt.Errorf("bucket %s: %w", name, err)
		}
		buckets = append(buckets, bucket)
		return nil
	})
	return buckets, err
}

func (t *Tx) SetVersioning(name, versioning string) error {
	bucket, err := t.Bucket(name)
	if err != nil {
		return err
	}
	bucket.Versioning = versioning
	return t.putBucket(bucket)
}

func (t *Tx) DeleteBucket(name string) error {
	if t.records().Get([]byte(name)) == nil {
		return ErrNoSuchBucket
	}
	children := [][]byte{objectsName(name), uploadsName(name)}
	for _, child := range children {
		if first, _ := t.bolt.Bucket(child).Cursor().First(); first != nil {
			return ErrBucketNotEmpty
		}
	}
	for _, child := range children {
		if err := t.bolt.DeleteBucket(child); err != nil {
			return fmt.Errorf("apagar bucket %s: %w", name, err)
		}
	}
	return t.records().Delete([]byte(name))
}

func (t *Tx) records() *bbolt.Bucket {
	return t.bolt.Bucket([]byte(bucketsName))
}

func (t *Tx) putBucket(bucket Bucket) error {
	raw, err := encode(bucket)
	if err != nil {
		return err
	}
	return t.records().Put([]byte(bucket.Name), raw)
}

func (t *Tx) count(name string, objects, bytes int64) error {
	bucket, err := t.Bucket(name)
	if err != nil {
		return err
	}
	bucket.Objects += objects
	bucket.Bytes += bytes
	return t.putBucket(bucket)
}
