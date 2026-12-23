package sigv4

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// docPresignedURL é o exemplo da página da AWS "Authenticating Requests: Using Query Parameters".
const docPresignedURL = "https://examplebucket.s3.amazonaws.com/test.txt?X-Amz-Algorithm=AWS4-HMAC-SHA256" +
	"&X-Amz-Credential=AKIAIOSFODNN7EXAMPLE%2F20130524%2Fus-east-1%2Fs3%2Faws4_request&X-Amz-Date=20130524T000000Z" +
	"&X-Amz-Expires=86400&X-Amz-SignedHeaders=host" +
	"&X-Amz-Signature=aeeed9bbccd4d02ee5c0109b86d86835f995330da4c265957d157751f604d404"

func TestCheckAcceptsTheDocumentedPresignedURL(t *testing.T) {
	request := httptest.NewRequest("GET", docPresignedURL, nil)
	if err := check(request, docTime.Add(24*time.Hour)); err != nil {
		t.Error(err)
	}
	signature, err := Parse(request)
	if err != nil || signature.PayloadHash != UnsignedPayload || signature.AccessKey != docAccessKey {
		t.Errorf("Parse() = %+v, %v", signature, err)
	}
}

func TestPresignBuildsTheDocumentedURL(t *testing.T) {
	target := url.URL{Scheme: "https", Host: "examplebucket.s3.amazonaws.com", Path: "/test.txt"}
	credential := Credential{AccessKey: docAccessKey, Secret: docSecret, Region: "us-east-1"}
	got, err := Presign("GET", target, credential, 24*time.Hour, docTime)
	if err != nil || got != docPresignedURL {
		t.Errorf("Presign() = %s, %v", got, err)
	}
	for _, expires := range []time.Duration{0, time.Millisecond, MaxExpires + time.Second} {
		if _, err := Presign("GET", target, credential, expires, docTime); !errors.Is(err, ErrMalformed) {
			t.Errorf("expires %v: %v, want ErrMalformed", expires, err)
		}
	}
}

func TestPresignKeepsTheQueryAndHardKeys(t *testing.T) {
	target := url.URL{Scheme: "http", Host: "127.0.0.1:4160", Path: "/b/a//b/../é +%?.txt", RawQuery: "versionId=null"}
	credential := Credential{AccessKey: docAccessKey, Secret: docSecret, Region: "us-east-1"}
	signed, err := Presign("PUT", target, credential, time.Minute, docTime)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest("PUT", signed, strings.NewReader("x"))
	if request.URL.Path != target.Path || request.URL.Query().Get("versionId") != "null" {
		t.Errorf("URL = %s", signed)
	}
	if err := check(request, docTime); err != nil {
		t.Error(err)
	}
}

func TestCheckRefusesPresigned(t *testing.T) {
	tests := []struct {
		name   string
		old    string
		new    string
		now    time.Time
		change func(request *http.Request)
		want   error
	}{
		{name: "expired", now: docTime.Add(24*time.Hour + time.Second), want: ErrExpired},
		{name: "from the future", now: docTime.Add(-16 * time.Minute), want: ErrSkewed},
		{name: "changed path", old: "/test.txt", new: "/other.txt", want: ErrMismatch},
		{name: "longer validity", old: "Expires=86400", new: "Expires=86401", want: ErrMismatch},
		{name: "extra parameter", old: "?", new: "?versionId=1&", want: ErrMismatch},
		{name: "eight days", old: "Expires=86400", new: "Expires=691200", want: ErrMalformed},
		{name: "zero validity", old: "Expires=86400", new: "Expires=0", want: ErrMalformed},
		{name: "negative validity", old: "Expires=86400", new: "Expires=-1", want: ErrMalformed},
		{name: "overflowing validity", old: "Expires=86400", new: "Expires=99999999999999999999", want: ErrMalformed},
		{name: "no validity", old: "&X-Amz-Expires=86400", new: "", want: ErrMalformed},
		{name: "another algorithm", old: "AWS4-HMAC-SHA256", new: "AWS4-ECDSA-P256-SHA256", want: ErrMalformed},
		{name: "no signature", old: "&X-Amz-Signature=", new: "&other=", want: ErrMismatch},
		{name: "host not signed", old: "SignedHeaders=host", new: "SignedHeaders=range", want: ErrMalformed},
		{name: "another region", old: "us-east-1", new: "sa-east-1", want: ErrMalformed},
		{name: "changed method", want: ErrMismatch, change: func(request *http.Request) { request.Method = "DELETE" }},
		{name: "unsigned amz header", want: ErrUnsignedHeader, change: func(request *http.Request) { request.Header.Set("X-Amz-Acl", "public-read") }},
		{name: "two signatures", want: ErrMalformed, change: func(request *http.Request) { request.Header.Set("Authorization", "AWS4-HMAC-SHA256 x") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := httptest.NewRequest("GET", strings.Replace(docPresignedURL, tt.old, tt.new, 1), nil)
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

// O AWS CLI v1 assina URL em SigV2 por padrão; a recusa tem de dizer o que fazer.
func TestParseExplainsSigV2URL(t *testing.T) {
	request := httptest.NewRequest("GET", "/b/k?AWSAccessKeyId=x&Signature=y&Expires=1", nil)
	if _, err := Parse(request); !errors.Is(err, ErrMalformed) || !IsPresigned(request) {
		t.Errorf("err = %v, want ErrMalformed", err)
	}
}
