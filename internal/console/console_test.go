package console

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"go.etcd.io/bbolt"

	"github.com/edsuuu/blobyard/internal/auth"
	"github.com/edsuuu/blobyard/internal/s3api"
	"github.com/edsuuu/blobyard/internal/store"
)

const (
	testKey    = "BLOBYARDTESTE"
	testSecret = "blobyard-teste-segredo"
)

type testConsole struct {
	t       *testing.T
	server  *httptest.Server
	handler *Server
	client  *http.Client
	csrf    string
	store   *store.Store
}

func newTestConsole(t *testing.T) *testConsole {
	t.Helper()
	folder := t.TempDir()
	objects, err := store.Open(folder)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { objects.Close() })
	root, err := auth.NewRoot(testKey, testSecret)
	if err != nil {
		t.Fatal(err)
	}
	keys := auth.New(root, objects.Index())
	handler := New(objects, keys, Settings{AccessKey: testKey, Secret: testSecret, Region: "us-east-1", APIPort: "9000", DataFolder: folder})
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &testConsole{t: t, server: server, handler: handler, client: &http.Client{Jar: jar}, store: objects}
}

// do manda o cabeçalho anti-CSRF quando há token; answer recebe o JSON de uma resposta 2xx.
func (c *testConsole) do(method, path string, body, answer any) *http.Response {
	c.t.Helper()
	var reader io.Reader
	switch content := body.(type) {
	case nil:
	case string:
		reader = strings.NewReader(content)
	default:
		raw, err := json.Marshal(content)
		if err != nil {
			c.t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	}
	request, err := http.NewRequest(method, c.server.URL+path, reader)
	if err != nil {
		c.t.Fatal(err)
	}
	if c.csrf != "" {
		request.Header.Set("X-Blobyard-CSRF", c.csrf)
	}
	response, err := c.client.Do(request)
	if err != nil {
		c.t.Fatal(err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		c.t.Fatal(err)
	}
	response.Body = io.NopCloser(bytes.NewReader(raw))
	if answer != nil && response.StatusCode < 300 {
		if err := json.Unmarshal(raw, answer); err != nil {
			c.t.Fatalf("%s %s: %v: %s", method, path, err, raw)
		}
	}
	return response
}

func (c *testConsole) want(status int, method, path string, body, answer any) *http.Response {
	c.t.Helper()
	response := c.do(method, path, body, answer)
	if response.StatusCode != status {
		raw, _ := io.ReadAll(response.Body)
		c.t.Fatalf("%s %s = %d %s, esperado %d", method, path, response.StatusCode, raw, status)
	}
	return response
}

func (c *testConsole) login() {
	c.t.Helper()
	c.csrf = "login"
	var session struct{ CSRF string }
	c.want(http.StatusOK, "POST", "/api/session", map[string]string{"accessKey": testKey, "secretKey": testSecret}, &session)
	c.csrf = session.CSRF
}

func TestSessionAndCSRF(t *testing.T) {
	console := newTestConsole(t)
	console.want(http.StatusUnauthorized, "GET", "/api/buckets", nil, nil)
	console.want(http.StatusUnauthorized, "GET", "/api/session", nil, nil)

	credentials := map[string]string{"accessKey": testKey, "secretKey": testSecret}
	console.want(http.StatusForbidden, "POST", "/api/session", credentials, nil)

	console.csrf = "login"
	console.want(http.StatusUnauthorized, "POST", "/api/session", map[string]string{"accessKey": testKey, "secretKey": "errada-errada-errada"}, nil)
	response := console.want(http.StatusOK, "POST", "/api/session", credentials, nil)
	cookie := response.Cookies()[0]
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/" {
		t.Errorf("cookie = %+v", cookie)
	}

	console.login()
	console.want(http.StatusOK, "GET", "/api/session", nil, nil)
	token := console.csrf
	for _, wrong := range []string{"", "outro"} {
		console.csrf = wrong
		console.want(http.StatusForbidden, "POST", "/api/buckets", map[string]string{"name": "fotos"}, nil)
		console.want(http.StatusForbidden, "DELETE", "/api/session", nil, nil)
	}
	console.csrf = token
	console.want(http.StatusNoContent, "DELETE", "/api/session", nil, nil)
	console.want(http.StatusUnauthorized, "GET", "/api/buckets", nil, nil)
}

func TestLoginLockAfterFiveFailures(t *testing.T) {
	console := newTestConsole(t)
	now := time.Now()
	console.handler.sessions.now = func() time.Time { return now }
	console.csrf = "login"
	wrong := map[string]string{"accessKey": testKey, "secretKey": "errada-errada-errada"}
	right := map[string]string{"accessKey": testKey, "secretKey": testSecret}
	for range 5 {
		console.want(http.StatusUnauthorized, "POST", "/api/session", wrong, nil)
	}
	response := console.want(http.StatusTooManyRequests, "POST", "/api/session", wrong, nil)
	if response.Header.Get("Retry-After") == "" {
		t.Error("sem Retry-After")
	}
	console.want(http.StatusTooManyRequests, "POST", "/api/session", right, nil)
	now = now.Add(2 * time.Minute)
	console.want(http.StatusOK, "POST", "/api/session", right, nil)
}

// Segura o corpo de várias tentativas ao mesmo tempo: a trava tem de valer mesmo assim.
func TestLoginLockHoldsAgainstParallelAttempts(t *testing.T) {
	console := newTestConsole(t)
	const attempts = 20
	wrong := `{"accessKey":"` + testKey + `","secretKey":"errada-errada-errada"}`
	bodies := make([]*io.PipeWriter, attempts)
	statuses := make(chan int, attempts)
	for i := range attempts {
		reader, writer := io.Pipe()
		bodies[i] = writer
		request := httptest.NewRequest("POST", "/api/session", reader)
		request.Header.Set("X-Blobyard-CSRF", "login")
		go func() {
			recorder := httptest.NewRecorder()
			console.handler.ServeHTTP(recorder, request)
			statuses <- recorder.Code
		}()
	}
	// Escrever um byte só volta quando o servidor já está lendo o corpo.
	for _, body := range bodies {
		if _, err := io.WriteString(body, wrong[:1]); err != nil {
			t.Fatal(err)
		}
	}
	for _, body := range bodies {
		go func() {
			io.WriteString(body, wrong[1:])
			body.Close()
		}()
	}
	tried := 0
	for range attempts {
		if <-statuses == http.StatusUnauthorized {
			tried++
		}
	}
	if tried != 5 {
		t.Errorf("%d tentativas conferidas, quero 5", tried)
	}
}

func TestStaticPagesAndHeaders(t *testing.T) {
	console := newTestConsole(t)
	for path, kind := range map[string]string{"/": "text/html", "/app.css": "text/css", "/app.js": "text/javascript", "/healthz": "application/json"} {
		response := console.want(http.StatusOK, "GET", path, nil, nil)
		if !strings.HasPrefix(response.Header.Get("Content-Type"), kind) {
			t.Errorf("%s: Content-Type = %q", path, response.Header.Get("Content-Type"))
		}
		if policy := response.Header.Get("Content-Security-Policy"); !strings.Contains(policy, "default-src 'self'") {
			t.Errorf("%s: CSP = %q", path, policy)
		}
		if response.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: sem nosniff", path)
		}
	}
}

type listing struct {
	Prefixes []string
	Entries  []struct {
		Key, VersionID   string
		Size             int64
		IsLatest, Marker bool
	}
	Next *struct{ Key, VersionID string }
}

func (c *testConsole) list(query string) listing {
	c.t.Helper()
	var found listing
	c.want(http.StatusOK, "GET", "/api/buckets/fotos/objects?"+query, nil, &found)
	return found
}

func TestObjectsVersionsAndSignedLink(t *testing.T) {
	console := newTestConsole(t)
	console.login()
	console.want(http.StatusCreated, "POST", "/api/buckets", map[string]string{"name": "fotos"}, nil)
	console.want(http.StatusConflict, "POST", "/api/buckets", map[string]string{"name": "fotos"}, nil)
	console.want(http.StatusBadRequest, "POST", "/api/buckets", map[string]string{"name": "A"}, nil)

	const html = "<img src=x onerror=alert(1)>"
	object := "/api/buckets/fotos/object?key=" + url.QueryEscape("viagem/a..b/"+html)
	console.want(http.StatusCreated, "PUT", object, "primeira", nil)
	console.want(http.StatusCreated, "PUT", "/api/buckets/fotos/object?key=raiz.txt", "raiz", nil)

	found := console.list("prefix=")
	if len(found.Prefixes) != 1 || found.Prefixes[0] != "viagem/" || len(found.Entries) != 1 || found.Entries[0].Key != "raiz.txt" {
		t.Fatalf("raiz = %+v", found)
	}

	download := console.want(http.StatusOK, "GET", "/api/buckets/fotos/download?key="+url.QueryEscape("viagem/a..b/"+html), nil, nil)
	content, _ := io.ReadAll(download.Body)
	disposition := download.Header.Get("Content-Disposition")
	if string(content) != "primeira" || !strings.HasPrefix(disposition, "attachment") || download.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("download = %q %q %v", content, disposition, download.Header)
	}

	console.want(http.StatusNoContent, "PUT", "/api/buckets/fotos/versioning", map[string]bool{"enabled": true}, nil)
	console.want(http.StatusCreated, "PUT", object, "segunda", nil)
	console.want(http.StatusNoContent, "DELETE", object, nil, nil)

	versions := console.list("versions=1&prefix=" + url.QueryEscape("viagem/a..b/"))
	if len(versions.Entries) != 3 || !versions.Entries[0].Marker || !versions.Entries[0].IsLatest {
		t.Fatalf("versões = %+v", versions.Entries)
	}
	marker, second, first := versions.Entries[0], versions.Entries[1], versions.Entries[2]

	console.want(http.StatusBadRequest, "POST", "/api/buckets/fotos/restore?key="+url.QueryEscape(marker.Key)+"&versionId="+marker.VersionID, nil, nil)
	console.want(http.StatusCreated, "POST", "/api/buckets/fotos/restore?key="+url.QueryEscape(first.Key)+"&versionId="+first.VersionID, nil, nil)
	var detail struct {
		ETag, VersionID string
		Size, Blocks    int64
		Headers         map[string]string
		Checksums       map[string]string
	}
	console.want(http.StatusOK, "GET", object, nil, &detail)
	if detail.Size != int64(len("primeira")) || detail.Blocks != 1 || detail.Checksums["crc64nvme"] == "" {
		t.Errorf("restaurada = %+v", detail)
	}
	console.want(http.StatusNoContent, "DELETE", object+"&versionId="+second.VersionID, nil, nil)
	if after := console.list("versions=1&prefix=viagem/a..b/"); len(after.Entries) != 3 {
		t.Errorf("depois de apagar uma versão = %+v", after.Entries)
	}

	s3 := httptest.NewServer(s3api.New(console.store, console.handler.auth, "us-east-1", ""))
	defer s3.Close()
	var link struct{ URL string }
	console.want(http.StatusOK, "POST", "/api/buckets/fotos/link", map[string]any{"key": first.Key, "expires": 60, "endpoint": s3.URL}, &link)
	answer, err := http.Get(link.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer answer.Body.Close()
	signed, _ := io.ReadAll(answer.Body)
	if answer.StatusCode != http.StatusOK || string(signed) != "primeira" {
		t.Errorf("link assinado = %d %q (%s)", answer.StatusCode, signed, link.URL)
	}
	for _, refused := range []map[string]any{
		{"key": first.Key, "expires": 8 * 24 * 3600, "endpoint": s3.URL},
		{"key": first.Key, "expires": 60, "endpoint": "javascript:alert(1)"},
		{"key": first.Key, "expires": 60, "endpoint": s3.URL + "/caminho"},
		{"key": "", "expires": 60, "endpoint": s3.URL},
	} {
		console.want(http.StatusBadRequest, "POST", "/api/buckets/fotos/link", refused, nil)
	}

	console.want(http.StatusConflict, "DELETE", "/api/buckets/fotos", nil, nil)
}

func TestKeys(t *testing.T) {
	console := newTestConsole(t)
	console.login()
	var created struct {
		AccessKey, Secret string
		ReadOnly          bool
	}
	console.want(http.StatusBadRequest, "POST", "/api/keys", map[string]any{"buckets": []string{}}, nil)
	console.want(http.StatusCreated, "POST", "/api/keys", map[string]any{"buckets": []string{"fotos"}, "readOnly": true}, &created)
	if created.AccessKey == "" || created.Secret == "" || !created.ReadOnly {
		t.Fatalf("criada = %+v", created)
	}
	listed := console.want(http.StatusOK, "GET", "/api/keys", nil, nil)
	raw, _ := io.ReadAll(listed.Body)
	if !strings.Contains(string(raw), created.AccessKey) || strings.Contains(string(raw), created.Secret) {
		t.Errorf("lista = %s", raw)
	}

	token := console.csrf
	console.csrf = "login"
	console.want(http.StatusUnauthorized, "POST", "/api/session", map[string]string{"accessKey": created.AccessKey, "secretKey": created.Secret}, nil)
	console.csrf = token

	console.want(http.StatusNoContent, "DELETE", "/api/keys/"+created.AccessKey, nil, nil)
	console.want(http.StatusNotFound, "DELETE", "/api/keys/"+created.AccessKey, nil, nil)
}

func TestHealth(t *testing.T) {
	console := newTestConsole(t)
	console.login()
	console.want(http.StatusCreated, "POST", "/api/buckets", map[string]string{"name": "fotos"}, nil)
	console.want(http.StatusCreated, "PUT", "/api/buckets/fotos/object?key=bom", "conteúdo", nil)
	upload, err := console.store.CreateUpload("fotos", store.Upload{Key: "grande"})
	if err != nil {
		t.Fatal(err)
	}
	version, err := console.store.Head("fotos", "bom", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := console.store.MarkCorrupt(store.Object{Bucket: "fotos", Key: "bom", Version: version}); err != nil {
		t.Fatal(err)
	}

	type health struct {
		Free, Total, Used uint64
		WritesSuspended   bool
		Corrupted         []struct{ Bucket, Key, VersionID string }
		Uploads           []struct{ Bucket, Key, ID string }
		LastScrub         *struct{ Versions int }
	}
	var found health
	console.want(http.StatusOK, "GET", "/api/health", nil, &found)
	if found.Total == 0 || found.Free == 0 || found.Used == 0 || found.LastScrub != nil {
		t.Errorf("saúde = %+v", found)
	}
	if len(found.Corrupted) != 1 || found.Corrupted[0].Key != "bom" || len(found.Uploads) != 1 || found.Uploads[0].ID != upload.ID {
		t.Fatalf("saúde = %+v", found)
	}
	console.want(http.StatusNoContent, "DELETE", "/api/buckets/fotos/uploads?key=grande&uploadId="+upload.ID, nil, nil)
	console.want(http.StatusNotFound, "DELETE", "/api/buckets/fotos/uploads?key=grande&uploadId="+upload.ID, nil, nil)

	console.store.Index().Commit = func(func(*bbolt.Tx) error) error { return errors.New("disco falhou") }
	console.want(http.StatusServiceUnavailable, "POST", "/api/buckets", map[string]string{"name": "outro"}, nil)
	console.want(http.StatusOK, "GET", "/api/health", nil, &found)
	if !found.WritesSuspended {
		t.Error("escrita suspensa não aparece")
	}
	console.want(http.StatusServiceUnavailable, "GET", "/healthz", nil, nil)
}
