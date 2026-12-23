package store

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/edsuuu/blobyard/internal/blob"
	"github.com/edsuuu/blobyard/internal/core"
	"github.com/edsuuu/blobyard/internal/disk"
	"github.com/edsuuu/blobyard/internal/disk/crashfs"
	"github.com/edsuuu/blobyard/internal/index"
	"go.etcd.io/bbolt"
)

func openWithBucket(t *testing.T) (*Store, string) {
	t.Helper()
	folder := t.TempDir()
	opened := openStore(t, folder)
	if err := opened.CreateBucket("bucket"); err != nil {
		t.Fatal(err)
	}
	return opened, folder
}

func noChecks() (Digest, error) { return Digest{ETag: "etag"}, nil }

func put(t *testing.T, opened *Store, key string, content []byte) Version {
	t.Helper()
	version, err := opened.Put("bucket", key, Version{}, bytes.NewReader(content), noChecks)
	if err != nil {
		t.Fatal(err)
	}
	return version
}

func remove(opened *Store, key string) error {
	_, err := opened.Delete("bucket", key, "")
	return err
}

func get(opened *Store, key string) ([]byte, error) {
	_, reader, err := opened.Get("bucket", key, "")
	if err != nil {
		return nil, err
	}
	defer reader.Close()

	content := []byte{}
	for {
		block, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return content, nil
		}
		if err != nil {
			return content, err
		}
		content = append(content, block...)
	}
}

func filesIn(t *testing.T, folder string) []string {
	t.Helper()
	files := []string{}
	err := filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			files = append(files, entry.Name())
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestPutAndGet(t *testing.T) {
	opened, folder := openWithBucket(t)
	contents := map[string][]byte{"empty": {}, "a": []byte("lower"), "A": []byte("upper"), "a/b": []byte("child")}
	big := make([]byte, 2*blob.BlockSize+9)
	rand.Read(big)
	contents["big"] = big
	for key, content := range contents {
		put(t, opened, key, content)
	}

	if err := opened.Close(); err != nil {
		t.Fatal(err)
	}
	opened = openStore(t, folder)
	for key, content := range contents {
		got, err := get(opened, key)
		if err != nil || !bytes.Equal(got, content) {
			t.Errorf("%s: %d bytes, %v; want %d", key, len(got), err, len(content))
		}
	}
}

func TestOverwriteAndDeleteFreeTheSegment(t *testing.T) {
	opened, folder := openWithBucket(t)
	put(t, opened, "k", []byte("one"))
	second := put(t, opened, "k", []byte("two!"))
	if files := filesIn(t, filepath.Join(folder, "seg")); !slices.Equal(files, []string{second.Segments[0].ID}) {
		t.Errorf("segments after overwrite = %v", files)
	}

	bucket, err := opened.Bucket("bucket")
	if err != nil || bucket.Objects != 1 || bucket.Bytes != 4 {
		t.Errorf("bucket = %+v, %v", bucket, err)
	}

	if err := remove(opened, "k"); err != nil {
		t.Fatal(err)
	}
	if err := remove(opened, "k"); err != nil {
		t.Errorf("deleting a missing key: %v", err)
	}
	if _, err := get(opened, "k"); !errors.Is(err, ErrNoSuchKey) {
		t.Errorf("get after delete: %v", err)
	}
	if files := filesIn(t, filepath.Join(folder, "seg")); len(files) != 0 {
		t.Errorf("segments after delete = %v", files)
	}
}

func TestRefusedPutKeepsTheOldObject(t *testing.T) {
	opened, folder := openWithBucket(t)
	put(t, opened, "k", []byte("one"))
	refusal := errors.New("digest does not match")
	body := strings.NewReader("two")
	verify := func() (Digest, error) {
		if body.Len() != 0 {
			t.Error("verify ran before the end of the body")
		}
		return Digest{}, refusal
	}
	if _, err := opened.Put("bucket", "k", Version{}, body, verify); !errors.Is(err, refusal) {
		t.Errorf("err = %v, want %v", err, refusal)
	}
	if _, err := opened.Put("missing", "k", Version{}, strings.NewReader("x"), noChecks); !errors.Is(err, ErrNoSuchBucket) {
		t.Errorf("err = %v, want ErrNoSuchBucket", err)
	}

	if got, err := get(opened, "k"); err != nil || string(got) != "one" {
		t.Errorf("got %q, %v", got, err)
	}
	if files := filesIn(t, filepath.Join(folder, "tmp")); len(files) != 0 {
		t.Errorf("tmp = %v", files)
	}
	if files := filesIn(t, filepath.Join(folder, "seg")); len(files) != 1 {
		t.Errorf("segments = %v", files)
	}
}

func TestBucketDeletedDuringUpload(t *testing.T) {
	opened, folder := openWithBucket(t)
	verify := func() (Digest, error) { return Digest{}, opened.DeleteBucket("bucket") }
	if _, err := opened.Put("bucket", "k", Version{}, strings.NewReader("x"), verify); !errors.Is(err, ErrNoSuchBucket) {
		t.Errorf("err = %v, want ErrNoSuchBucket", err)
	}
	if files := filesIn(t, filepath.Join(folder, "seg")); len(files) != 0 {
		t.Errorf("segments = %v", files)
	}
}

func TestConcurrentOverwrites(t *testing.T) {
	opened, folder := openWithBucket(t)
	var writers sync.WaitGroup
	for writer := range 16 {
		writers.Go(func() {
			content := bytes.Repeat([]byte{byte(writer)}, 100)
			if _, err := opened.Put("bucket", "k", Version{}, bytes.NewReader(content), noChecks); err != nil {
				t.Error(err)
			}
		})
	}
	writers.Wait()

	got, err := get(opened, "k")
	if err != nil || len(got) != 100 || !bytes.Equal(got, bytes.Repeat(got[:1], 100)) {
		t.Errorf("got %d bytes, %v", len(got), err)
	}
	if files := filesIn(t, filepath.Join(folder, "seg")); len(files) != 1 {
		t.Errorf("%d segments, want 1", len(files))
	}
}

func TestDamagedObjectIsNeverReturned(t *testing.T) {
	opened, folder := openWithBucket(t)
	version := put(t, opened, "k", []byte("content"))
	id := version.Segments[0].ID
	path := filepath.Join(folder, "seg", id[:2], id)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)-35] ^= 1
	writeFile(t, path, string(raw))
	if got, err := get(opened, "k"); !errors.Is(err, blob.ErrCorrupt) || len(got) != 0 {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestList(t *testing.T) {
	opened, _ := openWithBucket(t)
	for _, key := range []string{"b", "a/1", "a/2", "a"} {
		put(t, opened, key, []byte(key))
	}
	listing, err := opened.List("bucket", core.Query{Delimiter: "/", Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if len(listing.Entries) != 2 || listing.Entries[0].Key != "a" || listing.Entries[1].Key != "b" || !slices.Equal(listing.Prefixes, []string{"a/"}) {
		t.Errorf("listing = %+v", listing)
	}
	if _, err := opened.List("missing", core.Query{Limit: 1}); !errors.Is(err, ErrNoSuchBucket) {
		t.Errorf("err = %v, want ErrNoSuchBucket", err)
	}
}

func readSpan(opened *Store, key string, start, length int64) ([]byte, error) {
	_, reader, err := opened.Get("bucket", key, "")
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	reader.Limit(start, length)

	content := []byte{}
	for {
		block, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return content, nil
		}
		if err != nil {
			return content, err
		}
		content = append(content, block...)
	}
}

func TestReadSpanAcrossSegments(t *testing.T) {
	opened, _ := openWithBucket(t)
	whole := []byte{}
	version := Version{ID: nullVersion}
	for number, size := range []int{blob.BlockSize + 5, 0, 7, 2 * blob.BlockSize} {
		content := make([]byte, size)
		rand.Read(content)
		whole = append(whole, content...)
		version.Segments = append(version.Segments, put(t, opened, fmt.Sprint("part", number), content).Segments...)
	}
	version.Size = int64(len(whole))
	if err := opened.index.Batch(func(tx *index.Tx) error { return tx.AddVersion("bucket", "k", &version) }); err != nil {
		t.Fatal(err)
	}

	size := int64(len(whole))
	starts := []int64{0, 1, blob.BlockSize - 1, blob.BlockSize, blob.BlockSize + 5, blob.BlockSize + 11, blob.BlockSize + 12, 2 * blob.BlockSize, size - 1}
	for _, start := range starts {
		for _, length := range []int64{1, 6, 8, blob.BlockSize, blob.BlockSize + 9, size} {
			length = min(length, size-start)
			got, err := readSpan(opened, "k", start, length)
			if err != nil || !bytes.Equal(got, whole[start:start+length]) {
				t.Errorf("start %d, length %d: %d bytes, %v", start, length, len(got), err)
			}
		}
	}
}

func isMarked(t *testing.T, opened *Store, key string) bool {
	t.Helper()
	version, err := opened.Head("bucket", key, "")
	if err != nil {
		t.Fatal(err)
	}
	return version.Corrupt
}

func TestDamageIsMarkedAndDoesNotBlockTheRest(t *testing.T) {
	opened, folder := openWithBucket(t)
	content := make([]byte, 3*blob.BlockSize)
	rand.Read(content)
	path := segmentFile(folder, put(t, opened, "k", content).Segments[0].ID)
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	damaged := bytes.Clone(good)
	damaged[200] ^= 1
	writeFile(t, path, string(damaged))

	last := func() ([]byte, error) { return readSpan(opened, "k", 2*blob.BlockSize, blob.BlockSize) }
	if got, err := last(); err != nil || !bytes.Equal(got, content[2*blob.BlockSize:]) || isMarked(t, opened, "k") {
		t.Errorf("span away from the damage: %d bytes, %v, marked = %v", len(got), err, isMarked(t, opened, "k"))
	}
	if got, err := readSpan(opened, "k", 10, 1); !errors.Is(err, ErrCorrupt) || len(got) != 0 {
		t.Errorf("span over the damage: %d bytes, %v", len(got), err)
	}
	if !isMarked(t, opened, "k") {
		t.Error("the damage was not marked")
	}
	if got, err := last(); err != nil || !bytes.Equal(got, content[2*blob.BlockSize:]) {
		t.Errorf("span away from the damage after the mark: %d bytes, %v", len(got), err)
	}

	writeFile(t, path, string(good))
	if got, err := get(opened, "k"); err != nil || !bytes.Equal(got, content) {
		t.Errorf("restored: %d bytes, %v", len(got), err)
	}
	if !isMarked(t, opened, "k") {
		t.Error("a read cleared the mark")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := get(opened, "k"); !errors.Is(err, ErrCorrupt) {
		t.Errorf("missing segment: %v", err)
	}
}

// TestReadingAReplacedVersionIsNotDamage abre o leitor antes da troca e só lê depois: é a corrida
// entre consultar o índice e abrir o segmento.
func TestReadingAReplacedVersionIsNotDamage(t *testing.T) {
	changes := map[string]func(t *testing.T, opened *Store){
		"overwrite": func(t *testing.T, opened *Store) { put(t, opened, "k", []byte("two")) },
		"delete": func(t *testing.T, opened *Store) {
			if err := remove(opened, "k"); err != nil {
				t.Fatal(err)
			}
		},
		"bucket recreated with the same sequence": func(t *testing.T, opened *Store) {
			if err := errors.Join(remove(opened, "k"), opened.DeleteBucket("bucket"), opened.CreateBucket("bucket")); err != nil {
				t.Fatal(err)
			}
			put(t, opened, "k", []byte("two"))
		},
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			opened, _ := openWithBucket(t)
			put(t, opened, "k", []byte("one"))
			_, reader, err := opened.Get("bucket", "k", "")
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			change(t, opened)
			if _, err := reader.Next(); !errors.Is(err, ErrChanged) {
				t.Errorf("err = %v, want ErrChanged", err)
			}
			if name != "delete" && isMarked(t, opened, "k") {
				t.Error("the new version was marked")
			}
		})
	}
}

// brokenOpen imita falha que não é dano, como falta de descritor de arquivo.
type brokenOpen struct {
	disk.FS
	failure error
}

func (b brokenOpen) Open(string) (disk.File, error) { return nil, b.failure }

func TestOnlyDamageIsMarked(t *testing.T) {
	for _, tt := range []struct {
		failure error
		want    bool
	}{{failure: syscall.EMFILE, want: false}, {failure: syscall.EACCES, want: false}, {failure: syscall.EIO, want: true}} {
		opened, _ := openWithBucket(t)
		put(t, opened, "k", []byte("one"))
		opened.files = brokenOpen{FS: opened.files, failure: tt.failure}
		if _, err := get(opened, "k"); !errors.Is(err, tt.failure) || errors.Is(err, ErrCorrupt) != tt.want {
			t.Errorf("%v: err = %v", tt.failure, err)
		}
		if got := isMarked(t, opened, "k"); got != tt.want {
			t.Errorf("%v: marked = %v", tt.failure, got)
		}
	}
}

func TestReserve(t *testing.T) {
	files := crashfs.New()
	opened := openCrashing(t, files, files, t.TempDir())
	if err := opened.CreateBucket("bucket"); err != nil {
		t.Fatal(err)
	}
	put(t, opened, "old", []byte("old"))
	opened.Reserve = 1000
	const size = 500
	declare := func(free uint64, body io.Reader) error {
		files.SetFree(free)
		_, err := opened.Put("bucket", "k", Version{Size: size}, body, noChecks)
		return err
	}

	body := bytes.NewReader(make([]byte, size))
	if err := declare(1000+size-1, body); !errors.Is(err, ErrNoSpace) {
		t.Errorf("one byte below the reserve: %v", err)
	}
	if body.Len() != size {
		t.Errorf("%d bytes were read before the refusal", size-body.Len())
	}
	if err := declare(1000+size, body); err != nil {
		t.Errorf("exactly the reserve: %v", err)
	}
	if err := declare(0, body); !errors.Is(err, ErrNoSpace) {
		t.Errorf("full disk: %v", err)
	}
	if err := remove(opened, "old"); err != nil {
		t.Errorf("delete with a full disk: %v", err)
	}

	// Outro processo enche o disco no meio do envio.
	opened.Reserve = 0
	if err := declare(size, bytes.NewReader(make([]byte, size))); !errors.Is(err, ErrNoSpace) {
		t.Errorf("disk that fills up during the upload: %v", err)
	}
	if left, err := files.ReadDir("tmp"); err != nil || len(left) != 0 {
		t.Errorf("%d files left in tmp, %v", len(left), err)
	}
}

func TestCommitErrorKeepsEverySegmentAndSuspendsWrites(t *testing.T) {
	failure := errors.New("fsync failed")
	// O bbolt pode devolver erro com a transação gravada ou sem ela.
	type change = func(tx *bbolt.Tx) error
	brokenCommits := map[string]func(commit func(change) error, wanted change) error{
		"written":     func(commit func(change) error, wanted change) error { return errors.Join(commit(wanted), failure) },
		"not written": func(func(change) error, change) error { return failure },
	}
	for name, broken := range brokenCommits {
		t.Run(name, func(t *testing.T) {
			opened, folder := openWithBucket(t)
			one := put(t, opened, "k", []byte("one"))
			put(t, opened, "other", []byte("other"))
			commit := opened.index.Commit
			opened.index.Commit = func(wanted func(tx *bbolt.Tx) error) error { return broken(commit, wanted) }

			if _, err := opened.Put("bucket", "k", Version{}, strings.NewReader("two"), noChecks); !errors.Is(err, failure) {
				t.Errorf("err = %v, want %v", err, failure)
			}
			opened.index.Commit = commit
			body := strings.NewReader("three")
			if _, err := opened.Put("bucket", "k", Version{}, body, noChecks); !errors.Is(err, ErrSuspended) || body.Len() != 5 {
				t.Errorf("next put: %v, %d bytes left to read", err, body.Len())
			}
			for _, err := range []error{remove(opened, "other"), opened.CreateBucket("novo"), opened.DeleteBucket("bucket")} {
				if !errors.Is(err, ErrSuspended) {
					t.Errorf("err = %v, want ErrSuspended", err)
				}
			}
			if got, err := get(opened, "other"); err != nil || string(got) != "other" {
				t.Errorf("read while suspended: %q, %v", got, err)
			}
			if _, err := opened.collectOrphans(time.Now().Add(time.Hour)); !errors.Is(err, ErrSuspended) {
				t.Errorf("collection while suspended: %v", err)
			}
			if files := filesIn(t, filepath.Join(folder, "seg")); len(files) != 3 || !slices.Contains(files, one.Segments[0].ID) {
				t.Errorf("segments = %v", files)
			}

			if err := opened.Close(); err != nil {
				t.Fatal(err)
			}
			opened = openStore(t, folder)
			got, err := get(opened, "k")
			want := map[string]string{"written": "two", "not written": "one"}[name]
			if err != nil || string(got) != want {
				t.Errorf("after reopening: %q, %v, want %q", got, err, want)
			}
			put(t, opened, "k", []byte("four"))
		})
	}
}

// TestSuspensionReachesAWriteAlreadyInProgress cobre quem passou da primeira conferência e estava
// recebendo o corpo quando outro commit falhou.
func TestSuspensionReachesAWriteAlreadyInProgress(t *testing.T) {
	opened, folder := openWithBucket(t)
	verify := func() (Digest, error) {
		commit := opened.index.Commit
		opened.index.Commit = func(func(tx *bbolt.Tx) error) error { return errors.New("fsync failed") }
		if err := opened.CreateBucket("novo"); err == nil {
			t.Error("the broken commit worked")
		}
		opened.index.Commit = commit
		return Digest{}, nil
	}
	if _, err := opened.Put("bucket", "k", Version{}, strings.NewReader("x"), verify); !errors.Is(err, ErrSuspended) {
		t.Errorf("err = %v, want ErrSuspended", err)
	}
	if files := filesIn(t, filepath.Join(folder, "seg")); len(files) != 0 {
		t.Errorf("segments = %v", files)
	}
}

func TestPublishedSegmentIsInFlightUntilTheCommit(t *testing.T) {
	opened, folder := openWithBucket(t)
	commit := opened.index.Commit
	opened.index.Commit = func(change func(tx *bbolt.Tx) error) error {
		ids := filesIn(t, filepath.Join(folder, "seg"))
		if len(ids) != 1 {
			t.Fatalf("segments before the commit = %v", ids)
		}
		age(t, folder, ids...)
		if candidates, err := opened.orphanCandidates(time.Now()); err != nil || len(candidates) != 0 {
			t.Errorf("candidates before the commit = %v, %v", candidates, err)
		}
		return commit(change)
	}
	put(t, opened, "k", []byte("x"))
	if candidates, err := opened.orphanCandidates(time.Now()); err != nil || len(candidates) != 1 {
		t.Errorf("candidates after the commit = %v, %v", candidates, err)
	}
}
