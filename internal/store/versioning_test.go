package store

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/edsuuu/blobyard/internal/core"
	"github.com/edsuuu/blobyard/internal/index"
	"go.etcd.io/bbolt"
)

func TestDeleteManyKeepsGoingPastADamagedRecord(t *testing.T) {
	opened, folder := openWithBucket(t)
	damaged := put(t, opened, "a", []byte("registro estragado"))
	put(t, opened, "b", []byte("sai"))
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

	deletions, err := opened.DeleteMany("bucket", []Target{{Key: "a"}, {Key: "b"}})
	if err != nil {
		t.Fatal(err)
	}
	if !errors.Is(deletions[0].Err, index.ErrCorruptRecord) || deletions[1].Err != nil {
		t.Errorf("erros = %v, %v", deletions[0].Err, deletions[1].Err)
	}
	if files := filesIn(t, filepath.Join(folder, "seg")); !slices.Equal(files, []string{damaged.Segments[0].ID}) {
		t.Errorf("sobrou em seg/: %v", files)
	}
}

// A página seguinte não pode pular versões quando a "null" que servia de marcador já foi apagada.
func TestListVersionsAfterADeletedMarker(t *testing.T) {
	opened, _ := openWithBucket(t)
	null := put(t, opened, "k", []byte("sem versionamento"))
	if err := opened.SetVersioning("bucket", core.VersioningEnabled); err != nil {
		t.Fatal(err)
	}
	newer := put(t, opened, "k", []byte("com versão"))
	if _, err := opened.Delete("bucket", "k", nullVersion); err != nil {
		t.Fatal(err)
	}

	for _, marker := range []string{nullVersion, null.Position()} {
		listing, err := opened.ListVersions("bucket", core.Query{After: "k", Limit: 10}, marker)
		if err != nil {
			t.Fatal(err)
		}
		// Pelo nome "null" a chave recomeça; pela posição, continua depois de onde ela estava.
		isRestart := marker == nullVersion
		if got := len(listing.Entries) == 1 && listing.Entries[0].Value.ID == newer.ID; got != isRestart {
			t.Errorf("marcador %q: %+v", marker, listing.Entries)
		}
	}
	if _, err := opened.ListVersions("bucket", core.Query{After: "k", Limit: 10}, "outra"); !errors.Is(err, ErrNoSuchVersion) {
		t.Errorf("marcador inválido: %v", err)
	}
}
