package scrub

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/edsuuu/blobyard/internal/blob"
	"github.com/edsuuu/blobyard/internal/store"
	"go.etcd.io/bbolt"
)

func openStore(t *testing.T) (*store.Store, string) {
	t.Helper()
	folder := t.TempDir()
	objects, err := store.Open(folder)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { objects.Close() })
	if err := objects.CreateBucket("bucket"); err != nil {
		t.Fatal(err)
	}
	return objects, folder
}

func put(t *testing.T, objects *store.Store, folder, key, content string) (path string) {
	t.Helper()
	version, err := objects.Put("bucket", key, store.Version{}, strings.NewReader(content), func() (store.Digest, error) { return store.Digest{}, nil })
	if err != nil {
		t.Fatal(err)
	}
	id := version.Segments[0].ID
	return filepath.Join(folder, "seg", id[:2], id)
}

func isMarked(t *testing.T, objects *store.Store, key string) bool {
	t.Helper()
	version, err := objects.Head("bucket", key, "")
	if err != nil {
		t.Fatal(err)
	}
	return version.Corrupt
}

func wantResult(t *testing.T, objects *store.Store, want store.Scrub) {
	t.Helper()
	if err := verify(t.Context(), objects, time.Hour); err != nil {
		t.Fatal(err)
	}
	got, err := objects.LastScrub()
	if err != nil || got.Finished.IsZero() {
		t.Fatalf("last = %+v, %v", got, err)
	}
	got.Finished = time.Time{}
	if got != want {
		t.Errorf("result = %+v, want %+v", got, want)
	}
}

func TestVerifyMarksAndClears(t *testing.T) {
	objects, folder := openStore(t)
	put(t, objects, folder, "vazio", "")
	put(t, objects, folder, "good", "good")
	path := put(t, objects, folder, "damaged", strings.Repeat("a", 2*blob.BlockSize+1))
	missing := put(t, objects, folder, "missing", "missing")
	wantResult(t, objects, store.Scrub{Versions: 4})

	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	damaged := bytes.Clone(good)
	damaged[len(damaged)-40] ^= 1
	if err := errors.Join(os.WriteFile(path, damaged, 0o600), os.Rename(missing, missing+".away")); err != nil {
		t.Fatal(err)
	}
	wantResult(t, objects, store.Scrub{Versions: 4, Corrupt: 2})
	if !isMarked(t, objects, "damaged") || !isMarked(t, objects, "missing") || isMarked(t, objects, "good") {
		t.Error("the marks are not on the damaged versions only")
	}
	wantResult(t, objects, store.Scrub{Versions: 4, Corrupt: 2})

	if err := errors.Join(os.WriteFile(path, good, 0o600), os.Rename(missing+".away", missing)); err != nil {
		t.Fatal(err)
	}
	wantResult(t, objects, store.Scrub{Versions: 4})
	if isMarked(t, objects, "damaged") || isMarked(t, objects, "missing") {
		t.Error("the marks survived the repair")
	}
}

func TestVerifyCollectsOrphans(t *testing.T) {
	objects, folder := openStore(t)
	put(t, objects, folder, "k", "x")
	orphan := filepath.Join(folder, "seg", "ab", "ab000000000000000000000000000000")
	if err := os.WriteFile(orphan, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	wantResult(t, objects, store.Scrub{Versions: 1})
	old := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(orphan, old, old); err != nil {
		t.Fatal(err)
	}
	wantResult(t, objects, store.Scrub{Versions: 1, Orphans: 1})
}

func TestVerifyAbortsStaleUploads(t *testing.T) {
	objects, folder := openStore(t)
	upload, err := objects.CreateUpload("bucket", store.Upload{Key: "k"})
	if err != nil {
		t.Fatal(err)
	}
	digest := func() (store.Digest, error) { return store.Digest{}, nil }
	if _, err := objects.PutPart("bucket", "k", upload.ID, 1, 1, strings.NewReader("x"), digest); err != nil {
		t.Fatal(err)
	}
	files := func() int {
		found, err := filepath.Glob(filepath.Join(folder, "seg", "*", "*"))
		if err != nil {
			t.Fatal(err)
		}
		return len(found)
	}

	wantResult(t, objects, store.Scrub{})
	if err := verify(t.Context(), objects, 0); err != nil || files() != 1 {
		t.Fatalf("with the expiry off: %v, %d files", err, files())
	}
	if err := verify(t.Context(), objects, time.Nanosecond); err != nil {
		t.Fatal(err)
	}
	last, err := objects.LastScrub()
	if err != nil || last.Uploads != 1 || files() != 0 {
		t.Errorf("last = %+v, %v; %d files in seg", last, err, files())
	}
	if _, err := objects.Upload("bucket", "k", upload.ID); !errors.Is(err, store.ErrNoSuchUpload) {
		t.Errorf("err = %v, want ErrNoSuchUpload", err)
	}
}

func TestVerifyStopsWithTheContext(t *testing.T) {
	objects, folder := openStore(t)
	put(t, objects, folder, "k", "x")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := verify(ctx, objects, time.Hour); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if last, err := objects.LastScrub(); err != nil || !last.Finished.IsZero() {
		t.Errorf("an interrupted round was recorded: %+v, %v", last, err)
	}
}

func TestIsDue(t *testing.T) {
	const interval = time.Hour
	for ago, want := range map[time.Duration]bool{0: false, 59 * time.Minute: false, 61 * time.Minute: true, -time.Minute: true} {
		if got := isDue(time.Now().Add(-ago), interval); got != want {
			t.Errorf("%v ago: due = %v, want %v", ago, got, want)
		}
	}
	if !isDue(time.Time{}, interval) {
		t.Error("never verified is not due")
	}
}

func TestVerifySurvivesAPanicInTheIndex(t *testing.T) {
	objects, _ := openStore(t)
	objects.Index().Commit = func(func(tx *bbolt.Tx) error) error { panic("damaged page") }
	if err := verify(t.Context(), objects, time.Hour); err == nil || !strings.Contains(err.Error(), "damaged page") {
		t.Errorf("err = %v", err)
	}
}

func TestRunWaitsForTheInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		objects, _ := openStore(t)
		ctx, cancel := context.WithCancel(t.Context())
		stopped := make(chan struct{})
		go func() {
			Run(ctx, objects, 3*time.Hour, time.Hour)
			close(stopped)
		}()
		finished := func() time.Time {
			last, err := objects.LastScrub()
			if err != nil {
				t.Fatal(err)
			}
			return last.Finished
		}

		time.Sleep(time.Second)
		first := finished()
		if first.IsZero() {
			t.Fatal("no verification at the start")
		}
		time.Sleep(3*time.Hour - time.Minute)
		if !finished().Equal(first) {
			t.Error("verified again before the interval")
		}
		time.Sleep(2 * time.Minute)
		if finished().Equal(first) {
			t.Error("did not verify after the interval")
		}
		cancel()
		<-stopped
	})
}

func TestRunDoesNotRepeatAFailedRoundEveryMinute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		objects, _ := openStore(t)
		rounds := 0
		objects.Index().Commit = func(func(tx *bbolt.Tx) error) error {
			rounds++
			panic("damaged page")
		}
		ctx, cancel := context.WithCancel(t.Context())
		stopped := make(chan struct{})
		go func() {
			Run(ctx, objects, 3*time.Hour, time.Hour)
			close(stopped)
		}()
		time.Sleep(2 * time.Hour)
		cancel()
		<-stopped
		if rounds != 1 {
			t.Errorf("%d rounds in two hours, want 1", rounds)
		}
	})
}
