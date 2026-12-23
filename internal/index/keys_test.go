package index

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"go.etcd.io/bbolt"
)

func TestKeyLifeCycle(t *testing.T) {
	opened, err := Open(filepath.Join(t.TempDir(), "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	created := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	key := Key{AccessKey: "BALDEB", Secret: "segredo", Buckets: []string{"fotos"}, ReadOnly: true, Created: created}

	err = opened.Batch(func(tx *Tx) error {
		return errors.Join(tx.PutKey(key), tx.PutKey(Key{AccessKey: "BALDEA", Secret: "outro", Buckets: []string{"x"}}))
	})
	if err != nil {
		t.Fatal(err)
	}
	err = opened.View(func(tx *Tx) error {
		read, err := tx.Key("BALDEB")
		if err != nil || read.AccessKey != "BALDEB" || read.Secret != "segredo" || !read.ReadOnly || !slices.Equal(read.Buckets, key.Buckets) || !read.Created.Equal(created) {
			t.Errorf("Key() = %+v, %v", read, err)
		}
		all, err := tx.Keys()
		if err != nil || len(all) != 2 || all[0].AccessKey != "BALDEA" {
			t.Errorf("Keys() = %+v, %v", all, err)
		}
		if _, err := tx.Key("OUTRA"); !errors.Is(err, ErrNoSuchAccessKey) {
			t.Errorf("err = %v, want ErrNoSuchAccessKey", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := opened.Batch(func(tx *Tx) error { return tx.DeleteKey("BALDEB") }); err != nil {
		t.Fatal(err)
	}
	if err := opened.Batch(func(tx *Tx) error { return tx.DeleteKey("BALDEB") }); !errors.Is(err, ErrNoSuchAccessKey) {
		t.Errorf("second delete: %v, want ErrNoSuchAccessKey", err)
	}
}

func TestDamagedKeyIsNotAnUnknownKey(t *testing.T) {
	opened, err := Open(filepath.Join(t.TempDir(), "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	err = opened.db.Update(func(tx *bbolt.Tx) error {
		return tx.Bucket([]byte(keysName)).Put([]byte("BALDEB"), []byte(`{"secret":"x"}0000`))
	})
	if err != nil {
		t.Fatal(err)
	}
	err = opened.View(func(tx *Tx) error {
		_, err := tx.Key("BALDEB")
		return err
	})
	if !errors.Is(err, ErrCorruptRecord) {
		t.Errorf("err = %v, want ErrCorruptRecord", err)
	}
}
