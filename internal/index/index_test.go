package index

import (
	"errors"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"go.etcd.io/bbolt"
)

func openIndex(t *testing.T) *Index {
	t.Helper()
	opened, err := Open(filepath.Join(t.TempDir(), "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { opened.Close() })
	return opened
}

func update(t *testing.T, opened *Index, change func(tx *Tx) error) {
	t.Helper()
	if err := opened.Batch(change); err != nil {
		t.Fatal(err)
	}
}

func TestOpenInUse(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index.db")
	first, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()

	started := time.Now()
	if _, err := Open(path); !errors.Is(err, ErrInUse) {
		t.Errorf("err = %v, want ErrInUse", err)
	}
	if waited := time.Since(started); waited > 2*time.Second {
		t.Errorf("waited %v", waited)
	}
}

func TestBuckets(t *testing.T) {
	opened := openIndex(t)
	created := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	for _, name := range []string{"bbb", "aaa"} {
		update(t, opened, func(tx *Tx) error { return tx.CreateBucket(name, created) })
	}

	if err := opened.Batch(func(tx *Tx) error { return tx.CreateBucket("aaa", created) }); !errors.Is(err, ErrBucketExists) {
		t.Errorf("second create: %v, want ErrBucketExists", err)
	}

	update(t, opened, func(tx *Tx) error { return tx.AddVersion("aaa", "k", &Version{ID: "null"}) })
	if err := opened.Batch(func(tx *Tx) error { return tx.DeleteBucket("aaa") }); !errors.Is(err, ErrBucketNotEmpty) {
		t.Errorf("delete with object: %v, want ErrBucketNotEmpty", err)
	}
	update(t, opened, func(tx *Tx) error { return tx.DeleteBucket("bbb") })
	if err := opened.Batch(func(tx *Tx) error { return tx.DeleteBucket("bbb") }); !errors.Is(err, ErrNoSuchBucket) {
		t.Errorf("second delete: %v, want ErrNoSuchBucket", err)
	}

	err := opened.View(func(tx *Tx) error {
		buckets, err := tx.Buckets()
		if err != nil {
			return err
		}
		if len(buckets) != 1 || buckets[0].Name != "aaa" || !buckets[0].Created.Equal(created) {
			t.Errorf("buckets = %+v", buckets)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestLatestIsTheLastWrittenEvenWhenTheClockGoesBack(t *testing.T) {
	opened := openIndex(t)
	now := time.Now()
	update(t, opened, func(tx *Tx) error { return tx.CreateBucket("bucket", now) })
	for _, version := range []Version{
		{ID: "old", Modified: now, Size: 10},
		{ID: "new", Modified: now.Add(-time.Hour), Size: 5},
	} {
		update(t, opened, func(tx *Tx) error { return tx.AddVersion("bucket", "k", &version) })
	}

	err := opened.View(func(tx *Tx) error {
		latest, err := tx.Latest("bucket", "k")
		if err != nil {
			return err
		}
		if latest.ID != "new" {
			t.Errorf("latest = %q, want new", latest.ID)
		}
		bucket, err := tx.Bucket("bucket")
		if bucket.Objects != 2 || bucket.Bytes != 15 {
			t.Errorf("counters = %d objects, %d bytes", bucket.Objects, bucket.Bytes)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestDeleteVersion(t *testing.T) {
	opened := openIndex(t)
	version := Version{ID: "null", Size: 7}
	update(t, opened, func(tx *Tx) error {
		if err := tx.CreateBucket("bucket", time.Now()); err != nil {
			return err
		}
		return tx.AddVersion("bucket", "k", &version)
	})
	update(t, opened, func(tx *Tx) error { return tx.DeleteVersion("bucket", "k", version) })

	err := opened.View(func(tx *Tx) error {
		if _, err := tx.Latest("bucket", "k"); !errors.Is(err, ErrNoSuchKey) {
			t.Errorf("latest: %v, want ErrNoSuchKey", err)
		}
		bucket, err := tx.Bucket("bucket")
		if bucket.Objects != 0 || bucket.Bytes != 0 {
			t.Errorf("counters = %d objects, %d bytes", bucket.Objects, bucket.Bytes)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSeekVisitsEachKeyOnceInByteOrder(t *testing.T) {
	opened := openIndex(t)
	keys := []string{"a", "a\x01", "a!", "a/b", "a//b", "A", "ab", "b"}
	update(t, opened, func(tx *Tx) error { return tx.CreateBucket("bucket", time.Now()) })
	for range 2 {
		for _, key := range keys {
			update(t, opened, func(tx *Tx) error { return tx.AddVersion("bucket", key, &Version{ID: "null"}) })
		}
	}

	visited := []string{}
	err := opened.View(func(tx *Tx) error {
		seek, err := tx.Seek("bucket")
		if err != nil {
			return err
		}
		from := ""
		for {
			entry, found, err := seek(from)
			if err != nil || !found {
				return err
			}
			visited = append(visited, entry.Key)
			from = entry.Key + "\x01"
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(keys)
	if !slices.Equal(visited, keys) {
		t.Errorf("visited %q, want %q", visited, keys)
	}
}

// TestDurableViewWaitsForTheCommit segura um commit depois de o bbolt já mostrar a transação e antes
// de saber se ela falhou. É o intervalo em que View enxerga o que uma queda desfaz.
func TestDurableViewWaitsForTheCommit(t *testing.T) {
	opened := openIndex(t)
	commit := opened.Commit
	visible, finish := make(chan struct{}), make(chan struct{})
	opened.Commit = func(change func(tx *bbolt.Tx) error) error {
		err := commit(change)
		close(visible)
		<-finish
		return errors.Join(err, errors.New("fsync failed"))
	}

	var writing sync.WaitGroup
	writing.Go(func() {
		if err := opened.Batch(func(tx *Tx) error { return tx.CreateBucket("bucket", time.Now()) }); !errors.Is(err, ErrUncertain) {
			t.Errorf("Batch() = %v, want ErrUncertain", err)
		}
	})
	<-visible
	view(t, opened, func(tx *Tx) error {
		if _, err := tx.Bucket("bucket"); err != nil {
			t.Errorf("View() does not see the transaction, so the test proves nothing: %v", err)
		}
		return nil
	})
	answer := make(chan error, 1)
	go func() { answer <- opened.DurableView(func(*Tx) error { return nil }) }()
	select {
	case err := <-answer:
		t.Errorf("DurableView() did not wait: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(finish)
	if err := <-answer; !errors.Is(err, ErrSuspended) {
		t.Errorf("DurableView() = %v, want ErrSuspended", err)
	}
	writing.Wait()
}

// TestDurableViewReleasesTheCommits só confere a trava. Gravar dentro da leitura travaria o teste
// quando o bbolt precisasse aumentar o mapa do arquivo, que espera toda leitura acabar.
func TestDurableViewReleasesTheCommits(t *testing.T) {
	opened := openIndex(t)
	err := opened.DurableView(func(*Tx) error {
		if !opened.committing.TryRLock() {
			return errors.New("commits are blocked during the whole read")
		}
		opened.committing.RUnlock()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
