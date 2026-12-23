package s3api

import (
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
)

func (s *testServer) createUpload(target string, headers map[string]string) (uploadID string) {
	s.t.Helper()
	answer := s.send(testRequest{method: "POST", target: target + "?uploads=", headers: headers})
	answer.wantStatus(s.t, http.StatusOK)
	var created createUploadResult
	if err := xml.Unmarshal([]byte(answer.body), &created); err != nil || created.UploadID == "" {
		s.t.Fatalf("%v: %s", err, answer.body)
	}
	return created.UploadID
}

// complete conclui com as partes 1, 2, 3... na ordem dos ETags.
func (s *testServer) complete(target, uploadID string, headers map[string]string, etags ...string) testAnswer {
	s.t.Helper()
	var body strings.Builder
	body.WriteString(`<CompleteMultipartUpload xmlns="` + xmlNamespace + `">`)
	for position, etag := range etags {
		fmt.Fprintf(&body, "<Part><PartNumber>%d</PartNumber><ETag>%s</ETag></Part>", position+1, etag)
	}
	body.WriteString("</CompleteMultipartUpload>")
	return s.send(testRequest{method: "POST", target: target + "?uploadId=" + uploadID, body: body.String(), headers: headers})
}

func (s *testServer) putPart(target, uploadID string, number int, body string, headers map[string]string) testAnswer {
	s.t.Helper()
	return s.send(testRequest{method: "PUT", target: fmt.Sprintf("%s?partNumber=%d&uploadId=%s", target, number, uploadID), body: body, headers: headers})
}

func TestMultipartChecksums(t *testing.T) {
	const crc32Of1To9, crc32cOf1To9, nvmeOf1To9 = "y/Q5Jg==", "4waSgw==", "rosUhgp5mIg="
	server := newTestServer(t)
	server.createBucket("bucket")
	tests := []struct {
		name    string
		create  map[string]string
		header  string
		value   string
		kind    string
		refused string
	}{
		{name: "full crc32", create: map[string]string{"X-Amz-Checksum-Algorithm": "CRC32", "X-Amz-Checksum-Type": "FULL_OBJECT"}, header: "X-Amz-Checksum-Crc32", value: crc32Of1To9, kind: "FULL_OBJECT", refused: crc32cOf1To9},
		{name: "full crc32c", create: map[string]string{"X-Amz-Checksum-Algorithm": "CRC32C", "X-Amz-Checksum-Type": "FULL_OBJECT"}, header: "X-Amz-Checksum-Crc32c", value: crc32cOf1To9, kind: "FULL_OBJECT", refused: crc32Of1To9},
		{name: "crc64nvme is always full", create: map[string]string{"X-Amz-Checksum-Algorithm": "CRC64NVME"}, header: "X-Amz-Checksum-Crc64nvme", value: nvmeOf1To9, kind: "FULL_OBJECT", refused: "AAAAAAAAAAA="},
		{name: "composite crc32 by default", create: map[string]string{"X-Amz-Checksum-Algorithm": "CRC32"}, header: "X-Amz-Checksum-Crc32", value: "7kxlUA==-1", kind: "COMPOSITE", refused: crc32Of1To9},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			uploadID := server.createUpload("/bucket/k", tt.create)
			// A parte vai sem checksum: quem calcula é o servidor.
			part := server.putPart("/bucket/k", uploadID, 1, "123456789", nil)
			part.wantStatus(t, http.StatusOK)
			if part.header.Get(tt.header) == "" {
				t.Errorf("the part came back without %s: %v", tt.header, part.header)
			}
			etag := part.header.Get("ETag")
			server.complete("/bucket/k", uploadID, map[string]string{tt.header: tt.refused}, etag).wantError(t, errBadDigest)
			server.complete("/bucket/k", uploadID, map[string]string{"X-Amz-Checksum-Sha256": sha256Hex("")}, etag).wantError(t, errInvalidRequest)
			server.complete("/bucket/k", uploadID, map[string]string{"X-Amz-Mp-Object-Size": "8"}, etag).wantError(t, errInvalidRequest)
			server.complete("/bucket/k", uploadID, map[string]string{tt.header: tt.value, "X-Amz-Checksum-Type": tt.kind, "X-Amz-Mp-Object-Size": "9"}, etag).wantStatus(t, http.StatusOK)

			answer := server.send(testRequest{method: "GET", target: "/bucket/k", headers: map[string]string{"X-Amz-Checksum-Mode": "ENABLED"}})
			if answer.header.Get(tt.header) != tt.value || answer.header.Get("X-Amz-Checksum-Type") != tt.kind || answer.body != "123456789" {
				t.Errorf("GET = %v, %q", answer.header, answer.body)
			}
		})
	}
}

func TestMultipartRefusals(t *testing.T) {
	server := newTestServer(t)
	server.createBucket("bucket")
	for name, headers := range map[string]map[string]string{
		"full sha256":           {"X-Amz-Checksum-Algorithm": "SHA256", "X-Amz-Checksum-Type": "FULL_OBJECT"},
		"composite crc64nvme":   {"X-Amz-Checksum-Algorithm": "CRC64NVME", "X-Amz-Checksum-Type": "COMPOSITE"},
		"type without checksum": {"X-Amz-Checksum-Type": "FULL_OBJECT"},
		"unknown type":          {"X-Amz-Checksum-Algorithm": "CRC32", "X-Amz-Checksum-Type": "OUTRO"},
	} {
		t.Run(name, func(t *testing.T) {
			server.send(testRequest{method: "POST", target: "/bucket/k?uploads=", headers: headers}).wantError(t, errInvalidRequest)
		})
	}
	server.send(testRequest{method: "POST", target: "/bucket/k?uploads=", headers: map[string]string{"X-Amz-Checksum-Algorithm": "XXHASH64"}}).wantError(t, errNotImplemented)
	server.send(testRequest{method: "POST", target: "/bucket/k?uploads=", headers: map[string]string{"X-Amz-Tagging": "a=b"}}).wantError(t, errNotImplemented)
	server.send(testRequest{method: "POST", target: "/outro/k?uploads="}).wantError(t, errNoSuchBucket)

	uploadID := server.createUpload("/bucket/k", map[string]string{"X-Amz-Checksum-Algorithm": "CRC32"})
	for _, number := range []string{"0", "10001", "-1", "x", ""} {
		server.send(testRequest{method: "PUT", target: "/bucket/k?partNumber=" + number + "&uploadId=" + uploadID, body: "x"}).wantError(t, errInvalidArgument)
	}
	server.putPart("/bucket/k", uploadID, 1, "x", map[string]string{"X-Amz-Checksum-Crc32": "AAAAAA=="}).wantError(t, errBadDigest)
	server.putPart("/bucket/outra", uploadID, 1, "x", nil).wantError(t, errNoSuchUpload)
	server.putPart("/bucket/k", "nenhum", 1, "x", nil).wantError(t, errNoSuchUpload)
	if left := server.segments(); len(left) != 0 {
		t.Errorf("segments = %q", left)
	}
	server.complete("/bucket/k", uploadID, nil).wantError(t, errMalformedXML)
	server.complete("/bucket/k", uploadID, nil, "nenhum").wantError(t, errInvalidPart)
	server.send(testRequest{method: "POST", target: "/bucket/k?uploadId=" + uploadID, body: "<Complete"}).wantError(t, errMalformedXML)
	server.send(testRequest{method: "DELETE", target: "/bucket/k?uploadId=nenhum"}).wantError(t, errNoSuchUpload)
	server.send(testRequest{method: "GET", target: "/bucket/k?uploadId=nenhum"}).wantError(t, errNoSuchUpload)
	server.send(testRequest{method: "HEAD", target: "/bucket/k"}).wantStatus(t, http.StatusNotFound)
}

func TestListUploadsAndPartsPages(t *testing.T) {
	server := newTestServer(t)
	server.createBucket("bucket")
	want := []string{}
	for _, key := range []string{"a b", "a b", "a b", "pasta/x", "pasta/y", "z"} {
		want = append(want, server.createUpload("/bucket/"+strings.ReplaceAll(key, " ", "%20"), nil))
	}

	found := []string{}
	target := "/bucket?max-uploads=2&uploads="
	for range want {
		var page listUploadsResult
		answer := server.send(testRequest{method: "GET", target: target})
		if err := xml.Unmarshal([]byte(answer.body), &page); err != nil {
			t.Fatalf("%v: %s", err, answer.body)
		}
		for _, upload := range page.Uploads {
			found = append(found, upload.UploadID)
		}
		if !page.IsTruncated {
			break
		}
		target = "/bucket?key-marker=" + url.PathEscape(page.NextKeyMarker) + "&max-uploads=2&upload-id-marker=" + page.NextUploadIDMarker + "&uploads="
	}
	if !slices.Equal(found, want) {
		t.Errorf("uploads = %q, want %q", found, want)
	}

	var grouped listUploadsResult
	answer := server.send(testRequest{method: "GET", target: "/bucket?delimiter=%2F&encoding-type=url&uploads="})
	if err := xml.Unmarshal([]byte(answer.body), &grouped); err != nil || len(grouped.Uploads) != 4 || len(grouped.CommonPrefixes) != 1 || grouped.Uploads[0].Key != "a%20b" {
		t.Errorf("grouped = %+v, %v", grouped, err)
	}

	for number := range 5 {
		server.putPart("/bucket/z", want[5], number+1, fmt.Sprint(number), nil).wantStatus(t, http.StatusOK)
	}
	numbers, marker := []int{}, 0
	for range 5 {
		var page listPartsResult
		answer := server.send(testRequest{method: "GET", target: fmt.Sprintf("/bucket/z?max-parts=2&part-number-marker=%d&uploadId=%s", marker, want[5])})
		if err := xml.Unmarshal([]byte(answer.body), &page); err != nil {
			t.Fatalf("%v: %s", err, answer.body)
		}
		for _, part := range page.Parts {
			numbers = append(numbers, part.PartNumber)
		}
		marker = page.NextPartNumberMarker
		if !page.IsTruncated {
			break
		}
	}
	if !slices.Equal(numbers, []int{1, 2, 3, 4, 5}) {
		t.Errorf("parts = %v", numbers)
	}
}
