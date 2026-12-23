package s3api

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/edsuuu/blobyard/internal/blob"
	"github.com/edsuuu/blobyard/internal/store"
	"go.etcd.io/bbolt"
)

const (
	quickText   = "123456789"
	quickMD5    = "JfnnlDI7RTiF9RgfG2JNCw=="
	quickETag   = `"25f9e794323b453885f5181f1b624d0b"`
	quickSHA256 = "FeKw08M4keuw8e9gnsQZQgwg4yDOlMZfvIwzEkSOsiU="
)

func TestObjectLifeCycle(t *testing.T) {
	server := newTestServer(t)
	server.createBucket("bucket")
	answer := server.send(testRequest{method: "PUT", target: "/bucket/k", body: quickText, headers: map[string]string{
		"Content-Type": "text/plain", "Cache-Control": "no-store", "X-Amz-Meta-Dono": "ação", "X-Amz-Acl": "private",
	}})
	answer.wantStatus(t, http.StatusOK)
	if answer.header.Get("ETag") != quickETag {
		t.Errorf("ETag = %s", answer.header.Get("ETag"))
	}

	for _, method := range []string{"GET", "HEAD"} {
		answer := server.send(testRequest{method: method, target: "/bucket/k"})
		answer.wantStatus(t, http.StatusOK)
		wanted := map[string]string{
			"ETag": quickETag, "Content-Length": "9", "Content-Type": "text/plain", "Cache-Control": "no-store", "X-Amz-Meta-Dono": "ação",
		}
		for name, value := range wanted {
			if got := answer.header.Get(name); got != value {
				t.Errorf("%s: %s = %q, want %q", method, name, got, value)
			}
		}
		if answer.header.Get("Last-Modified") == "" {
			t.Errorf("%s without Last-Modified", method)
		}
	}
	server.wantContent("/bucket/k", quickText)

	server.send(testRequest{method: "DELETE", target: "/bucket/k"}).wantStatus(t, http.StatusNoContent)
	server.send(testRequest{method: "DELETE", target: "/bucket/k"}).wantStatus(t, http.StatusNoContent)
	server.send(testRequest{method: "GET", target: "/bucket/k"}).wantError(t, errNoSuchKey)
	server.send(testRequest{method: "HEAD", target: "/bucket/k"}).wantStatus(t, http.StatusNotFound)
	server.send(testRequest{method: "PUT", target: "/nada/k", body: "x"}).wantError(t, errNoSuchBucket)
}

// TestMetadataNameGoesOutInLowerCase olha o mapa cru: http.Header.Get não distingue maiúsculas, mas
// clientes como o botocore devolvem o nome com a grafia recebida.
func TestMetadataNameGoesOutInLowerCase(t *testing.T) {
	headers := http.Header{}
	describe(headers, store.Version{Metadata: map[string]string{"dono": "x"}})
	if got := headers["x-amz-meta-dono"]; !slices.Equal(got, []string{"x"}) {
		t.Errorf("x-amz-meta-dono = %q in %v", got, headers)
	}
}

func TestKeysDifferByCaseAndNesting(t *testing.T) {
	server := newTestServer(t)
	server.createBucket("bucket")
	targets := []string{"/bucket/a", "/bucket/A", "/bucket/a/b", "/bucket/com%20espa%C3%A7o%20%2B%20100%25", "/bucket/vazio"}
	for _, target := range targets {
		server.put(target, strings.TrimSuffix(target, "/bucket/vazio"))
	}
	for _, target := range targets {
		server.wantContent(target, strings.TrimSuffix(target, "/bucket/vazio"))
	}
}

func TestDeclaredDigestsAreChecked(t *testing.T) {
	server := newTestServer(t)
	server.createBucket("bucket")
	server.put("/bucket/k", "old")

	// Valores de referência de cada algoritmo para "123456789".
	good := map[string]string{
		"Content-Md5":              quickMD5,
		"X-Amz-Checksum-Crc32":     "y/Q5Jg==",
		"X-Amz-Checksum-Crc32c":    "4waSgw==",
		"X-Amz-Checksum-Crc64nvme": "rosUhgp5mIg=",
		"X-Amz-Checksum-Sha1":      "98O8HYCOBHMq32eZZczDTKeuNEE=",
		"X-Amz-Checksum-Sha256":    quickSHA256,
	}
	for name, value := range good {
		t.Run(name, func(t *testing.T) {
			server.send(testRequest{method: "PUT", target: "/bucket/k", body: "12345678x", headers: map[string]string{name: value}}).
				wantError(t, errBadDigest)
			server.send(testRequest{method: "PUT", target: "/bucket/k", body: quickText, headers: map[string]string{name: "AAAA"}}).
				wantError(t, errInvalidDigest)
			server.wantContent("/bucket/k", "old")

			answer := server.send(testRequest{method: "PUT", target: "/bucket/ok", body: quickText, headers: map[string]string{name: value}})
			answer.wantStatus(t, http.StatusOK)
			if name != "Content-Md5" && answer.header.Get(name) != value {
				t.Errorf("answer %s = %q", name, answer.header.Get(name))
			}
		})
	}

	server.send(testRequest{method: "PUT", target: "/bucket/k", body: quickText, headers: map[string]string{"X-Amz-Content-Sha256": sha256Hex("other")}}).
		wantError(t, errXAmzContentSHA256Mismatch)
	server.wantContent("/bucket/k", "old")
	server.send(testRequest{method: "PUT", target: "/bucket/k", body: quickText, headers: map[string]string{"X-Amz-Content-Sha256": "UNSIGNED-PAYLOAD"}}).
		wantStatus(t, http.StatusOK)
	server.wantContent("/bucket/k", quickText)
}

func TestBodyWithoutLength(t *testing.T) {
	server := newTestServer(t)
	server.createBucket("bucket")
	server.send(testRequest{method: "PUT", target: "/bucket/k", body: "x", tamper: func(r *http.Request) { r.ContentLength = -1 }}).
		wantError(t, errMissingContentLength)
}

func TestDamagedObjectIsNeverDelivered(t *testing.T) {
	server := newTestServer(t)
	server.createBucket("bucket")
	content := strings.Repeat("a", 2*blob.BlockSize)

	server.put("/bucket/k", content)
	path := onlySegment(t, server.folder)
	damage(t, path, 200)
	server.send(testRequest{method: "GET", target: "/bucket/k"}).wantError(t, errInternal)

	damage(t, path, 200)
	server.wantContent("/bucket/k", content)

	damage(t, path, 200+blob.BlockSize)
	answer, err := server.try(testRequest{method: "GET", target: "/bucket/k"})
	if err == nil {
		t.Errorf("damaged object delivered as complete: status %d, %d bytes", answer.status, len(answer.body))
	}
	if !strings.HasPrefix(content, answer.body) {
		t.Error("damaged bytes delivered")
	}
}

func TestRange(t *testing.T) {
	server := newTestServer(t)
	server.createBucket("bucket")
	server.put("/bucket/k", quickText)
	server.put("/bucket/vazio", "")
	tests := []struct {
		target       string
		headers      map[string]string
		status       int
		body         string
		contentRange string
	}{
		{target: "/bucket/k", headers: map[string]string{"Range": "bytes=2-4"}, status: 206, body: "345", contentRange: "bytes 2-4/9"},
		{target: "/bucket/k", headers: map[string]string{"Range": "bytes=-2"}, status: 206, body: "89", contentRange: "bytes 7-8/9"},
		{target: "/bucket/k", headers: map[string]string{"Range": "bytes=0-1,4-5"}, status: 200, body: quickText},
		{target: "/bucket/k", headers: map[string]string{"Range": "bytes=2-4", "If-Range": `"outro"`}, status: 200, body: quickText},
		{target: "/bucket/k", headers: map[string]string{"Range": "bytes=2-4", "If-Range": quickETag}, status: 206, body: "345", contentRange: "bytes 2-4/9"},
		{target: "/bucket/k", headers: map[string]string{"Range": "bytes=9-"}, status: 416, contentRange: "bytes */9"},
		{target: "/bucket/vazio", headers: map[string]string{"Range": "bytes=0-"}, status: 416, contentRange: "bytes */0"},
	}
	for _, tt := range tests {
		for _, method := range []string{"GET", "HEAD"} {
			t.Run(fmt.Sprint(method, tt.target, tt.headers), func(t *testing.T) {
				answer := server.send(testRequest{method: method, target: tt.target, headers: tt.headers})
				answer.wantStatus(t, tt.status)
				if got := answer.header.Get("Content-Range"); got != tt.contentRange {
					t.Errorf("Content-Range = %q, want %q", got, tt.contentRange)
				}
				if tt.status == http.StatusRequestedRangeNotSatisfiable {
					return
				}
				if got := answer.header.Get("Content-Length"); got != fmt.Sprint(len(tt.body)) {
					t.Errorf("Content-Length = %s, want %d", got, len(tt.body))
				}
				if method == "GET" && answer.body != tt.body {
					t.Errorf("body = %q, want %q", answer.body, tt.body)
				}
			})
		}
	}
	server.send(testRequest{method: "GET", target: "/bucket/k", headers: map[string]string{"Range": "bytes=9-"}}).wantError(t, errInvalidRange)
}

func TestRetryChanged(t *testing.T) {
	failure := errors.New("other failure")
	tests := []struct {
		name    string
		answers []error
		want    error
	}{
		{name: "worked at once", answers: []error{nil}},
		{name: "changed twice", answers: []error{store.ErrChanged, store.ErrChanged, nil}},
		{name: "deleted in the middle", answers: []error{store.ErrChanged, store.ErrNoSuchKey}, want: store.ErrNoSuchKey},
		{name: "another failure", answers: []error{failure}, want: failure},
		{name: "always changing", answers: slices.Repeat([]error{store.ErrChanged}, readAttempts), want: errSlowDown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			attempts := 0
			err := retryChanged(func() error {
				attempts++
				return tt.answers[attempts-1]
			})
			if !errors.Is(err, tt.want) || attempts != len(tt.answers) {
				t.Errorf("err = %v after %d attempts, want %v after %d", err, attempts, tt.want, len(tt.answers))
			}
		})
	}
}

func TestReserveRefusesBeforeTheBody(t *testing.T) {
	server := newTestServer(t)
	server.createBucket("bucket")
	server.put("/bucket/k", "old")
	server.objects.Reserve = math.MaxInt64
	server.send(testRequest{method: "PUT", target: "/bucket/k", body: "new"}).wantError(t, errInsufficientStorage)
	server.wantContent("/bucket/k", "old")
	server.send(testRequest{method: "DELETE", target: "/bucket/k"}).wantStatus(t, http.StatusNoContent)
}

func TestWritesStopAfterACommitError(t *testing.T) {
	server := newTestServer(t)
	server.createBucket("bucket")
	server.put("/bucket/k", "old")
	opened := server.objects.Index()
	commit := opened.Commit
	opened.Commit = func(func(tx *bbolt.Tx) error) error { return errors.New("fsync failed") }
	server.send(testRequest{method: "PUT", target: "/bucket/k", body: "new"}).wantError(t, errInternal)

	opened.Commit = commit
	for _, wanted := range []testRequest{
		{method: "PUT", target: "/bucket/k", body: "new"},
		{method: "DELETE", target: "/bucket/k"},
		{method: "PUT", target: "/outro"},
		{method: "DELETE", target: "/bucket"},
	} {
		server.send(wanted).wantError(t, errServiceUnavailable)
	}
	server.wantContent("/bucket/k", "old")
}

func onlySegment(t *testing.T, folder string) string {
	t.Helper()
	segments := []string{}
	err := filepath.WalkDir(filepath.Join(folder, "seg"), func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			segments = append(segments, path)
		}
		return err
	})
	if err != nil || len(segments) != 1 {
		t.Fatalf("segments = %v, %v", segments, err)
	}
	return segments[0]
}

// damage inverte um bit; chamar duas vezes conserta.
func damage(t *testing.T, path string, position int) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	raw[position] ^= 1
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}
