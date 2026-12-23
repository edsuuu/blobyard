// Package s3api traduz HTTP do S3 para o motor.
package s3api

import (
	"crypto/rand"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/edsuuu/blobyard/internal/auth"
	"github.com/edsuuu/blobyard/internal/core"
	"github.com/edsuuu/blobyard/internal/store"
)

type Server struct {
	store  *store.Store
	auth   *auth.Auth
	region string
	domain string
}

// New recebe em domain o nome base do estilo de host virtual; vazio desliga.
func New(objects *store.Store, keys *auth.Auth, region, domain string) *Server {
	return &Server{store: objects, auth: keys, region: region, domain: strings.ToLower(domain)}
}

type level int

const (
	serviceLevel level = iota
	bucketLevel
	objectLevel
)

type route struct {
	method string
	level  level
	// marker é o parâmetro que identifica a operação; vazio é a operação principal do recurso.
	marker     string
	parameters []string
	// headers são os de unsupportedHeaders que esta rota atende.
	headers []string
	mode    auth.Mode
	handle  func(s *Server, w http.ResponseWriter, c *call) error
}

var (
	listParameters = []string{"prefix", "delimiter", "encoding-type"}
	readParameters = append([]string{"versionId"}, slices.Sorted(maps.Keys(responseOverrides))...)
	readHeaders    = []string{"If-Match", "If-Modified-Since", "If-None-Match", "If-Unmodified-Since"}
)

// routes é lida em ordem: a rota com marker vem antes da rota sem marker do mesmo recurso.
var routes = []route{
	{method: http.MethodGet, level: serviceLevel, mode: auth.Read, handle: (*Server).listBuckets},

	{method: http.MethodGet, level: bucketLevel, marker: "list-type", mode: auth.Read, handle: (*Server).listObjectsV2, parameters: with(listParameters, "max-keys", "fetch-owner", "start-after", "continuation-token")},
	{method: http.MethodGet, level: bucketLevel, marker: "versions", mode: auth.Read, handle: (*Server).listObjectVersions, parameters: with(listParameters, "max-keys", "key-marker", "version-id-marker")},
	{method: http.MethodGet, level: bucketLevel, marker: "versioning", mode: auth.Read, handle: (*Server).getVersioning},
	{method: http.MethodGet, level: bucketLevel, marker: "location", mode: auth.Read, handle: (*Server).getLocation},
	{method: http.MethodGet, level: bucketLevel, marker: "acl", mode: auth.Read, handle: (*Server).getACL},
	{method: http.MethodGet, level: bucketLevel, marker: "uploads", mode: auth.Read, handle: (*Server).listUploads, parameters: with(listParameters, "max-uploads", "key-marker", "upload-id-marker")},
	{method: http.MethodGet, level: bucketLevel, mode: auth.Read, handle: (*Server).listObjects, parameters: with(listParameters, "max-keys", "marker")},
	{method: http.MethodHead, level: bucketLevel, mode: auth.Read, handle: (*Server).headBucket},
	{method: http.MethodPut, level: bucketLevel, marker: "versioning", mode: auth.Write, handle: (*Server).putVersioning},
	{method: http.MethodPut, level: bucketLevel, mode: auth.Write, handle: (*Server).createBucket},
	{method: http.MethodDelete, level: bucketLevel, mode: auth.Write, handle: (*Server).deleteBucket},
	{method: http.MethodPost, level: bucketLevel, marker: "delete", mode: auth.Write, handle: (*Server).deleteObjects},

	{method: http.MethodGet, level: objectLevel, marker: "acl", mode: auth.Read, handle: (*Server).getACL, parameters: []string{"versionId"}},
	{method: http.MethodGet, level: objectLevel, marker: "tagging", mode: auth.Read, handle: (*Server).getTagging, parameters: []string{"versionId"}},
	{method: http.MethodGet, level: objectLevel, marker: "uploadId", mode: auth.Read, handle: (*Server).listParts, parameters: []string{"max-parts", "part-number-marker"}},
	{method: http.MethodGet, level: objectLevel, mode: auth.Read, handle: (*Server).getObject, parameters: readParameters, headers: readHeaders},
	{method: http.MethodHead, level: objectLevel, mode: auth.Read, handle: (*Server).headObject, parameters: readParameters, headers: readHeaders},
	{method: http.MethodPut, level: objectLevel, marker: "uploadId", mode: auth.Write, handle: (*Server).uploadPart, parameters: []string{"partNumber"}, headers: []string{copySource}},
	{method: http.MethodPut, level: objectLevel, mode: auth.Write, handle: (*Server).putObject, headers: []string{"If-None-Match", copySource}},
	{method: http.MethodPost, level: objectLevel, marker: "uploads", mode: auth.Write, handle: (*Server).createUpload},
	{method: http.MethodPost, level: objectLevel, marker: "uploadId", mode: auth.Write, handle: (*Server).completeUpload, headers: []string{"If-None-Match"}},
	{method: http.MethodDelete, level: objectLevel, marker: "uploadId", mode: auth.Write, handle: (*Server).abortUpload},
	{method: http.MethodDelete, level: objectLevel, mode: auth.Write, handle: (*Server).deleteObject, parameters: []string{"versionId"}},
}

func with(base []string, more ...string) []string {
	return append(slices.Clone(base), more...)
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	id := rand.Text()
	w.Header().Set("X-Amz-Request-Id", id)
	err := s.serve(w, r)
	if err == nil {
		return
	}

	answer := answerFor(err)
	isServerFailure := answer.status >= http.StatusInternalServerError && answer.code != errNotImplemented.code
	if isServerFailure {
		slog.Error("requisição falhou", "id", id, "método", r.Method, "caminho", r.URL.Path, "código", answer.code, "erro", err)
	}
	writeXML(w, answer.status, errorResult{Code: answer.code, Message: answer.message, Resource: r.URL.Path, RequestID: id})
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) error {
	c, err := s.authenticate(r)
	if err != nil {
		return err
	}
	c.bucket, c.key, err = s.target(r)
	if err != nil {
		return err
	}
	matched, err := match(c)
	if err != nil {
		return err
	}
	if err := s.auth.Authorize(c.accessKey, c.bucket, matched.mode); err != nil {
		return err
	}
	for name := range r.Header {
		if isUnsupportedHeader(name) && !slices.Contains(matched.headers, name) {
			return errNotImplemented.withMessage("O blobyard não oferece o que o cabeçalho " + name + " pede.")
		}
	}
	return matched.handle(s, w, c)
}

// target lê o caminho como veio: "a//b", "a/./b" e "a/../b" são chaves literais. O
// http.ServeMux redirecionaria as três.
func (s *Server) target(r *http.Request) (bucket, key string, err error) {
	path := strings.TrimPrefix(r.URL.EscapedPath(), "/")
	bucket, virtual := s.virtualBucket(r.Host)
	if !virtual {
		bucket, path, _ = strings.Cut(path, "/")
		bucket, err = url.PathUnescape(bucket)
		if err != nil {
			return "", "", errInvalidArgument
		}
	}
	key, err = url.PathUnescape(path)
	if err != nil {
		return "", "", errInvalidArgument
	}

	if bucket == "" && key == "" {
		return "", "", nil
	}
	if err := core.ValidateBucketName(bucket); err != nil {
		return "", "", err
	}
	if key == "" {
		return bucket, "", nil
	}
	return bucket, key, core.ValidateKey(key)
}

func (s *Server) virtualBucket(host string) (string, bool) {
	if s.domain == "" {
		return "", false
	}
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	return strings.CutSuffix(strings.ToLower(host), "."+s.domain)
}

// match recusa parâmetro que a rota não conhece: ignorar em silêncio faria o cliente acreditar
// que foi atendido.
func match(c *call) (route, error) {
	wanted := serviceLevel
	if c.bucket != "" {
		wanted = bucketLevel
	}
	if c.key != "" {
		wanted = objectLevel
	}

	query, err := url.ParseQuery(c.URL.RawQuery)
	if err != nil {
		return route{}, errInvalidArgument.withMessage("A query da URL não é válida.")
	}
	for _, candidate := range routes {
		isSameResource := candidate.method == c.Method && candidate.level == wanted
		if !isSameResource || candidate.marker != "" && !query.Has(candidate.marker) {
			continue
		}
		for name := range query {
			isKnown := name == candidate.marker || slices.Contains(candidate.parameters, name)
			if !isKnown && !isClientParameter(name) {
				return route{}, errNotImplemented.withMessage("O blobyard não oferece o parâmetro " + name + " nesta operação.")
			}
		}
		c.query = query
		return candidate, nil
	}

	switch c.Method {
	case http.MethodGet, http.MethodHead, http.MethodPut, http.MethodPost, http.MethodDelete:
		return route{}, errNotImplemented
	}
	return route{}, errMethodNotAllowed
}

// isClientParameter reconhece o que os SDKs põem na query sem pedir nada: x-id e os parâmetros
// x-amz-* de URL assinada, que só entram no cálculo da assinatura.
func isClientParameter(name string) bool {
	return name == "x-id" || strings.HasPrefix(strings.ToLower(name), "x-amz-")
}
