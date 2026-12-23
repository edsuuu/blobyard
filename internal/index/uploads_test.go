package index

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/edsuuu/blobyard/internal/core"
)

func addUpload(t *testing.T, opened *Index, key string) Upload {
	t.Helper()
	upload := Upload{Key: key, Created: time.Now(), Metadata: map[string]string{"dono": "x"}, Algorithm: "crc32"}
	update(t, opened, func(tx *Tx) error { return tx.AddUpload("bucket", &upload) })
	return upload
}

func putPart(t *testing.T, opened *Index, upload Upload, number int, segment string) (replaced []Segment) {
	t.Helper()
	update(t, opened, func(tx *Tx) (err error) {
		replaced, err = tx.PutPart("bucket", upload.Key, upload.ID, Part{Number: number, Segments: []Segment{{ID: segment, Size: 1}}})
		return err
	})
	return replaced
}

func openWithUploads(t *testing.T) *Index {
	t.Helper()
	opened := openIndex(t)
	update(t, opened, func(tx *Tx) error { return tx.CreateBucket("bucket", time.Now()) })
	return opened
}

func references(t *testing.T, opened *Index) []string {
	t.Helper()
	found := map[string]bool{}
	view(t, opened, func(tx *Tx) error { return tx.References(func(id string) { found[id] = true }) })
	return slices.Sorted(maps.Keys(found))
}

func TestPartsAreReplacedAndOrdered(t *testing.T) {
	opened := openWithUploads(t)
	upload, other := addUpload(t, opened, "k"), addUpload(t, opened, "k")
	for _, number := range []int{10000, 2, 256, 1} {
		putPart(t, opened, upload, number, fmt.Sprint("seg", number))
	}
	putPart(t, opened, other, 1, "other")
	if replaced := putPart(t, opened, upload, 2, "again"); len(replaced) != 1 || replaced[0].ID != "seg2" {
		t.Errorf("replaced = %v, want seg2", replaced)
	}

	view(t, opened, func(tx *Tx) error {
		found, err := tx.Upload("bucket", "k", upload.ID)
		if err != nil || found.Key != "k" || found.ID != upload.ID || found.Metadata["dono"] != "x" || found.Algorithm != "crc32" {
			t.Errorf("Upload() = %+v, %v", found, err)
		}
		parts, err := tx.Parts("bucket", "k", upload.ID)
		numbers := []int{}
		for _, part := range parts {
			numbers = append(numbers, part.Number)
		}
		if err != nil || !slices.Equal(numbers, []int{1, 2, 256, 10000}) {
			t.Errorf("Parts() = %v, %v", numbers, err)
		}
		return nil
	})
	if got := references(t, opened); !slices.Equal(got, []string{"again", "other", "seg1", "seg10000", "seg256"}) {
		t.Errorf("references = %q", got)
	}

	update(t, opened, func(tx *Tx) error {
		released, err := tx.DeleteUpload("bucket", "k", upload.ID)
		if len(released) != 4 {
			t.Errorf("released = %v", released)
		}
		return err
	})
	if got := references(t, opened); !slices.Equal(got, []string{"other"}) {
		t.Errorf("references after the delete = %q", got)
	}
	if err := opened.Batch(func(tx *Tx) error { return tx.DeleteBucket("bucket") }); !errors.Is(err, ErrBucketNotEmpty) {
		t.Errorf("DeleteBucket() with a pending upload = %v", err)
	}
}

func TestUnknownUpload(t *testing.T) {
	opened := openWithUploads(t)
	upload := addUpload(t, opened, "k")
	putPart(t, opened, upload, 1, "seg")
	for name, target := range map[string][2]string{
		"another key":        {"j", upload.ID},
		"empty id":           {"k", ""},
		"shorter id":         {"k", upload.ID[:10]},
		"record of a part":   {"k", upload.ID + "\x00\x00\x01"},
		"id of another time": {"k", upload.ID[:47] + "x"},
	} {
		err := opened.Batch(func(tx *Tx) error {
			if _, err := tx.Upload("bucket", target[0], target[1]); !errors.Is(err, ErrNoSuchUpload) {
				t.Errorf("%s: Upload() = %v", name, err)
			}
			if _, err := tx.DeleteUpload("bucket", target[0], target[1]); !errors.Is(err, ErrNoSuchUpload) {
				t.Errorf("%s: DeleteUpload() = %v", name, err)
			}
			_, err := tx.PutPart("bucket", target[0], target[1], Part{Number: 1})
			return err
		})
		if !errors.Is(err, ErrNoSuchUpload) {
			t.Errorf("%s: PutPart() = %v", name, err)
		}
	}
}

func TestSeekUploads(t *testing.T) {
	opened := openWithUploads(t)
	uploads := []Upload{}
	for _, key := range []string{"b", "a", "a/x", "a", "a/y", "a"} {
		upload := addUpload(t, opened, key)
		putPart(t, opened, upload, 1, "seg")
		putPart(t, opened, upload, 10000, "seg")
		uploads = append(uploads, upload)
	}
	ids := func(query core.Query) (found []string, prefixes []string) {
		view(t, opened, func(tx *Tx) error {
			seek, err := tx.SeekUploads("bucket")
			if err != nil {
				return err
			}
			query.Limit = 100
			listing, err := core.List(seek, query)
			for _, entry := range listing.Entries {
				found = append(found, entry.Value.ID)
			}
			prefixes = listing.Prefixes
			return err
		})
		return found, prefixes
	}

	inOrder := []string{uploads[1].ID, uploads[3].ID, uploads[5].ID, uploads[2].ID, uploads[4].ID, uploads[0].ID}
	if got, _ := ids(core.Query{}); !slices.Equal(got, inOrder) {
		t.Errorf("listed %q, want %q", got, inOrder)
	}
	if got, prefixes := ids(core.Query{Delimiter: "/"}); len(got) != 4 || !slices.Equal(prefixes, []string{"a/"}) {
		t.Errorf("with a delimiter: %q, %q", got, prefixes)
	}
	for position, upload := range []Upload{uploads[1], uploads[3], uploads[5]} {
		if got, _ := ids(core.Query{From: AfterUpload("a", upload.ID)}); !slices.Equal(got, inOrder[position+1:]) {
			t.Errorf("after %d: %q", position, got)
		}
	}
	if got, _ := ids(core.Query{From: AfterUpload("a", "")}); !slices.Equal(got, inOrder[3:]) {
		t.Errorf("after the key: %q", got)
	}
	if got, _ := ids(core.Query{From: string(partName("a", uploads[1].ID, 1))}); !slices.Equal(got, inOrder[1:]) {
		t.Errorf("from the middle of the parts: %q", got)
	}
}

func TestDamagedPartCanStillBeAborted(t *testing.T) {
	opened := openWithUploads(t)
	upload := addUpload(t, opened, "k")
	putPart(t, opened, upload, 1, "good")
	putPart(t, opened, upload, 2, "damaged")
	update(t, opened, func(tx *Tx) error {
		uploads, err := tx.uploads("bucket")
		if err != nil {
			return err
		}
		name := partName("k", upload.ID, 2)
		raw := slices.Clone(uploads.Get(name))
		raw[0] ^= 1
		return uploads.Put(name, raw)
	})
	view(t, opened, func(tx *Tx) error {
		if _, err := tx.Parts("bucket", "k", upload.ID); !errors.Is(err, ErrCorruptRecord) {
			t.Errorf("Parts() = %v, want ErrCorruptRecord", err)
		}
		return nil
	})
	update(t, opened, func(tx *Tx) error {
		released, err := tx.DeleteUpload("bucket", "k", upload.ID)
		if len(released) != 1 || released[0].ID != "good" {
			t.Errorf("released = %v", released)
		}
		return err
	})
	if got := references(t, opened); len(got) != 0 {
		t.Errorf("references = %q", got)
	}
}
