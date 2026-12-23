package s3api

import (
	"encoding/xml"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edsuuu/blobyard/internal/auth"
)

func (s *testServer) segments() []string {
	s.t.Helper()
	files, err := filepath.Glob(filepath.Join(s.folder, "seg", "*", "*"))
	if err != nil {
		s.t.Fatal(err)
	}
	return files
}

func copyOf(source string, headers ...string) map[string]string {
	wanted := map[string]string{"X-Amz-Copy-Source": source}
	for position := 0; position < len(headers); position += 2 {
		wanted[headers[position]] = headers[position+1]
	}
	return wanted
}

func (s *testServer) createKey(mode auth.Mode, buckets ...string) auth.Key {
	s.t.Helper()
	key, err := s.keys.Create(buckets, mode)
	if err != nil {
		s.t.Fatal(err)
	}
	return key
}

// TestCopyNeedsReadOnTheSource é o furo que uma chave restrita teria: escrever no próprio bucket a cópia
// do que não pode ler.
func TestCopyNeedsReadOnTheSource(t *testing.T) {
	server := newTestServer(t)
	server.createBucket("bucket-x")
	server.createBucket("bucket-y")
	server.put("/bucket-y/segredo", "segredo")
	uploadID := server.createUpload("/bucket-x/partes", nil)
	onlyX, bothRead := server.createKey(auth.Write, "bucket-x"), server.createKey(auth.Read, "bucket-x", "bucket-y")
	both := server.createKey(auth.Write, "bucket-x", "bucket-y")
	partTarget := "/bucket-x/partes?partNumber=1&uploadId=" + uploadID
	before := len(server.segments())

	send := func(key auth.Key, target, source string) testAnswer {
		return server.send(testRequest{method: "PUT", target: target, headers: copyOf(source), accessKey: key.AccessKey, secret: key.Secret})
	}
	sources := []string{
		"/bucket-y/segredo", "bucket-y/segredo", "bucket-y%2Fsegredo", "%2Fbucket-y/segredo",
		"/bucket-y/segredo?versionId=null", "/bucket-y/inexistente", "/bucket-z/segredo",
	}
	for _, source := range sources {
		for _, target := range []string{"/bucket-x/a", partTarget} {
			send(onlyX, target, source).wantError(t, errAccessDenied)
		}
	}
	// Sem escrita no destino a leitura na origem não basta.
	send(bothRead, "/bucket-x/a", "/bucket-y/segredo").wantError(t, errAccessDenied)
	send(bothRead, partTarget, "/bucket-y/segredo").wantError(t, errAccessDenied)
	server.send(testRequest{method: "HEAD", target: "/bucket-x/a"}).wantStatus(t, http.StatusNotFound)
	if after := len(server.segments()); after != before {
		t.Errorf("%d segments after the refusals, want %d", after, before)
	}
	if parts := server.send(testRequest{method: "GET", target: "/bucket-x/partes?uploadId=" + uploadID}); strings.Contains(parts.body, "<Part>") {
		t.Errorf("a refused part was recorded: %s", parts.body)
	}

	send(both, "/bucket-x/a", "/bucket-y/segredo").wantStatus(t, http.StatusOK)
	send(both, partTarget, "/bucket-y/segredo").wantStatus(t, http.StatusOK)
	server.wantContent("/bucket-x/a", "segredo")
}

func TestCopySourceIsParsed(t *testing.T) {
	server := newTestServer(t)
	server.createBucket("bucket")
	server.put("/bucket/a/../b%20%2B%25%3F%C3%A9", "x")
	for _, source := range []string{"/bucket/a/../b%20+%25%3F%C3%A9", "bucket/a%2F..%2Fb%20%2B%25%3F%C3%A9", "bucket/a/../b +%25?é"} {
		server.send(testRequest{method: "PUT", target: "/bucket/copy", headers: copyOf(source)}).wantStatus(t, http.StatusOK)
		server.wantContent("/bucket/copy", "x")
	}

	for source, want := range map[string]*apiError{
		"":                           errInvalidBucketName,
		"/":                          errInvalidBucketName,
		"//a":                        errInvalidBucketName,
		"bucket":                     errInvalidArgument,
		"bucket/":                    errInvalidArgument,
		"bucket/a%zz":                errInvalidArgument,
		"bucket/a%00b":               errInvalidArgument,
		"bucket/copy?versionId=":     errInvalidArgument,
		"bucket/copy?versionId=nope": errNoSuchVersion,
		"bucket/inexistente":         errNoSuchKey,
		"outro/copy":                 errNoSuchBucket,
	} {
		server.send(testRequest{method: "PUT", target: "/bucket/refused", headers: copyOf(source)}).wantError(t, want)
	}
	server.send(testRequest{method: "HEAD", target: "/bucket/refused"}).wantStatus(t, http.StatusNotFound)
}

func TestCopyMetadataAndConditions(t *testing.T) {
	server := newTestServer(t)
	server.createBucket("bucket")
	sent := server.send(testRequest{method: "PUT", target: "/bucket/k", body: "x", headers: map[string]string{
		"Content-Type": "text/plain", "X-Amz-Meta-Dono": "a", "X-Amz-Checksum-Crc32": "jNwWgw==",
	}})
	sent.wantStatus(t, http.StatusOK)
	etag := sent.header.Get("ETag")
	copyTo := func(target string, headers ...string) testAnswer {
		return server.send(testRequest{method: "PUT", target: target, headers: copyOf("/bucket/k", headers...)})
	}
	describe := func(target string) http.Header {
		return server.send(testRequest{method: "HEAD", target: target, headers: map[string]string{"X-Amz-Checksum-Mode": "ENABLED"}}).header
	}

	copyTo("/bucket/kept", "Content-Type", "ignored/type", "X-Amz-Meta-Dono", "ignored").wantStatus(t, http.StatusOK)
	kept := describe("/bucket/kept")
	if kept.Get("Content-Type") != "text/plain" || kept.Get("X-Amz-Meta-Dono") != "a" || kept.Get("X-Amz-Checksum-Crc32") != "jNwWgw==" || kept.Get("ETag") != etag {
		t.Errorf("copied headers = %v", kept)
	}
	copyTo("/bucket/replaced", "X-Amz-Metadata-Directive", "REPLACE", "Content-Type", "text/html", "X-Amz-Meta-Novo", "b", "X-Amz-Checksum-Algorithm", "SHA256").wantStatus(t, http.StatusOK)
	replaced := describe("/bucket/replaced")
	if replaced.Get("Content-Type") != "text/html" || replaced.Get("X-Amz-Meta-Novo") != "b" || replaced.Get("X-Amz-Meta-Dono") != "" || replaced.Get("X-Amz-Checksum-Sha256") == "" {
		t.Errorf("replaced headers = %v", replaced)
	}
	copyTo("/bucket/k", "X-Amz-Metadata-Directive", "REPLACE").wantStatus(t, http.StatusOK)
	server.wantContent("/bucket/k", "x")

	copyTo("/bucket/z", "X-Amz-Metadata-Directive", "OUTRA").wantError(t, errInvalidArgument)
	copyTo("/bucket/z", "X-Amz-Checksum-Algorithm", "SHA512").wantError(t, errNotImplemented)
	copyTo("/bucket/z", "X-Amz-Copy-Source-If-Match", `"outro"`).wantError(t, errPreconditionFailed)
	copyTo("/bucket/z", "X-Amz-Copy-Source-If-None-Match", etag).wantError(t, errPreconditionFailed)
	copyTo("/bucket/z", "X-Amz-Copy-Source-If-Unmodified-Since", "Mon, 02 Jan 2006 15:04:05 GMT").wantError(t, errPreconditionFailed)
	copyTo("/bucket/kept", "If-None-Match", "*").wantError(t, errPreconditionFailed)
	server.send(testRequest{method: "HEAD", target: "/bucket/z"}).wantStatus(t, http.StatusNotFound)
	copyTo("/bucket/z", "X-Amz-Copy-Source-If-Match", etag, "If-None-Match", "*").wantStatus(t, http.StatusOK)
}

// TestCopyOntoItself: como no S3, copiar um objeto sobre ele mesmo só vale se algo muda.
func TestCopyOntoItself(t *testing.T) {
	server := newTestServer(t)
	server.createBucket("bucket")
	server.createBucket("outro")
	server.send(testRequest{method: "PUT", target: "/bucket?versioning=", body: "<VersioningConfiguration><Status>Enabled</Status></VersioningConfiguration>"}).wantStatus(t, http.StatusOK)
	copyTo := func(target, source string, headers ...string) testAnswer {
		return server.send(testRequest{method: "PUT", target: target, headers: copyOf(source, headers...)})
	}
	sent := server.send(testRequest{method: "PUT", target: "/bucket/a%20b", body: "x", headers: map[string]string{"X-Amz-Checksum-Crc32": "jNwWgw=="}})
	sent.wantStatus(t, http.StatusOK)
	before := len(server.segments())

	for _, source := range []string{"/bucket/a%20b", "bucket/a%20b", "bucket%2Fa b"} {
		copyTo("/bucket/a%20b", source).wantError(t, errInvalidRequest)
	}
	copyTo("/bucket/a%20b", "/bucket/a%20b", "X-Amz-Metadata-Directive", "COPY", "X-Amz-Meta-Dono", "ignored").wantError(t, errInvalidRequest)
	copyTo("/bucket/a%20b", "/bucket/a%20b", "X-Amz-Checksum-Algorithm", "CRC32").wantError(t, errInvalidRequest)
	copyTo("/bucket/nada", "/bucket/nada").wantError(t, errNoSuchKey)
	if after := len(server.segments()); after != before {
		t.Errorf("%d segments after the refusals, want %d", after, before)
	}

	copyTo("/bucket/a%20b", "/bucket/a%20b", "X-Amz-Metadata-Directive", "REPLACE").wantStatus(t, http.StatusOK)
	copyTo("/bucket/a%20b", "/bucket/a%20b", "X-Amz-Checksum-Algorithm", "SHA256").wantStatus(t, http.StatusOK)
	copyTo("/bucket/a%20b", "/bucket/a%20b", "X-Amz-Storage-Class", "STANDARD").wantStatus(t, http.StatusOK)
	copyTo("/bucket/a%20b", "/bucket/a%20b?versionId="+sent.header.Get("X-Amz-Version-Id")).wantStatus(t, http.StatusOK)
	copyTo("/outro/a%20b", "/bucket/a%20b").wantStatus(t, http.StatusOK)
	server.wantContent("/bucket/a%20b", "x")
}

func TestDamagedSourceIsNotCopied(t *testing.T) {
	server := newTestServer(t)
	server.createBucket("bucket")
	server.put("/bucket/k", strings.Repeat("a", 100))
	damage(t, onlySegment(t, server.folder), 100)
	uploadID := server.createUpload("/bucket/p", nil)
	for _, target := range []string{"/bucket/copy", "/bucket/p?partNumber=1&uploadId=" + uploadID} {
		server.send(testRequest{method: "PUT", target: target, headers: copyOf("/bucket/k")}).wantError(t, errInternal)
	}
	server.send(testRequest{method: "HEAD", target: "/bucket/copy"}).wantStatus(t, http.StatusNotFound)
	if left := server.segments(); len(left) != 1 {
		t.Errorf("segments = %q, want only the damaged one", left)
	}
	if left, err := os.ReadDir(filepath.Join(server.folder, "tmp")); err != nil || len(left) != 0 {
		t.Errorf("%d files in tmp, %v", len(left), err)
	}
}

func TestCopyReservesTheSizeOfTheSource(t *testing.T) {
	server := newTestServer(t)
	server.createBucket("bucket")
	server.put("/bucket/k", "x")
	server.objects.Reserve = 1 << 62
	server.send(testRequest{method: "PUT", target: "/bucket/copy", headers: copyOf("/bucket/k")}).wantError(t, errInsufficientStorage)
}

func TestMarkerIsNotASource(t *testing.T) {
	server := newTestServer(t)
	server.createBucket("bucket")
	server.send(testRequest{method: "PUT", target: "/bucket?versioning=", body: "<VersioningConfiguration><Status>Enabled</Status></VersioningConfiguration>"}).wantStatus(t, http.StatusOK)
	sent := server.send(testRequest{method: "PUT", target: "/bucket/k", body: "x"})
	marker := server.send(testRequest{method: "DELETE", target: "/bucket/k"})
	markerID := marker.header.Get("X-Amz-Version-Id")
	server.send(testRequest{method: "PUT", target: "/bucket/copy", headers: copyOf("/bucket/k")}).wantError(t, errNoSuchKey)
	server.send(testRequest{method: "PUT", target: "/bucket/copy", headers: copyOf("/bucket/k?versionId=" + markerID)}).wantError(t, errInvalidRequest)

	version := sent.header.Get("X-Amz-Version-Id")
	restored := server.send(testRequest{method: "PUT", target: "/bucket/k", headers: copyOf("/bucket/k?versionId=" + version)})
	restored.wantStatus(t, http.StatusOK)
	if restored.header.Get("X-Amz-Copy-Source-Version-Id") != version || restored.header.Get("X-Amz-Version-Id") == version {
		t.Errorf("headers = %v", restored.header)
	}
	server.wantContent("/bucket/k", "x")
}

func TestCopyPartRange(t *testing.T) {
	server := newTestServer(t)
	server.createBucket("bucket")
	server.put("/bucket/k", "0123456789")
	uploadID := server.createUpload("/bucket/p", nil)
	target := "/bucket/p?partNumber=1&uploadId=" + uploadID
	for _, refused := range []string{"bytes=5-10", "bytes=5-", "bytes=-5", "bytes=10-12", "5-6", "bytes=6-5"} {
		server.send(testRequest{method: "PUT", target: target, headers: copyOf("/bucket/k", "X-Amz-Copy-Source-Range", refused)}).wantError(t, errInvalidArgument)
	}
	answer := server.send(testRequest{method: "PUT", target: target, headers: copyOf("/bucket/k", "X-Amz-Copy-Source-Range", "bytes=2-9")})
	answer.wantStatus(t, http.StatusOK)
	var part copyResult
	if err := xml.Unmarshal([]byte(answer.body), &part); err != nil || part.XMLName.Local != "CopyPartResult" {
		t.Fatalf("%v: %s", err, answer.body)
	}
	server.complete("/bucket/p", uploadID, nil, part.ETag).wantStatus(t, http.StatusOK)
	server.wantContent("/bucket/p", "23456789")
}
