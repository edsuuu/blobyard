package store

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/edsuuu/blobyard/internal/index"
	"go.etcd.io/bbolt"
)

func segmentFile(folder, id string) string {
	return filepath.Join(folder, "seg", id[:2], id)
}

func age(t *testing.T, folder string, ids ...string) {
	t.Helper()
	old := time.Now().Add(-48 * time.Hour)
	for _, id := range ids {
		if err := os.Chtimes(segmentFile(folder, id), old, old); err != nil {
			t.Fatal(err)
		}
	}
}

func orphan(t *testing.T, folder, id string) string {
	t.Helper()
	writeFile(t, segmentFile(folder, id), "orphan")
	return id
}

func wantCollected(t *testing.T, opened *Store, folder string, removed int, left ...string) {
	t.Helper()
	got, err := opened.CollectOrphans()
	if err != nil || got != removed {
		t.Errorf("CollectOrphans() = %d, %v, want %d", got, err, removed)
	}
	files := filesIn(t, filepath.Join(folder, "seg"))
	slices.Sort(files)
	slices.Sort(left)
	if !slices.Equal(files, left) {
		t.Errorf("left in seg: %q, want %q", files, left)
	}
}

func TestCollectOrphans(t *testing.T) {
	opened, folder := openWithBucket(t)
	confirmed := put(t, opened, "k", []byte("x")).Segments[0].ID
	recent := orphan(t, folder, "aa000000000000000000000000000001")
	old := orphan(t, folder, "aa000000000000000000000000000002")
	inflight := orphan(t, folder, "aa000000000000000000000000000003")
	opened.inflight.Store(inflight, nil)
	foreign := filepath.Join(folder, "seg", "aa", "notas.txt")
	writeFile(t, foreign, "mine")
	misplaced := filepath.Join(folder, "seg", "ab", old)
	writeFile(t, misplaced, "copied by hand")
	age(t, folder, confirmed, old, inflight)
	past := time.Now().Add(-48 * time.Hour)
	if err := errors.Join(os.Chtimes(foreign, past, past), os.Chtimes(misplaced, past, past)); err != nil {
		t.Fatal(err)
	}

	wantCollected(t, opened, folder, 1, confirmed, recent, inflight, "notas.txt", old)
	opened.inflight.Delete(inflight)
	wantCollected(t, opened, folder, 1, confirmed, recent, "notas.txt", old)
	if _, err := os.Stat(misplaced); err != nil {
		t.Errorf("file with a segment name in the wrong folder: %v", err)
	}
}

// changeIndex grava direto no bbolt o que o motor nunca grava, como um registro estragado.
func changeIndex(t *testing.T, folder string, change func(tx *bbolt.Tx) error) {
	t.Helper()
	db, err := bbolt.Open(filepath.Join(folder, indexName), 0o600, &bbolt.Options{Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(db.Update(change), db.Close()); err != nil {
		t.Fatal(err)
	}
}

func recordOf(id string) []byte {
	raw := []byte(`{"id":"null","size":1,"segs":[{"id":"` + id + `","size":1}]}`)
	return binary.BigEndian.AppendUint32(raw, crc32.Checksum(raw, crc32.MakeTable(crc32.Castagnoli)))
}

func TestDamagedRecordStopsTheCollection(t *testing.T) {
	opened, folder := openWithBucket(t)
	kept := put(t, opened, "good", []byte("good"))
	hidden := put(t, opened, "damaged", []byte("the record is damaged, the segment is not"))
	lost := orphan(t, folder, "aa000000000000000000000000000001")
	age(t, folder, kept.Segments[0].ID, hidden.Segments[0].ID, lost)
	if err := opened.Close(); err != nil {
		t.Fatal(err)
	}
	changeIndex(t, folder, func(tx *bbolt.Tx) error {
		objects := tx.Bucket([]byte("o/bucket"))
		name, raw := objects.Cursor().First()
		raw = slices.Clone(raw)
		raw[1] ^= 1
		return objects.Put(slices.Clone(name), raw)
	})

	opened = openStore(t, folder)
	if removed, err := opened.CollectOrphans(); removed != 0 || !errors.Is(err, index.ErrCorruptRecord) {
		t.Errorf("CollectOrphans() = %d, %v, want 0 and ErrCorruptRecord", removed, err)
	}
	if files := filesIn(t, filepath.Join(folder, "seg")); len(files) != 3 {
		t.Errorf("left in seg: %q", files)
	}
	if got, err := get(opened, "good"); err != nil || string(got) != "good" {
		t.Errorf("good = %q, %v", got, err)
	}

	keys := []string{}
	unreadable, err := opened.EachVersion(func(object Object) error {
		keys = append(keys, object.Key)
		return nil
	})
	if err != nil || unreadable != 1 || !slices.Equal(keys, []string{"good"}) {
		t.Errorf("EachVersion() = %q, %d unreadable, %v", keys, unreadable, err)
	}
}

// TestCompleteBetweenTheListingAndTheIndexRead imita o Complete: o registro sai de u/ e a versão
// entra em o/, com segmentos antigos que já não estão em trânsito.
func TestCompleteBetweenTheListingAndTheIndexRead(t *testing.T) {
	opened, folder := openWithBucket(t)
	completed := orphan(t, folder, "aa000000000000000000000000000001")
	pending := orphan(t, folder, "aa000000000000000000000000000002")
	lost := orphan(t, folder, "aa000000000000000000000000000003")
	age(t, folder, completed, pending, lost)
	if err := opened.Close(); err != nil {
		t.Fatal(err)
	}
	changeIndex(t, folder, func(tx *bbolt.Tx) error {
		uploads := tx.Bucket([]byte("u/bucket"))
		return errors.Join(uploads.Put([]byte("one\x001"), recordOf(completed)), uploads.Put([]byte("two\x001"), recordOf(pending)))
	})

	opened = openStore(t, folder)
	candidates, err := opened.orphanCandidates(time.Now().Add(-orphanAge))
	if err != nil || len(candidates) != 3 {
		t.Fatalf("candidates = %v, %v", candidates, err)
	}
	if err := opened.Close(); err != nil {
		t.Fatal(err)
	}
	changeIndex(t, folder, func(tx *bbolt.Tx) error {
		name := append([]byte("k\x00"), 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xf0)
		return errors.Join(tx.Bucket([]byte("u/bucket")).Delete([]byte("one\x001")), tx.Bucket([]byte("o/bucket")).Put(name, recordOf(completed)))
	})

	opened = openStore(t, folder)
	if err := opened.dropReferenced(candidates); err != nil {
		t.Fatal(err)
	}
	if _, isOrphan := candidates[lost]; !isOrphan || len(candidates) != 1 {
		t.Errorf("candidates after reading the index = %v, want only %s", candidates, lost)
	}
}

// TestReferenceMovedDuringTheIndexRead move versões de "zzz" para "aaa", contra a ordem da
// varredura: em transações separadas a referência não apareceria em nenhum dos dois. "mmm" só
// alonga a varredura, para haver troca no meio dela.
func TestReferenceMovedDuringTheIndexRead(t *testing.T) {
	opened, folder := openWithBucket(t)
	if err := errors.Join(opened.CreateBucket("aaa"), opened.CreateBucket("mmm"), opened.CreateBucket("zzz")); err != nil {
		t.Fatal(err)
	}
	const count = 100
	ids := []string{}
	versions := make([]Version, count)
	if err := opened.index.Batch(func(tx *index.Tx) error {
		ids = ids[:0]
		for number := range 5000 {
			if err := tx.AddVersion("mmm", fmt.Sprint(number), &Version{ID: nullVersion}); err != nil {
				return err
			}
		}
		for number := range count {
			id := fmt.Sprintf("%02x%030x", number, number)
			ids = append(ids, id)
			versions[number] = Version{ID: nullVersion, Segments: []index.Segment{{ID: id, Size: 1}}}
			if err := tx.AddVersion("zzz", id, &versions[number]); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		orphan(t, folder, id)
	}
	age(t, folder, ids...)

	moved := make(chan struct{})
	go func() {
		defer close(moved)
		for number, id := range ids {
			err := opened.index.Batch(func(tx *index.Tx) error {
				version := versions[number]
				return errors.Join(tx.DeleteVersion("zzz", id, version), tx.AddVersion("aaa", id, &version))
			})
			if err != nil {
				t.Error(err)
			}
		}
	}()
	for isMoving := true; isMoving; {
		if removed, err := opened.CollectOrphans(); removed != 0 || err != nil {
			t.Errorf("CollectOrphans() = %d, %v", removed, err)
		}
		select {
		case <-moved:
			isMoving = false
		default:
		}
	}
	wantCollected(t, opened, folder, 0, ids...)
}

func TestLongIndexReadDoesNotHoldWrites(t *testing.T) {
	opened, _ := openWithBucket(t)
	for number := range 2 * pageSize {
		put(t, opened, fmt.Sprint(number), nil)
	}
	visited := 0
	if _, err := opened.EachVersion(func(object Object) error {
		visited++
		if visited > 3 {
			return nil
		}
		return remove(opened, object.Key)
	}); err != nil || visited != 2*pageSize {
		t.Errorf("visited %d, %v", visited, err)
	}
}
