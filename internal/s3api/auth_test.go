package s3api

import (
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/edsuuu/blobyard/internal/auth"
	"github.com/edsuuu/blobyard/internal/sigv4"
)

const quickCRC32 = "y/Q5Jg=="

// chunkedPut monta um PUT aws-chunked com quickText em dois pedaços. trailer vazio não manda
// trailer; damage altera o corpo depois de assinado.
type chunkedPut struct {
	mode    string
	trailer string
	headers map[string]string
	damage  func(body string) string
}

func (c chunkedPut) request(target string) testRequest {
	headers := map[string]string{
		"X-Amz-Content-Sha256":         c.mode,
		"X-Amz-Decoded-Content-Length": strconv.Itoa(len(quickText)),
		"Content-Encoding":             "aws-chunked",
	}
	if c.trailer != "" {
		headers["X-Amz-Trailer"], _, _ = strings.Cut(c.trailer, ":")
	}
	for name, value := range c.headers {
		headers[name] = value
	}
	return testRequest{method: "PUT", target: target, headers: headers, tamper: func(request *http.Request) {
		body := c.encode(request)
		if c.damage != nil {
			body = c.damage(body)
		}
		request.Body, request.ContentLength = io.NopCloser(strings.NewReader(body)), int64(len(body))
	}}
}

func (c chunkedPut) encode(request *http.Request) string {
	_, previous, _ := strings.Cut(request.Header.Get("Authorization"), "Signature=")
	isSigned := c.mode != sigv4.ChunkedUnsignedTrailer
	var body strings.Builder
	for _, chunk := range []string{quickText[:4], quickText[4:], ""} {
		fmt.Fprintf(&body, "%x", len(chunk))
		if isSigned {
			previous = signText(request, testSecret, "AWS4-HMAC-SHA256-PAYLOAD", previous, sha256Hex(""), sha256Hex(chunk))
			body.WriteString(";chunk-signature=" + previous)
		}
		body.WriteString("\r\n" + chunk)
		if chunk != "" {
			body.WriteString("\r\n")
		}
	}
	if c.trailer != "" {
		body.WriteString(c.trailer + "\r\n")
	}
	if c.mode == sigv4.ChunkedSignedTrailer {
		signature := signText(request, testSecret, "AWS4-HMAC-SHA256-TRAILER", previous, sha256Hex(c.trailer+"\n"))
		body.WriteString("x-amz-trailer-signature:" + signature + "\r\n")
	}
	return body.String() + "\r\n"
}

func replaceIn(old, replacement string) func(string) string {
	return func(body string) string { return strings.Replace(body, old, replacement, 1) }
}

func TestChunkedBodies(t *testing.T) {
	server := newTestServer(t)
	server.createBucket("bucket")
	puts := map[string]chunkedPut{
		"unsigned with trailer": {mode: sigv4.ChunkedUnsignedTrailer, trailer: "x-amz-checksum-crc32:" + quickCRC32},
		"signed":                {mode: sigv4.ChunkedSigned},
		"signed with header":    {mode: sigv4.ChunkedSigned, headers: map[string]string{"X-Amz-Checksum-Crc32": quickCRC32}},
		"signed with trailer":   {mode: sigv4.ChunkedSignedTrailer, trailer: "x-amz-checksum-crc32:" + quickCRC32},
	}
	for name, put := range puts {
		t.Run(name, func(t *testing.T) {
			target := "/bucket/" + url.PathEscape(name)
			answer := server.send(put.request(target))
			answer.wantStatus(t, http.StatusOK)
			if got := answer.header.Get("X-Amz-Checksum-Crc32"); name != "signed" && got != quickCRC32 {
				t.Errorf("checksum = %q", got)
			}
			if answer.header.Get("ETag") != quickETag {
				t.Errorf("ETag = %s", answer.header.Get("ETag"))
			}
			server.wantContent(target, quickText)
		})
	}
}

func TestDamagedChunkedBodyCreatesNothing(t *testing.T) {
	server := newTestServer(t)
	server.createBucket("bucket")
	good := "x-amz-checksum-crc32:" + quickCRC32
	unsigned := func(damage func(string) string) chunkedPut {
		return chunkedPut{mode: sigv4.ChunkedUnsignedTrailer, trailer: good, damage: damage}
	}
	length := func(value string) chunkedPut {
		return chunkedPut{mode: sigv4.ChunkedUnsignedTrailer, trailer: good, headers: map[string]string{"X-Amz-Decoded-Content-Length": value}}
	}
	tests := []struct {
		name string
		put  chunkedPut
		want *apiError
	}{
		{name: "content does not match the trailer", want: errBadDigest, put: unsigned(replaceIn("1234", "1235"))},
		{name: "trailer does not match the content", want: errBadDigest, put: unsigned(replaceIn(quickCRC32, "AAAAAA=="))},
		{name: "signed trailer does not match", want: errBadDigest, put: chunkedPut{mode: sigv4.ChunkedSignedTrailer, trailer: "x-amz-checksum-crc32:AAAAAA=="}},
		{name: "trailer is not a checksum", want: errInvalidDigest, put: unsigned(replaceIn(quickCRC32, "AAAA"))},
		{name: "declared trailer missing", want: errIncompleteBody, put: unsigned(replaceIn(good+"\r\n", ""))},
		{name: "another trailer", want: errIncompleteBody, put: unsigned(replaceIn("crc32", "crc32c"))},
		{name: "extra trailer", want: errIncompleteBody, put: unsigned(replaceIn(good, good+"\r\nx-amz-checksum-sha1:AAAA"))},
		{name: "undeclared trailer", want: errIncompleteBody, put: chunkedPut{mode: sigv4.ChunkedUnsignedTrailer, damage: replaceIn("0\r\n", "0\r\n"+good+"\r\n")}},
		{name: "unknown trailer", want: errNotImplemented, put: chunkedPut{mode: sigv4.ChunkedUnsignedTrailer, trailer: "x-amz-checksum-xxhash3:AAAA"}},
		{name: "checksum in header and trailer", want: errInvalidArgument, put: chunkedPut{mode: sigv4.ChunkedUnsignedTrailer, trailer: good, headers: map[string]string{"X-Amz-Checksum-Sha256": quickSHA256}}},
		{name: "wrong Content-MD5", want: errBadDigest, put: chunkedPut{mode: sigv4.ChunkedSigned, headers: map[string]string{"Content-Md5": "AAAAAAAAAAAAAAAAAAAAAA=="}}},
		{name: "second chunk changed", want: errSignatureDoesNotMatch, put: chunkedPut{mode: sigv4.ChunkedSigned, damage: replaceIn("56789", "56780")}},
		{name: "second chunk signature", want: errSignatureDoesNotMatch, put: chunkedPut{mode: sigv4.ChunkedSigned, damage: replaceIn("\r\n5;chunk-signature=", "\r\n5;chunk-signature=0")}},
		{name: "trailer signature", want: errSignatureDoesNotMatch, put: chunkedPut{mode: sigv4.ChunkedSignedTrailer, trailer: good, damage: replaceIn("trailer-signature:", "trailer-signature:0")}},
		{name: "malformed chunk", want: errIncompleteBody, put: unsigned(replaceIn("4\r\n", "x\r\n"))},
		{name: "body cut", want: errIncompleteBody, put: unsigned(func(body string) string { return body[:12] })},
		{name: "decoded length too long", want: errIncompleteBody, put: length("10")},
		{name: "decoded length too short", want: errIncompleteBody, put: length("8")},
		{name: "decoded length negative", want: errInvalidArgument, put: length("-1")},
		{name: "no decoded length", want: errMissingContentLength, put: length("")},
		{name: "unknown streaming mode", want: errNotImplemented, put: chunkedPut{mode: "STREAMING-AWS4-ECDSA-P256-SHA256-PAYLOAD"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server.send(tt.put.request("/bucket/k")).wantError(t, tt.want)
			server.send(testRequest{method: "HEAD", target: "/bucket/k"}).wantStatus(t, http.StatusNotFound)
		})
	}
	server.send(testRequest{method: "DELETE", target: "/bucket"}).wantStatus(t, http.StatusNoContent)
}

func TestUnknownChecksumIsNotIgnored(t *testing.T) {
	server := newTestServer(t)
	server.createBucket("bucket")
	server.send(testRequest{method: "PUT", target: "/bucket/k", body: "x", headers: map[string]string{"X-Amz-Checksum-Sha512": "AAAA"}}).
		wantError(t, errNotImplemented)
	server.send(testRequest{method: "PUT", target: "/bucket/k", body: "x", headers: map[string]string{"X-Amz-Trailer": "x-amz-checksum-crc32"}}).
		wantError(t, errIncompleteBody)
	server.send(testRequest{method: "HEAD", target: "/bucket/k"}).wantStatus(t, http.StatusNotFound)
}

func TestContentEncodingLosesOnlyAWSChunked(t *testing.T) {
	server := newTestServer(t)
	server.createBucket("bucket")
	tests := map[string]string{
		"aws-chunked":            "",
		"aws-chunked, gzip":      "gzip",
		"gzip,AWS-Chunked":       "gzip",
		"aws-chunked,gzip, br":   "gzip,br",
		"gzip, br":               "gzip, br",
		"aws-chunked,":           "",
		"x-aws-chunked-parecido": "x-aws-chunked-parecido",
	}
	for sent, want := range tests {
		put := chunkedPut{mode: sigv4.ChunkedSigned, headers: map[string]string{"Content-Encoding": sent}}
		server.send(put.request("/bucket/k")).wantStatus(t, http.StatusOK)
		answer := server.send(testRequest{method: "HEAD", target: "/bucket/k"})
		answer.wantStatus(t, http.StatusOK)
		if got := strings.Join(answer.header.Values("Content-Encoding"), "|"); got != want {
			t.Errorf("%q came back as %q, want %q", sent, got, want)
		}
	}
}

// presigned gera a URL e a usa sem nenhum outro cabeçalho, como o curl.
func (s *testServer) presigned(method, path, query, body string, now time.Time, change func(signed string) string) testAnswer {
	s.t.Helper()
	target, err := url.Parse(s.URL)
	if err != nil {
		s.t.Fatal(err)
	}
	target.Path, target.RawQuery = path, query
	credential := sigv4.Credential{AccessKey: testAccessKey, Secret: testSecret, Region: testRegion}
	signed, err := sigv4.Presign(method, *target, credential, time.Hour, now)
	if err != nil {
		s.t.Fatal(err)
	}
	if change != nil {
		signed = change(signed)
	}
	request, err := http.NewRequest(method, signed, strings.NewReader(body))
	if err != nil {
		s.t.Fatal(err)
	}
	answer, err := s.do(request)
	if err != nil {
		s.t.Fatal(err)
	}
	return answer
}

func TestPresignedURL(t *testing.T) {
	server := newTestServer(t)
	server.createBucket("bucket")
	now := time.Now()

	// É a query que o SDK JS põe em toda URL de PUT: o checksum é o de um corpo vazio.
	hoisted := "x-amz-checksum-crc32=AAAAAA%3D%3D&x-amz-sdk-checksum-algorithm=CRC32&X-Amz-Content-Sha256=UNSIGNED-PAYLOAD&x-id=PutObject"
	answer := server.presigned("PUT", "/bucket/com espaço +%", hoisted, quickText, now, nil)
	answer.wantStatus(t, http.StatusOK)
	if got := answer.header.Get("X-Amz-Checksum-Crc32"); got != "" {
		t.Errorf("checksum from the query was stored: %q", got)
	}
	answer = server.presigned("GET", "/bucket/com espaço +%", "", "", now, nil)
	answer.wantStatus(t, http.StatusOK)
	if answer.body != quickText {
		t.Errorf("body = %q", answer.body)
	}

	server.presigned("PUT", "/bucket/k", "", "x", now.Add(-2*time.Hour), nil).wantError(t, errAccessDenied)
	server.presigned("PUT", "/bucket/k", "", "x", now, replaceIn("/bucket/k", "/bucket/j")).wantError(t, errSignatureDoesNotMatch)
	server.presigned("PUT", "/bucket/k", "", "x", now, replaceIn("Expires=3600", "Expires=691200")).wantError(t, errAuthorizationQueryParametersError)
	server.presigned("PUT", "/bucket/k", "", "x", now, replaceIn(testAccessKey, "OUTRACHAVE")).wantError(t, errInvalidAccessKeyID)
	server.presigned("PUT", "/bucket/k", "", "x", now, replaceIn("X-Amz-Algorithm=AWS4-HMAC-SHA256", "AWSAccessKeyId=x")).
		wantError(t, errAuthorizationQueryParametersError)
	// Tratada como PUT comum, esta URL gravaria um objeto vazio no lugar da cópia.
	server.presigned("PUT", "/bucket/k", "x-amz-copy-source=%2Fbucket%2Foutro", "", now, nil).wantError(t, errNotImplemented)
	server.presigned("PUT", "/bucket/k", "x-amz-meta-dono=x", "x", now, nil).wantError(t, errNotImplemented)
	server.send(testRequest{method: "HEAD", target: "/bucket/k"}).wantStatus(t, http.StatusNotFound)
	server.send(testRequest{method: "HEAD", target: "/bucket/j"}).wantStatus(t, http.StatusNotFound)
}

func TestScopedKeys(t *testing.T) {
	server := newTestServer(t)
	for _, bucket := range []string{"foto", "nota", "video"} {
		server.createBucket(bucket)
		server.put("/"+bucket+"/k", bucket)
	}
	as := func(key auth.Key, request testRequest) testAnswer {
		request.accessKey, request.secret = key.AccessKey, key.Secret
		return server.send(request)
	}
	create := func(mode auth.Mode) auth.Key {
		key, err := server.keys.Create([]string{"foto", "video"}, mode)
		if err != nil {
			t.Fatal(err)
		}
		return key
	}
	readWrite, readOnly := create(auth.Write), create(auth.Read)

	for name, key := range map[string]auth.Key{"read and write": readWrite, "read only": readOnly} {
		answer := as(key, testRequest{method: "GET", target: "/"})
		answer.wantStatus(t, http.StatusOK)
		var listed struct {
			Names []string `xml:"Buckets>Bucket>Name"`
		}
		if err := xml.Unmarshal([]byte(answer.body), &listed); err != nil || !slices.Equal(listed.Names, []string{"foto", "video"}) {
			t.Errorf("%s sees %v, %v", name, listed.Names, err)
		}
		as(key, testRequest{method: "GET", target: "/foto/k"}).wantStatus(t, http.StatusOK)
		as(key, testRequest{method: "GET", target: "/foto?list-type=2"}).wantStatus(t, http.StatusOK)
		for _, forbidden := range []testRequest{
			{method: "GET", target: "/nota/k"},
			{method: "GET", target: "/nota?list-type=2"},
			{method: "GET", target: "/inexistente/k"},
			{method: "PUT", target: "/nota/k", body: "x"},
			{method: "DELETE", target: "/nota/k"},
			{method: "PUT", target: "/novo-bucket"},
		} {
			as(key, forbidden).wantError(t, errAccessDenied)
		}
	}

	as(readWrite, testRequest{method: "PUT", target: "/foto/novo", body: "x"}).wantStatus(t, http.StatusOK)
	as(readWrite, testRequest{method: "DELETE", target: "/foto/novo"}).wantStatus(t, http.StatusNoContent)
	as(readOnly, testRequest{method: "PUT", target: "/foto/k", body: "x"}).wantError(t, errAccessDenied)
	as(readOnly, testRequest{method: "DELETE", target: "/foto/k"}).wantError(t, errAccessDenied)
	server.wantContent("/foto/k", "foto")
	server.wantContent("/nota/k", "nota")

	if err := server.keys.Revoke(readWrite.AccessKey); err != nil {
		t.Fatal(err)
	}
	as(readWrite, testRequest{method: "GET", target: "/foto/k"}).wantError(t, errInvalidAccessKeyID)
}
