package s3api

import (
	"encoding/xml"
	"net/http"
	"testing"
)

func TestBucketLifeCycle(t *testing.T) {
	server := newTestServer(t)
	server.send(testRequest{method: "HEAD", target: "/bucket"}).wantStatus(t, http.StatusNotFound)
	server.createBucket("bucket")
	server.send(testRequest{method: "PUT", target: "/bucket"}).wantError(t, errBucketAlreadyOwnedByYou)
	server.send(testRequest{method: "HEAD", target: "/bucket"}).wantStatus(t, http.StatusOK)

	answer := server.send(testRequest{method: "GET", target: "/"})
	answer.wantStatus(t, http.StatusOK)
	var result struct {
		Names []string `xml:"Buckets>Bucket>Name"`
	}
	if err := xml.Unmarshal([]byte(answer.body), &result); err != nil || len(result.Names) != 1 || result.Names[0] != "bucket" {
		t.Errorf("buckets = %+v, %v", result, err)
	}

	server.put("/bucket/k", "x")
	server.send(testRequest{method: "DELETE", target: "/bucket"}).wantError(t, errBucketNotEmpty)
	server.send(testRequest{method: "DELETE", target: "/bucket/k"}).wantStatus(t, http.StatusNoContent)
	server.send(testRequest{method: "DELETE", target: "/bucket"}).wantStatus(t, http.StatusNoContent)
	server.send(testRequest{method: "DELETE", target: "/bucket"}).wantError(t, errNoSuchBucket)
}

func TestCreateBucketRegion(t *testing.T) {
	server := newTestServer(t)
	configuration := func(region string) string {
		return `<CreateBucketConfiguration xmlns="` + xmlNamespace + `"><LocationConstraint>` + region + `</LocationConstraint></CreateBucketConfiguration>`
	}
	server.send(testRequest{method: "PUT", target: "/bucket", body: configuration("sa-east-1")}).wantError(t, errInvalidArgument)
	server.send(testRequest{method: "PUT", target: "/bucket", body: "<quebrado"}).wantError(t, errMalformedXML)
	server.send(testRequest{method: "HEAD", target: "/bucket"}).wantStatus(t, http.StatusNotFound)
	server.send(testRequest{method: "PUT", target: "/bucket", body: configuration(testRegion)}).wantStatus(t, http.StatusOK)
}

func TestListObjectsV2(t *testing.T) {
	server := newTestServer(t)
	server.createBucket("bucket")
	for _, target := range []string{"/bucket/foto/1", "/bucket/foto/2", "/bucket/a%20%2B%C3%A7%26"} {
		server.put(target, "oi")
	}

	answer := server.send(testRequest{method: "GET", target: "/bucket?delimiter=%2F&encoding-type=url&list-type=2&prefix="})
	answer.wantStatus(t, http.StatusOK)
	var result listObjectsV2Result
	if err := xml.Unmarshal([]byte(answer.body), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Contents) != 1 || len(result.CommonPrefixes) != 1 || result.KeyCount != 2 {
		t.Fatalf("listing = %+v", result)
	}
	object := result.Contents[0]
	if object.Key != "a%20%2B%C3%A7%26" || object.Size != 2 || object.ETag != `"a2e63ee01401aaeca78be023dfbb8c59"` {
		t.Errorf("object = %+v", object)
	}
	if result.CommonPrefixes[0].Prefix != "foto/" {
		t.Errorf("prefix = %q", result.CommonPrefixes[0].Prefix)
	}

	server.send(testRequest{method: "GET", target: "/nada?list-type=2"}).wantError(t, errNoSuchBucket)
}
