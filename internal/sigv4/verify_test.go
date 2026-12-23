package sigv4

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const (
	docAccessKey = "AKIAIOSFODNN7EXAMPLE"
	docSecret    = "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"
	emptySHA256  = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
)

var docTime = time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC)

type docRequest struct {
	method    string
	target    string
	headers   map[string]string
	signed    string
	signature string
}

func (d docRequest) build() *http.Request {
	request := httptest.NewRequest(d.method, d.target, nil)
	request.Host = "examplebucket.s3.amazonaws.com"
	request.Header.Set("X-Amz-Date", "20130524T000000Z")
	request.Header.Set("X-Amz-Content-Sha256", emptySHA256)
	for name, value := range d.headers {
		request.Header.Set(name, value)
	}
	request.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+docAccessKey+"/20130524/us-east-1/s3/aws4_request,"+
		"SignedHeaders="+d.signed+",Signature="+d.signature)
	return request
}

func check(request *http.Request, now time.Time) error {
	signature, err := Parse(request)
	if err != nil {
		return err
	}
	return signature.Check(request, docSecret, "us-east-1", now)
}

var docGetObject = docRequest{
	method:    "GET",
	target:    "/test.txt",
	headers:   map[string]string{"Range": "bytes=0-9"},
	signed:    "host;range;x-amz-content-sha256;x-amz-date",
	signature: "f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41",
}

// Exemplos da página da AWS "Signature Calculations for the Authorization Header".
func TestCheckAcceptsTheDocumentedExamples(t *testing.T) {
	examples := map[string]docRequest{
		"get object": docGetObject,
		"put object": {
			method: "PUT",
			target: "/test$file.text",
			headers: map[string]string{
				"Date":                 "Fri, 24 May 2013 00:00:00 GMT",
				"X-Amz-Storage-Class":  "REDUCED_REDUNDANCY",
				"X-Amz-Content-Sha256": "44ce7dd67c959e0d3524ffac1771dfbba87d2b6b4b4e99e42034a8b803f8b072",
			},
			signed:    "date;host;x-amz-content-sha256;x-amz-date;x-amz-storage-class",
			signature: "98ad721746da40c64f1a55b78f14c238d841ea1380cd77a1b5971af0ece108bd",
		},
		"query without value": {
			method:    "GET",
			target:    "/?lifecycle",
			signed:    "host;x-amz-content-sha256;x-amz-date",
			signature: "fea454ca298b7da1c68078a5d1bdbfbbe0d65c699e0f91ac7a200a0136783543",
		},
		"query out of order": {
			method:    "GET",
			target:    "/?prefix=J&max-keys=2",
			signed:    "host;x-amz-content-sha256;x-amz-date",
			signature: "34b48302e7b5fa45bde8084f4b7868a86f0a534bc59db6670ed5711ef69dc6f7",
		},
	}
	for name, example := range examples {
		t.Run(name, func(t *testing.T) {
			if err := check(example.build(), docTime.Add(14*time.Minute)); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestCheckRefuses(t *testing.T) {
	tests := []struct {
		name   string
		change func(request *http.Request)
		now    time.Time
		want   error
	}{
		{name: "late clock", now: docTime.Add(16 * time.Minute), want: ErrSkewed},
		{name: "early clock", now: docTime.Add(-16 * time.Minute), want: ErrSkewed},
		{name: "changed header", want: ErrMismatch, change: func(request *http.Request) { request.Header.Set("Range", "bytes=0-10") }},
		{name: "changed path", want: ErrMismatch, change: func(request *http.Request) { request.URL.Path = "/test.txt/" }},
		{name: "changed query", want: ErrMismatch, change: func(request *http.Request) { request.URL.RawQuery = "acl" }},
		{name: "changed method", want: ErrMismatch, change: func(request *http.Request) { request.Method = "DELETE" }},
		{name: "changed host", want: ErrMismatch, change: func(request *http.Request) { request.Host = "other.s3.amazonaws.com" }},
		{name: "unsigned amz header", want: ErrUnsignedHeader, change: func(request *http.Request) { request.Header.Set("X-Amz-Acl", "private") }},
		{name: "no authorization", want: ErrAnonymous, change: func(request *http.Request) { request.Header.Del("Authorization") }},
		{name: "no date", want: ErrMalformed, change: func(request *http.Request) { request.Header.Del("X-Amz-Date") }},
		{name: "no payload hash", want: ErrMalformed, change: func(request *http.Request) { request.Header.Del("X-Amz-Content-Sha256") }},
		{name: "date of another day", want: ErrMalformed, change: func(request *http.Request) { request.Header.Set("X-Amz-Date", "20130525T000000Z") }},
		{name: "old signature version", want: ErrMalformed, change: func(request *http.Request) { request.Header.Set("Authorization", "AWS key:signature") }},
		{name: "another region", want: ErrMalformed, change: replaceAuthorization("us-east-1", "sa-east-1")},
		{name: "another service", want: ErrMalformed, change: replaceAuthorization("/s3/", "/ec2/")},
		{name: "short credential", want: ErrMalformed, change: replaceAuthorization("/aws4_request", "")},
		{name: "host not signed", want: ErrMalformed, change: replaceAuthorization("host;", "")},
		{name: "empty signature", want: ErrMismatch, change: replaceAuthorization("Signature="+docGetObject.signature, "Signature=")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := docGetObject.build()
			if tt.change != nil {
				tt.change(request)
			}
			now := tt.now
			if now.IsZero() {
				now = docTime
			}
			if err := check(request, now); !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func replaceAuthorization(old, replacement string) func(request *http.Request) {
	return func(request *http.Request) {
		request.Header.Set("Authorization", strings.Replace(request.Header.Get("Authorization"), old, replacement, 1))
	}
}

func TestCanonicalQuerySortsByNameThenValue(t *testing.T) {
	got, err := canonicalQuery("b=2&a-b=1&a=2&a=1&c=%2f+%C3%A7")
	want := "a=1&a=2&a-b=1&b=2&c=%2F%20%C3%A7"
	if err != nil || got != want {
		t.Errorf("canonicalQuery() = %q, %v; want %q", got, err, want)
	}
	if _, err := canonicalQuery("a=%zz"); !errors.Is(err, ErrMalformed) {
		t.Errorf("broken escape: %v, want ErrMalformed", err)
	}
}
