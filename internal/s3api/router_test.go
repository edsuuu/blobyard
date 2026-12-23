package s3api

import (
	"net/http"
	"strings"
	"testing"
)

func TestLiteralPathsAreFiveObjects(t *testing.T) {
	server := newTestServer(t)
	server.createBucket("bucket")
	targets := []string{"/bucket/a//b", "/bucket/a/./b", "/bucket/a/../b", "/bucket/a/b", "/bucket/b", "/bucket//b", "/bucket/../b"}
	for _, target := range targets {
		server.put(target, "content of "+target)
	}
	for _, target := range targets {
		server.wantContent(target, "content of "+target)
	}
}

func TestVirtualHost(t *testing.T) {
	server := newTestServer(t)
	server.createBucket("bucket")
	host := "bucket." + testDomain + ":4160"
	server.send(testRequest{method: "PUT", target: "/a//b", host: host, body: "x"}).wantStatus(t, http.StatusOK)
	server.wantContent("/bucket/a//b", "x")
	server.send(testRequest{method: "HEAD", target: "/", host: host}).wantStatus(t, http.StatusOK)
	server.send(testRequest{method: "GET", target: "/", host: testDomain}).wantStatus(t, http.StatusOK)
}

func TestNothingUnknownIsIgnored(t *testing.T) {
	server := newTestServer(t)
	server.createBucket("bucket")
	server.put("/bucket/k", "x")
	tests := []struct {
		name    string
		request testRequest
		want    *apiError
	}{
		{name: "lifecycle", request: testRequest{method: "PUT", target: "/bucket?lifecycle="}, want: errNotImplemented},
		{name: "tagging on object", request: testRequest{method: "PUT", target: "/bucket/k?tagging="}, want: errNotImplemented},
		{name: "tagging of a missing object", request: testRequest{method: "GET", target: "/bucket/z?tagging="}, want: errNoSuchKey},
		{name: "part number without an upload", request: testRequest{method: "PUT", target: "/bucket/k?partNumber=1"}, want: errNotImplemented},
		{name: "acl write", request: testRequest{method: "PUT", target: "/bucket/k?acl="}, want: errNotImplemented},
		{name: "write of a version", request: testRequest{method: "PUT", target: "/bucket/k?versionId=null"}, want: errNotImplemented},
		{name: "empty version", request: testRequest{method: "DELETE", target: "/bucket/k?versionId="}, want: errInvalidArgument},
		{name: "conditional delete", request: testRequest{method: "DELETE", target: "/bucket/k", headers: map[string]string{"If-Match": `"x"`}}, want: errNotImplemented},
		{name: "write if match", request: testRequest{method: "PUT", target: "/bucket/k", headers: map[string]string{"If-Match": `"x"`}}, want: errNotImplemented},
		{name: "write unless a given etag", request: testRequest{method: "PUT", target: "/bucket/k", headers: map[string]string{"If-None-Match": `"x"`}}, want: errNotImplemented},
		{name: "copy source in a delete", request: testRequest{method: "DELETE", target: "/bucket/k", headers: map[string]string{"X-Amz-Copy-Source": "/bucket/z"}}, want: errNotImplemented},
		{name: "encrypted copy source", request: testRequest{method: "PUT", target: "/bucket/k", headers: map[string]string{"X-Amz-Copy-Source": "/bucket/k", "X-Amz-Copy-Source-Server-Side-Encryption-Customer-Algorithm": "AES256"}}, want: errNotImplemented},
		{name: "encryption", request: testRequest{method: "PUT", target: "/bucket/k", headers: map[string]string{"X-Amz-Server-Side-Encryption": "AES256"}}, want: errNotImplemented},
		{name: "method", request: testRequest{method: "PATCH", target: "/bucket/k"}, want: errMethodNotAllowed},
		{name: "bucket name", request: testRequest{method: "PUT", target: "/Bucket"}, want: errInvalidBucketName},
		{name: "long key", request: testRequest{method: "PUT", target: "/bucket/" + strings.Repeat("a", 1025)}, want: errKeyTooLong},
		{name: "null byte", request: testRequest{method: "PUT", target: "/bucket/a%00b"}, want: errInvalidArgument},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server.send(tt.request).wantError(t, tt.want)
		})
	}
	server.wantContent("/bucket/k", "x")
}

func TestClientParametersAreAccepted(t *testing.T) {
	server := newTestServer(t)
	server.createBucket("bucket")
	server.send(testRequest{method: "PUT", target: "/bucket/k?x-amz-checksum-crc32=AAAAAA%3D%3D&x-id=PutObject", body: "x"}).
		wantStatus(t, http.StatusOK)
	server.wantContent("/bucket/k", "x")
}

func TestAuthenticationComesFirst(t *testing.T) {
	server := newTestServer(t)
	tests := []struct {
		name    string
		request testRequest
		want    *apiError
	}{
		{name: "anonymous", want: errAccessDenied, request: testRequest{method: "GET", target: "/nada", tamper: func(r *http.Request) { r.Header.Del("Authorization") }}},
		{name: "wrong secret", want: errSignatureDoesNotMatch, request: testRequest{method: "GET", target: "/nada", secret: "outro-segredo-qualquer"}},
		{name: "unknown key", want: errInvalidAccessKeyID, request: testRequest{method: "GET", target: "/nada", tamper: func(r *http.Request) {
			r.Header.Set("Authorization", strings.Replace(r.Header.Get("Authorization"), testAccessKey, "OUTRACHAVE", 1))
		}}},
		{name: "unsigned amz header", want: errAccessDenied, request: testRequest{method: "PUT", target: "/novo", tamper: func(r *http.Request) { r.Header.Set("X-Amz-Acl", "private") }}},
		{name: "old request", want: errRequestTimeTooSkewed, request: testRequest{method: "PUT", target: "/novo", headers: map[string]string{"X-Amz-Date": "20200101T000000Z"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server.send(tt.request).wantError(t, tt.want)
		})
	}
}
