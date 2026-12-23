package index

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"
)

func view(t *testing.T, opened *Index, read func(tx *Tx) error) {
	t.Helper()
	if err := opened.View(read); err != nil {
		t.Fatal(err)
	}
}

func addVersion(t *testing.T, opened *Index, bucket, key string, segments ...Segment) Object {
	t.Helper()
	object := Object{Bucket: bucket, Key: key, Version: Version{ID: "null", Segments: segments}}
	update(t, opened, func(tx *Tx) error { return tx.AddVersion(bucket, key, &object.Version) })
	return object
}

func damageRecord(t *testing.T, opened *Index, object Object) {
	t.Helper()
	update(t, opened, func(tx *Tx) error {
		objects, err := tx.objects(object.Bucket)
		if err != nil {
			return err
		}
		name := versionKey(object.Key, object.Version.Sequence)
		raw := slices.Clone(objects.Get(name))
		raw[0] ^= 1
		return objects.Put(name, raw)
	})
}

func corruptedKeys(t *testing.T, opened *Index) []string {
	t.Helper()
	keys := []string{}
	view(t, opened, func(tx *Tx) error {
		marked, err := tx.Corrupted()
		for _, object := range marked {
			keys = append(keys, object.Bucket+"/"+object.Key)
		}
		return err
	})
	return keys
}

func TestLastScrub(t *testing.T) {
	opened := openIndex(t)
	view(t, opened, func(tx *Tx) error {
		if last, err := tx.LastScrub(); err != nil || last != (Scrub{}) {
			t.Errorf("before the first one: %+v, %v", last, err)
		}
		return nil
	})
	want := Scrub{Finished: time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC), Versions: 3, Corrupt: 1}
	update(t, opened, func(tx *Tx) error { return tx.SaveScrub(want) })
	view(t, opened, func(tx *Tx) error {
		if last, err := tx.LastScrub(); err != nil || last != want {
			t.Errorf("last = %+v, %v", last, err)
		}
		return nil
	})
}

func TestSetCorrupt(t *testing.T) {
	opened := openIndex(t)
	update(t, opened, func(tx *Tx) error { return tx.CreateBucket("bucket", time.Now()) })
	object := addVersion(t, opened, "bucket", "k", Segment{ID: "aa", Size: 1})
	mark := func(object Object, isCorrupt, want bool) {
		t.Helper()
		update(t, opened, func(tx *Tx) error {
			if exists, err := tx.SetCorrupt(object, isCorrupt); err != nil || exists != want {
				t.Errorf("SetCorrupt() = %v, %v, want %v", exists, err, want)
			}
			return nil
		})
	}

	mark(object, true, true)
	if keys := corruptedKeys(t, opened); !slices.Equal(keys, []string{"bucket/k"}) {
		t.Errorf("marked = %q", keys)
	}
	view(t, opened, func(tx *Tx) error {
		latest, err := tx.Latest("bucket", "k")
		if err != nil || !latest.Corrupt || !slices.Equal(latest.Segments, object.Version.Segments) {
			t.Errorf("latest = %+v, %v", latest, err)
		}
		return nil
	})
	mark(object, false, true)
	if keys := corruptedKeys(t, opened); len(keys) != 0 {
		t.Errorf("marked after clearing = %q", keys)
	}

	mark(object, true, true)
	update(t, opened, func(tx *Tx) error { return tx.DeleteVersion("bucket", "k", object.Version) })
	if keys := corruptedKeys(t, opened); len(keys) != 0 {
		t.Errorf("mark survived the version: %q", keys)
	}
	mark(object, true, false)
}

func TestRecreatedBucketReusesTheSequenceButNotTheMark(t *testing.T) {
	opened := openIndex(t)
	update(t, opened, func(tx *Tx) error { return tx.CreateBucket("bucket", time.Now()) })
	old := addVersion(t, opened, "bucket", "k", Segment{ID: "aa", Size: 1})
	update(t, opened, func(tx *Tx) error {
		return errors.Join(tx.DeleteVersion("bucket", "k", old.Version), tx.DeleteBucket("bucket"))
	})
	update(t, opened, func(tx *Tx) error {
		if exists, err := tx.SetCorrupt(old, true); err != nil || exists {
			t.Errorf("without the bucket: %v, %v", exists, err)
		}
		return tx.CreateBucket("bucket", time.Now())
	})
	recreated := addVersion(t, opened, "bucket", "k", Segment{ID: "bb", Size: 1})
	if recreated.Version.Sequence != old.Version.Sequence {
		t.Fatalf("sequence = %d, want %d: the test proves nothing", recreated.Version.Sequence, old.Version.Sequence)
	}
	update(t, opened, func(tx *Tx) error {
		if exists, err := tx.SetCorrupt(old, true); err != nil || exists {
			t.Errorf("SetCorrupt() marked another object: %v, %v", exists, err)
		}
		return nil
	})
}

func TestVersionsAfterVisitsEverythingOnce(t *testing.T) {
	opened := openIndex(t)
	want := []string{}
	for _, bucket := range []string{"aaa", "empty", "zzz"} {
		update(t, opened, func(tx *Tx) error { return tx.CreateBucket(bucket, time.Now()) })
		for number := 0; bucket != "empty" && number < 5; number++ {
			key := fmt.Sprint(number / 2)
			addVersion(t, opened, bucket, key)
			want = append(want, bucket+"/"+key)
		}
	}
	damageRecord(t, opened, addVersion(t, opened, "aaa", "damaged"))

	for limit := 1; limit < 13; limit++ {
		visited, damaged, last, more := []string{}, 0, Position{}, true
		for more {
			view(t, opened, func(tx *Tx) error {
				var page []Object
				var failures []error
				page, failures, last, more = tx.VersionsAfter(last, limit)
				if len(page)+len(failures) > limit {
					t.Errorf("limit %d: page of %d", limit, len(page)+len(failures))
				}
				damaged += len(failures)
				for _, object := range page {
					visited = append(visited, object.Bucket+"/"+object.Key)
				}
				return nil
			})
		}
		if !slices.Equal(visited, want) || damaged != 1 {
			t.Errorf("limit %d: visited %q and %d damaged, want %q and 1", limit, visited, damaged, want)
		}
	}
}

func TestReferences(t *testing.T) {
	opened := openIndex(t)
	update(t, opened, func(tx *Tx) error { return tx.CreateBucket("bucket", time.Now()) })
	object := addVersion(t, opened, "bucket", "k", Segment{ID: "aa"}, Segment{ID: "bb"})
	addVersion(t, opened, "bucket", "marker")
	update(t, opened, func(tx *Tx) error {
		raw, err := encode(map[string]any{"etag": "x", "segs": []Segment{{ID: "cc"}}})
		if err != nil {
			return err
		}
		return tx.bolt.Bucket(uploadsName("bucket")).Put([]byte("upload\x001"), raw)
	})

	found := []string{}
	visit := func(id string) { found = append(found, id) }
	view(t, opened, func(tx *Tx) error { return tx.References(visit) })
	slices.Sort(found)
	if !slices.Equal(found, []string{"aa", "bb", "cc"}) {
		t.Errorf("references = %q", found)
	}

	damageRecord(t, opened, object)
	if err := opened.View(func(tx *Tx) error { return tx.References(visit) }); !errors.Is(err, ErrCorruptRecord) {
		t.Errorf("err = %v, want ErrCorruptRecord", err)
	}
}
