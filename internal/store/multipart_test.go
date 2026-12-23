package store

import (
	"bytes"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edsuuu/blobyard/internal/core"
	"github.com/edsuuu/blobyard/internal/index"
	"go.etcd.io/bbolt"
)

func createUpload(t *testing.T, opened *Store, key, algorithm string) Upload {
	t.Helper()
	upload, err := opened.CreateUpload("bucket", Upload{Key: key, Algorithm: algorithm, Metadata: map[string]string{"dono": "x"}})
	if err != nil {
		t.Fatal(err)
	}
	return upload
}

func digestOf(content []byte) func() (Digest, error) {
	etag := md5.Sum(content)
	checksum := core.NewChecksum("crc32")
	checksum.Write(content)
	return func() (Digest, error) {
		return Digest{
			ETag:      hex.EncodeToString(etag[:]),
			Checksums: map[string]string{"crc32": base64.StdEncoding.EncodeToString(checksum.Sum(nil))},
		}, nil
	}
}

func putPart(t *testing.T, opened *Store, key, uploadID string, number int, content []byte) Part {
	t.Helper()
	part, err := opened.PutPart("bucket", key, uploadID, number, int64(len(content)), bytes.NewReader(content), digestOf(content))
	if err != nil {
		t.Fatal(err)
	}
	return part
}

func completed(part Part) CompletedPart {
	return CompletedPart{Number: part.Number, ETag: part.ETag, Checksums: part.Checksums}
}

func segmentsIn(t *testing.T, folder string) []string {
	t.Helper()
	files := filesIn(t, filepath.Join(folder, "seg"))
	slices.Sort(files)
	return files
}

func TestCompletePointsToThePartsAndDropsTheRest(t *testing.T) {
	opened, folder := openWithBucket(t)
	put(t, opened, "k", []byte("old"))
	upload := createUpload(t, opened, "k", "crc32")
	big, last := bytes.Repeat([]byte("a"), minPartSize), []byte("end")
	putPart(t, opened, "k", upload.ID, 7, []byte("sent twice"))
	first, third := putPart(t, opened, "k", upload.ID, 7, big), putPart(t, opened, "k", upload.ID, 10000, last)
	putPart(t, opened, "k", upload.ID, 8, []byte("left out"))
	if files := segmentsIn(t, folder); len(files) != 4 {
		t.Errorf("%d segments before the completion, want 4: the replaced part has to go", len(files))
	}
	if got, err := get(opened, "k"); err != nil || string(got) != "old" {
		t.Errorf("before the completion: %q, %v", got, err)
	}

	wanted := Completion{Parts: []CompletedPart{completed(first), completed(third)}}
	version, err := opened.CompleteUpload("bucket", "k", upload.ID, wanted)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{first.Segments[0].ID, third.Segments[0].ID}
	slices.Sort(want)
	if files := segmentsIn(t, folder); !slices.Equal(files, want) {
		t.Errorf("segments = %q, want the ones of the two parts %q", files, want)
	}
	if got, err := get(opened, "k"); err != nil || !bytes.Equal(got, slices.Concat(big, last)) {
		t.Errorf("content = %d bytes, %v", len(got), err)
	}
	if version.Metadata["dono"] != "x" || version.Size != minPartSize+3 || ChecksumTypeOf(version.Checksums["crc32"]) != ChecksumComposite {
		t.Errorf("version = %+v", version)
	}
	if bucket, err := opened.Bucket("bucket"); err != nil || bucket.Objects != 1 || bucket.Bytes != minPartSize+3 {
		t.Errorf("bucket = %+v, %v", bucket, err)
	}
	if _, err := opened.CompleteUpload("bucket", "k", upload.ID, wanted); !errors.Is(err, ErrNoSuchUpload) {
		t.Errorf("second completion = %v, want ErrNoSuchUpload", err)
	}
	if _, err := opened.PutPart("bucket", "k", upload.ID, 1, 1, bytes.NewReader([]byte("x")), noChecks); !errors.Is(err, ErrNoSuchUpload) {
		t.Errorf("part after the completion = %v, want ErrNoSuchUpload", err)
	}
}

func TestRefusedCompletionChangesNothing(t *testing.T) {
	opened, folder := openWithBucket(t)
	put(t, opened, "k", []byte("old"))
	upload := createUpload(t, opened, "k", "crc32")
	big := bytes.Repeat([]byte("a"), minPartSize)
	one := completed(putPart(t, opened, "k", upload.ID, 1, big))
	two := completed(putPart(t, opened, "k", upload.ID, 2, big))
	small := completed(putPart(t, opened, "k", upload.ID, 3, []byte("small")))
	four := completed(putPart(t, opened, "k", upload.ID, 4, []byte("end")))
	before := segmentsIn(t, folder)

	wrongETag, wrongChecksum, missing := one, one, one
	wrongETag.ETag = two.ETag[:31] + "x"
	wrongChecksum.Checksums = map[string]string{"crc32": "AAAAAA=="}
	missing.Number = 9
	size := int64(1)
	tests := map[string]struct {
		wanted Completion
		want   error
	}{
		"out of order":          {Completion{Parts: []CompletedPart{two, one}}, ErrPartOrder},
		"small part first":      {Completion{Parts: []CompletedPart{small, one}}, ErrPartOrder},
		"same part twice":       {Completion{Parts: []CompletedPart{one, one}}, ErrPartOrder},
		"part number zero":      {Completion{Parts: []CompletedPart{{}}}, ErrPartOrder},
		"wrong etag":            {Completion{Parts: []CompletedPart{wrongETag, two}}, ErrInvalidPart},
		"wrong part checksum":   {Completion{Parts: []CompletedPart{wrongChecksum, two}}, ErrInvalidPart},
		"part never sent":       {Completion{Parts: []CompletedPart{two, missing}}, ErrInvalidPart},
		"small part in between": {Completion{Parts: []CompletedPart{one, small, four}}, ErrPartTooSmall},
		"size":                  {Completion{Parts: []CompletedPart{one}, Size: &size}, ErrSizeMismatch},
		"object checksum":       {Completion{Parts: []CompletedPart{one}, Checksums: map[string]string{"crc32": "AAAAAA==-1"}}, ErrChecksumMismatch},
		"another algorithm":     {Completion{Parts: []CompletedPart{one}, Checksums: map[string]string{"sha256": "AAAAAA=="}}, ErrChecksumUnknown},
		"another checksum type": {Completion{Parts: []CompletedPart{one}, ChecksumType: ChecksumFullObject}, ErrChecksumUnknown},
		"key already exists":    {Completion{Parts: []CompletedPart{one}, IsOnlyNew: true}, core.ErrPreconditionFailed},
	}
	for name, tt := range tests {
		if _, err := opened.CompleteUpload("bucket", "k", upload.ID, tt.wanted); !errors.Is(err, tt.want) {
			t.Errorf("%s: err = %v, want %v", name, err, tt.want)
		}
	}
	if after := segmentsIn(t, folder); !slices.Equal(after, before) {
		t.Errorf("segments changed from %q to %q", before, after)
	}
	if got, err := get(opened, "k"); err != nil || string(got) != "old" {
		t.Errorf("k = %d bytes, %v", len(got), err)
	}
	if _, err := opened.CompleteUpload("bucket", "k", upload.ID, Completion{Parts: []CompletedPart{one, two, small}}); err != nil {
		t.Errorf("the right completion after the refusals: %v", err)
	}
}

func TestCompleteCreatesAVersion(t *testing.T) {
	opened, _ := openWithBucket(t)
	if err := opened.SetVersioning("bucket", core.VersioningEnabled); err != nil {
		t.Fatal(err)
	}
	old := put(t, opened, "k", []byte("old"))
	upload := createUpload(t, opened, "k", "")
	part := putPart(t, opened, "k", upload.ID, 1, []byte("new"))
	version, err := opened.CompleteUpload("bucket", "k", upload.ID, Completion{Parts: []CompletedPart{completed(part)}})
	if err != nil || version.ID == old.ID || version.ID == nullVersion {
		t.Fatalf("version = %+v, %v", version, err)
	}
	if _, reader, err := opened.Get("bucket", "k", old.ID); err != nil {
		t.Error(err)
	} else if content, err := io.ReadAll(reader); err != nil || string(content) != "old" {
		t.Errorf("old version = %q, %v", content, err)
	}
	if len(version.Checksums) != 0 {
		t.Errorf("checksums = %v, want none: the upload did not ask for one", version.Checksums)
	}
}

func TestAbortFreesTheDisk(t *testing.T) {
	opened, folder := openWithBucket(t)
	put(t, opened, "k", []byte("old"))
	before := segmentsIn(t, folder)
	upload := createUpload(t, opened, "k", "")
	putPart(t, opened, "k", upload.ID, 1, []byte("one"))
	putPart(t, opened, "k", upload.ID, 2, []byte("two"))
	if err := opened.DeleteBucket("bucket"); !errors.Is(err, ErrBucketNotEmpty) {
		t.Errorf("DeleteBucket() = %v", err)
	}
	if err := opened.AbortUpload("bucket", "k", upload.ID); err != nil {
		t.Fatal(err)
	}
	if after := segmentsIn(t, folder); !slices.Equal(after, before) {
		t.Errorf("segments = %q, want %q", after, before)
	}
	if err := opened.AbortUpload("bucket", "k", upload.ID); !errors.Is(err, ErrNoSuchUpload) {
		t.Errorf("second abort = %v, want ErrNoSuchUpload", err)
	}
}

// TestPartArrivesAfterTheAbort cobre a parte cujo corpo ainda estava chegando: ela não pode ficar no
// disco sem dono.
func TestPartArrivesAfterTheAbort(t *testing.T) {
	opened, folder := openWithBucket(t)
	upload := createUpload(t, opened, "k", "")
	verify := func() (Digest, error) { return Digest{}, opened.AbortUpload("bucket", "k", upload.ID) }
	if _, err := opened.PutPart("bucket", "k", upload.ID, 1, 1, bytes.NewReader([]byte("x")), verify); !errors.Is(err, ErrNoSuchUpload) {
		t.Errorf("err = %v, want ErrNoSuchUpload", err)
	}
	if files := segmentsIn(t, folder); len(files) != 0 {
		t.Errorf("segments = %q", files)
	}
}

func TestUncertainCompletionKeepsEverySegment(t *testing.T) {
	opened, folder := openWithBucket(t)
	put(t, opened, "k", []byte("old"))
	upload := createUpload(t, opened, "k", "")
	part := putPart(t, opened, "k", upload.ID, 1, []byte("new"))
	putPart(t, opened, "k", upload.ID, 2, []byte("left out"))
	before := segmentsIn(t, folder)
	commit := opened.index.Commit
	opened.index.Commit = func(change func(tx *bbolt.Tx) error) error {
		return errors.Join(commit(change), errors.New("fsync failed"))
	}
	wanted := Completion{Parts: []CompletedPart{completed(part)}}
	if _, err := opened.CompleteUpload("bucket", "k", upload.ID, wanted); !errors.Is(err, index.ErrUncertain) {
		t.Errorf("err = %v, want ErrUncertain", err)
	}
	if after := segmentsIn(t, folder); !slices.Equal(after, before) {
		t.Errorf("segments = %q, want %q", after, before)
	}
}

func TestStaleUploads(t *testing.T) {
	opened, folder := openWithBucket(t)
	stale, active := createUpload(t, opened, "a", ""), createUpload(t, opened, "b", "")
	putPart(t, opened, "a", stale.ID, 1, []byte("x"))
	putPart(t, opened, "b", active.ID, 1, []byte("y"))
	time.Sleep(10 * time.Millisecond)
	limit := time.Now()
	kept := putPart(t, opened, "b", active.ID, 2, []byte("z"))

	if isAborted, err := opened.abortIfStale("bucket", active, limit); err != nil || isAborted {
		t.Errorf("an upload that just received a part was aborted: %v, %v", isAborted, err)
	}
	if aborted, err := opened.AbortStaleUploads(limit); err != nil || aborted != 1 {
		t.Errorf("AbortStaleUploads() = %d, %v, want 1", aborted, err)
	}
	if isAborted, err := opened.abortIfStale("bucket", stale, limit); err != nil || isAborted {
		t.Errorf("an upload that is already gone: %v, %v", isAborted, err)
	}
	if files := segmentsIn(t, folder); len(files) != 2 || !slices.Contains(files, kept.Segments[0].ID) {
		t.Errorf("segments = %q", files)
	}
	if _, parts, err := opened.Parts("bucket", "b", active.ID); err != nil || len(parts) != 2 {
		t.Errorf("active upload: %v, %v", parts, err)
	}
}

// TestCompleteOldPartsDuringTheCollection conclui partes de dois dias atrás, que a data não protege da
// coleta, enquanto ela roda sem parar. Cada volta espera uma coleta inteira com o envio ainda aberto, e o
// Complete cai em um ponto qualquer da seguinte.
func TestCompleteOldPartsDuringTheCollection(t *testing.T) {
	const rounds = 50
	opened, folder := openWithBucket(t)
	stop, stopped := make(chan struct{}), make(chan struct{})
	var collections atomic.Int64
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			default:
			}
			if removed, err := opened.CollectOrphans(); removed != 0 || err != nil {
				t.Errorf("CollectOrphans() = %d, %v", removed, err)
			}
			collections.Add(1)
		}
	}()

	contents := map[string][]byte{}
	for round := range rounds {
		key := fmt.Sprint("k", round)
		first := bytes.Repeat([]byte{byte(round)}, minPartSize)
		last := []byte(key)
		upload := createUpload(t, opened, key, "crc32")
		one, two := putPart(t, opened, key, upload.ID, 1, first), putPart(t, opened, key, upload.ID, 2, last)
		age(t, folder, one.Segments[0].ID, two.Segments[0].ID)
		for started := collections.Load(); collections.Load() < started+2; {
			time.Sleep(100 * time.Microsecond)
		}
		wanted := Completion{Parts: []CompletedPart{completed(one), completed(two)}}
		if _, err := opened.CompleteUpload("bucket", key, upload.ID, wanted); err != nil {
			t.Fatal(err)
		}
		contents[key] = slices.Concat(first, last)
	}
	close(stop)
	<-stopped
	for key, want := range contents {
		if got, err := get(opened, key); err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s = %d bytes, %v", key, len(got), err)
		}
	}
	if files := segmentsIn(t, folder); len(files) != 2*rounds {
		t.Errorf("%d segments, want %d", len(files), 2*rounds)
	}
	t.Logf("%d collections during %d completions", collections.Load(), rounds)
}
