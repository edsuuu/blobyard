package s3api

import (
	"cmp"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edsuuu/blobyard/internal/auth"
	"github.com/edsuuu/blobyard/internal/store"
)

const (
	testAccessKey = "BLOBYARDTESTE"
	testSecret    = "blobyard-teste-segredo"
	testRegion    = "us-east-1"
	testDomain    = "s3.blobyard.test"
)

type testServer struct {
	*httptest.Server
	t       *testing.T
	folder  string
	objects *store.Store
	keys    *auth.Auth
}

func newTestServer(t *testing.T) *testServer {
	t.Helper()
	folder := t.TempDir()
	objects, err := store.Open(folder)
	if err != nil {
		t.Fatal(err)
	}
	root, err := auth.NewRoot(testAccessKey, testSecret)
	if err != nil {
		t.Fatal(err)
	}
	keys := auth.New(root, objects.Index())
	server := httptest.NewServer(New(objects, keys, testRegion, testDomain))
	t.Cleanup(func() {
		server.Close()
		objects.Close()
	})
	return &testServer{Server: server, t: t, folder: folder, objects: objects, keys: keys}
}

type testRequest struct {
	method  string
	target  string
	host    string
	body    string
	headers map[string]string
	// accessKey e secret vazios são os da chave raiz.
	accessKey string
	secret    string
	// tamper altera a requisição depois de assinada.
	tamper func(request *http.Request)
}

type testAnswer struct {
	status int
	header http.Header
	body   string
}

func (s *testServer) send(wanted testRequest) testAnswer {
	s.t.Helper()
	answer, err := s.try(wanted)
	if err != nil {
		s.t.Fatal(err)
	}
	return answer
}

// try assina à mão, sem passar pelo código de produção, e nunca segue redirecionamento. O erro é
// o de resposta cortada no meio.
func (s *testServer) try(wanted testRequest) (testAnswer, error) {
	s.t.Helper()
	path, query, _ := strings.Cut(wanted.target, "?")
	decoded, err := url.PathUnescape(path)
	if err != nil {
		s.t.Fatal(err)
	}
	request, err := http.NewRequest(wanted.method, s.URL, strings.NewReader(wanted.body))
	if err != nil {
		s.t.Fatal(err)
	}
	request.URL.Path, request.URL.RawPath, request.URL.RawQuery = decoded, path, query
	if wanted.host != "" {
		request.Host = wanted.host
	}

	now := time.Now().UTC()
	request.Header.Set("X-Amz-Date", now.Format("20060102T150405Z"))
	request.Header.Set("X-Amz-Content-Sha256", sha256Hex(wanted.body))
	for name, value := range wanted.headers {
		request.Header.Set(name, value)
	}
	sign(request, path, query, cmp.Or(wanted.accessKey, testAccessKey), cmp.Or(wanted.secret, testSecret))
	if wanted.tamper != nil {
		wanted.tamper(request)
	}

	return s.do(request)
}

func (s *testServer) do(request *http.Request) (testAnswer, error) {
	s.t.Helper()
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		s.t.Fatal(err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	return testAnswer{status: response.StatusCode, header: response.Header, body: string(raw)}, err
}

// sign espera caminho já codificado e query com no máximo um parâmetro por nome, em ordem.
func sign(request *http.Request, path, query, accessKey, secret string) {
	names := []string{"host"}
	for name := range request.Header {
		names = append(names, strings.ToLower(name))
	}
	slices.Sort(names)

	host := request.Host
	if host == "" {
		host = request.URL.Host
	}
	var canonical strings.Builder
	canonical.WriteString(request.Method + "\n" + path + "\n" + query + "\n")
	for _, name := range names {
		value := request.Header.Get(name)
		if name == "host" {
			value = host
		}
		canonical.WriteString(name + ":" + value + "\n")
	}
	signed := strings.Join(names, ";")
	canonical.WriteString("\n" + signed + "\n" + request.Header.Get("X-Amz-Content-Sha256"))

	signature := signText(request, secret, "AWS4-HMAC-SHA256", sha256Hex(canonical.String()))
	request.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+accessKey+"/"+testScope(request)+
		", SignedHeaders="+signed+", Signature="+signature)
}

func testScope(request *http.Request) string {
	date, _, _ := strings.Cut(request.Header.Get("X-Amz-Date"), "T")
	return date + "/" + testRegion + "/s3/aws4_request"
}

// signText assina lines com o carimbo e o escopo da requisição, como pedem os cabeçalhos e cada
// pedaço de um corpo aws-chunked.
func signText(request *http.Request, secret, kind string, lines ...string) string {
	text := strings.Join(append([]string{kind, request.Header.Get("X-Amz-Date"), testScope(request)}, lines...), "\n")
	key := []byte("AWS4" + secret)
	for _, part := range append(strings.Split(testScope(request), "/"), text) {
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(part))
		key = mac.Sum(nil)
	}
	return hex.EncodeToString(key)
}

func sha256Hex(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func (a testAnswer) wantStatus(t *testing.T, status int) {
	t.Helper()
	if a.status != status {
		t.Fatalf("status = %d, want %d; body: %s", a.status, status, a.body)
	}
}

func (a testAnswer) wantError(t *testing.T, wanted *apiError) {
	t.Helper()
	var received errorResult
	if err := xml.Unmarshal([]byte(a.body), &received); err != nil {
		t.Fatalf("status %d without error XML: %q", a.status, a.body)
	}
	if a.status != wanted.status || received.Code != wanted.code {
		t.Fatalf("answer = %d %s, want %d %s", a.status, received.Code, wanted.status, wanted.code)
	}
	if received.RequestID == "" || received.RequestID != a.header.Get("X-Amz-Request-Id") {
		t.Errorf("request id = %q in body, %q in header", received.RequestID, a.header.Get("X-Amz-Request-Id"))
	}
}

func (s *testServer) createBucket(name string) {
	s.t.Helper()
	s.send(testRequest{method: "PUT", target: "/" + name}).wantStatus(s.t, http.StatusOK)
}

func (s *testServer) put(target, body string) {
	s.t.Helper()
	s.send(testRequest{method: "PUT", target: target, body: body}).wantStatus(s.t, http.StatusOK)
}

func (s *testServer) wantContent(target, body string) {
	s.t.Helper()
	answer := s.send(testRequest{method: "GET", target: target})
	answer.wantStatus(s.t, http.StatusOK)
	if answer.body != body {
		s.t.Errorf("GET %s returned %d bytes, not the %d sent", target, len(answer.body), len(body))
	}
}
