package s3api

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/edsuuu/blobyard/internal/core"
	"github.com/edsuuu/blobyard/internal/store"
)

const (
	maxObjectSize      = 5 << 30
	readAttempts       = 8
	defaultContentType = "binary/octet-stream"
	metadataPrefix     = "X-Amz-Meta-"
)

var storedHeaders = []string{"Content-Type", "Cache-Control", "Content-Disposition", "Content-Encoding", "Content-Language", "Expires"}

// responseOverrides são os parâmetros que trocam um cabeçalho na resposta de GET e HEAD.
var responseOverrides = map[string]string{
	"response-cache-control":       "Cache-Control",
	"response-content-disposition": "Content-Disposition",
	"response-content-encoding":    "Content-Encoding",
	"response-content-language":    "Content-Language",
	"response-content-type":        "Content-Type",
	"response-expires":             "Expires",
}

// unsupportedHeaders mudam o resultado da operação. Ignorar If-None-Match em um PUT, por
// exemplo, sobrescreveria o objeto que o cliente pediu para preservar.
var unsupportedHeaders = []string{
	"If-Match",
	"If-Modified-Since",
	"If-None-Match",
	"If-Unmodified-Since",
	"X-Amz-Bucket-Object-Lock-Enabled",
	copySource,
	"X-Amz-If-Match-Last-Modified-Time",
	"X-Amz-If-Match-Size",
	"X-Amz-Tagging",
	"X-Amz-Website-Redirect-Location",
	"X-Amz-Write-Offset-Bytes",
}

func isUnsupportedHeader(name string) bool {
	return slices.Contains(unsupportedHeaders, name) ||
		strings.HasPrefix(name, "X-Amz-Object-Lock-") ||
		strings.HasPrefix(name, copySource+"-Server-Side-Encryption") ||
		strings.HasPrefix(name, "X-Amz-Server-Side-Encryption")
}

func quoteETag(etag string) string {
	return `"` + etag + `"`
}

func (s *Server) putObject(w http.ResponseWriter, c *call) error {
	if _, isCopy := c.Header[copySource]; isCopy {
		return retryChanged(func() error { return s.copyObject(w, c) })
	}
	headers, metadata, err := describedBy(c.Header)
	if err != nil {
		return err
	}
	body, err := c.openPayload()
	if err != nil {
		return err
	}
	if body.size > maxObjectSize {
		return errEntityTooLarge
	}

	isOnlyNew, err := c.isOnlyNew()
	if err != nil {
		return err
	}
	put := s.store.Put
	if isOnlyNew {
		put = s.store.PutIfAbsent
	}
	version, err := put(c.bucket, c.key, store.Version{Headers: headers, Metadata: metadata, Size: body.size}, body, body.verify)
	if err != nil {
		return err
	}
	setVersionID(w.Header(), version.ID, "")
	setDigest(w.Header(), version.ETag, version.Checksums)
	return nil
}

func setDigest(answer http.Header, etag string, checksums map[string]string) {
	answer.Set("ETag", quoteETag(etag))
	for algorithm, value := range checksums {
		answer.Set(checksumPrefix+algorithm, value)
	}
}

// isOnlyNew diz se a escrita só vale para uma chave que ainda não existe.
func (c *call) isOnlyNew() (bool, error) {
	switch c.Header.Get("If-None-Match") {
	case "":
		return false, nil
	case "*":
		return true, nil
	}
	return false, errNotImplemented.withMessage("Em escrita, If-None-Match só aceita *.")
}

// describedBy recusa valor fora do UTF-8 porque o índice é JSON e trocaria os bytes em silêncio.
func describedBy(received http.Header) (headers, metadata map[string]string, err error) {
	headers = map[string]string{"Content-Type": defaultContentType}
	metadata = map[string]string{}
	for name, values := range received {
		value := strings.Join(values, ",")
		suffix, isMetadata := strings.CutPrefix(name, metadataPrefix)
		isStored := slices.Contains(storedHeaders, name)
		if !isMetadata && !isStored || value == "" && isStored {
			continue
		}
		if !utf8.ValidString(value) {
			return nil, nil, errInvalidArgument.withMessage("O cabeçalho " + name + " não está em UTF-8.")
		}
		if isMetadata {
			metadata[strings.ToLower(suffix)] = value
			continue
		}
		headers[name] = value
	}
	return headers, metadata, nil
}

func (s *Server) getObject(w http.ResponseWriter, c *call) error {
	return retryChanged(func() error { return s.sendObject(w, c) })
}

// retryChanged recomeça a leitura que perdeu a corrida para uma sobrescrita ou um DELETE. Cada volta
// exige outra troca confirmada entre consultar o índice e abrir o segmento; o limite só existe para
// a requisição não ficar presa.
func retryChanged(read func() error) error {
	for range readAttempts {
		err := read()
		if !errors.Is(err, store.ErrChanged) {
			return err
		}
	}
	return errSlowDown
}

// sendObject só devolve erro antes de escrever a resposta. Depois disso corta a conexão, e o
// cliente vê um corpo mais curto que o Content-Length.
func (s *Server) sendObject(w http.ResponseWriter, c *call) error {
	versionID, err := c.versionID()
	if err != nil {
		return err
	}
	version, reader, err := s.store.Get(c.bucket, c.key, versionID)
	if err != nil {
		return err
	}
	defer reader.Close()
	span, isPartial, err := selectSpan(w.Header(), c, version, versionID)
	if errors.Is(err, core.ErrNotModified) {
		writeNotModified(w, version, versionID)
		return nil
	}
	if err != nil {
		return err
	}
	reader.Limit(span.Start, span.Length)

	block, err := reader.Next()
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	writeHead(w, c, version, versionID, span, isPartial)
	for err == nil {
		if _, writeErr := w.Write(block); writeErr != nil {
			return nil
		}
		block, err = reader.Next()
	}
	if !errors.Is(err, io.EOF) {
		slog.Error("leitura cortada no meio", "bucket", c.bucket, "chave", c.key, "erro", err)
		panic(http.ErrAbortHandler)
	}
	return nil
}

// selectSpan diz o que da versão vai na resposta: recusa marcador de exclusão, confere as condições
// e só então olha o Range. core.ErrNotModified pede a resposta 304.
func selectSpan(answer http.Header, c *call, version store.Version, versionID string) (span core.Span, isPartial bool, err error) {
	if version.Marker {
		return core.Span{}, false, refuseMarker(answer, version, versionID)
	}

	if err := conditionsIn(c.Header, "").Check(version.ETag, version.Modified); err != nil {
		return core.Span{}, false, err
	}

	wanted := c.Header.Get("Range")
	if !core.IsRangeStillValid(c.Header.Get("If-Range"), version.ETag, version.Modified) {
		wanted = ""
	}
	span, isPartial, err = core.ParseRange(wanted, version.Size)
	if err != nil {
		answer.Set("Content-Range", fmt.Sprintf("bytes */%d", version.Size))
		return core.Span{}, false, errInvalidRange
	}
	return span, isPartial, nil
}

// conditionsIn lê os cabeçalhos condicionais; os da origem de uma cópia são os mesmos com um prefixo.
// Data que não se entende é ignorada, como manda a RFC 9110.
func conditionsIn(headers http.Header, prefix string) core.Conditions {
	modifiedSince, _ := http.ParseTime(headers.Get(prefix + "If-Modified-Since"))
	unmodifiedSince, _ := http.ParseTime(headers.Get(prefix + "If-Unmodified-Since"))
	return core.Conditions{
		IfMatch:           headers.Get(prefix + "If-Match"),
		IfNoneMatch:       headers.Get(prefix + "If-None-Match"),
		IfModifiedSince:   modifiedSince,
		IfUnmodifiedSince: unmodifiedSince,
	}
}

// refuseMarker responde como a AWS: sem versão pedida a chave não existe; pedindo o próprio
// marcador, o método é que não vale.
func refuseMarker(answer http.Header, marker store.Version, versionID string) error {
	answer.Set("X-Amz-Delete-Marker", "true")
	setVersionID(answer, marker.ID, versionID)
	if versionID == "" {
		return errNoSuchKey
	}
	answer.Set("Last-Modified", marker.Modified.UTC().Format(http.TimeFormat))
	answer.Set("Allow", http.MethodDelete)
	return errMethodNotAllowed
}

// setVersionID omite a versão "null" que ninguém pediu pelo nome.
func setVersionID(answer http.Header, id, asked string) {
	if id != "null" || asked != "" {
		answer.Set("X-Amz-Version-Id", id)
	}
}

func writeNotModified(w http.ResponseWriter, version store.Version, versionID string) {
	for _, name := range []string{"Cache-Control", "Expires"} {
		if value := version.Headers[name]; value != "" {
			w.Header().Set(name, value)
		}
	}
	setVersionID(w.Header(), version.ID, versionID)
	w.Header().Set("ETag", quoteETag(version.ETag))
	w.Header().Set("Last-Modified", version.Modified.UTC().Format(http.TimeFormat))
	w.WriteHeader(http.StatusNotModified)
}

func writeHead(w http.ResponseWriter, c *call, version store.Version, versionID string, span core.Span, isPartial bool) {
	describe(w.Header(), version)
	setVersionID(w.Header(), version.ID, versionID)
	// O checksum guardado é o do objeto inteiro: em um pedaço, o SDK o conferiria e recusaria.
	if !isPartial && strings.EqualFold(c.Header.Get("X-Amz-Checksum-Mode"), "ENABLED") {
		for algorithm, value := range version.Checksums {
			w.Header().Set(checksumPrefix+algorithm, value)
			w.Header().Set("X-Amz-Checksum-Type", store.ChecksumTypeOf(value))
		}
	}
	for parameter, name := range responseOverrides {
		if c.query.Has(parameter) {
			w.Header().Set(name, c.query.Get(parameter))
		}
	}
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Length", strconv.FormatInt(span.Length, 10))
	if !isPartial {
		return
	}
	w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", span.Start, span.Start+span.Length-1, version.Size))
	w.WriteHeader(http.StatusPartialContent)
}

func (s *Server) headObject(w http.ResponseWriter, c *call) error {
	versionID, err := c.versionID()
	if err != nil {
		return err
	}
	version, err := s.store.Head(c.bucket, c.key, versionID)
	if err != nil {
		return err
	}
	span, isPartial, err := selectSpan(w.Header(), c, version, versionID)
	if errors.Is(err, core.ErrNotModified) {
		writeNotModified(w, version, versionID)
		return nil
	}
	if err != nil {
		return err
	}
	writeHead(w, c, version, versionID, span, isPartial)
	return nil
}

// describe grava os metadados sem headers.Set, que trocaria "dono" por "Dono": o botocore entrega o
// nome à aplicação com a grafia recebida.
func describe(headers http.Header, version store.Version) {
	for name, value := range version.Headers {
		headers.Set(name, value)
	}
	for name, value := range version.Metadata {
		headers[strings.ToLower(metadataPrefix)+name] = []string{value}
	}
	headers.Set("ETag", quoteETag(version.ETag))
	headers.Set("Last-Modified", version.Modified.UTC().Format(http.TimeFormat))
}

// versionID recusa o parâmetro vazio: tratado como ausente, um DELETE atingiria outra coisa.
func (c *call) versionID() (string, error) {
	id := c.query.Get("versionId")
	if id == "" && c.query.Has("versionId") {
		return "", errInvalidArgument.withMessage("versionId veio vazio.")
	}
	return id, nil
}

func (s *Server) deleteObject(w http.ResponseWriter, c *call) error {
	versionID, err := c.versionID()
	if err != nil {
		return err
	}
	affected, err := s.store.Delete(c.bucket, c.key, versionID)
	if err != nil {
		return err
	}
	if affected.Marker {
		w.Header().Set("X-Amz-Delete-Marker", "true")
		w.Header().Set("X-Amz-Version-Id", affected.ID)
	}
	if versionID != "" {
		w.Header().Set("X-Amz-Version-Id", versionID)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// deleteObjects apaga o lote em uma transação e responde alvo por alvo.
func (s *Server) deleteObjects(w http.ResponseWriter, c *call) error {
	var request deleteRequest
	if err := readXML(c, &request); err != nil {
		return err
	}
	if len(request.Objects) == 0 || len(request.Objects) > maxListKeys {
		return errMalformedXML.withMessage("Envie de 1 a 1000 chaves.")
	}

	result := deleteResult{Namespace: xmlNamespace}
	refuse := func(target store.Target, failure *apiError) {
		result.Errors = append(result.Errors, deleteErrorResult{Key: target.Key, VersionID: target.VersionID, Code: failure.code, Message: failure.message})
	}
	targets := []store.Target{}
	for _, object := range request.Objects {
		target := store.Target{Key: object.Key, VersionID: object.VersionID}
		if object.ETag != "" || object.LastModifiedTime != "" || object.Size != "" {
			refuse(target, errNotImplemented.withMessage("O blobyard não oferece exclusão condicional."))
			continue
		}
		if err := core.ValidateKey(object.Key); err != nil {
			refuse(target, answerFor(err))
			continue
		}
		targets = append(targets, target)
	}

	deletions, err := s.store.DeleteMany(c.bucket, targets)
	if err != nil {
		return err
	}
	for position, deletion := range deletions {
		target := targets[position]
		if deletion.Err != nil {
			slog.Error("chave não apagada", "bucket", c.bucket, "chave", target.Key, "erro", deletion.Err)
			refuse(target, answerFor(deletion.Err))
			continue
		}
		if request.Quiet {
			continue
		}
		deleted := deletedResult{Key: target.Key, VersionID: target.VersionID}
		if deletion.Version.Marker {
			deleted.DeleteMarker, deleted.DeleteMarkerVersionID = true, deletion.Version.ID
		}
		result.Deleted = append(result.Deleted, deleted)
	}
	writeXML(w, http.StatusOK, result)
	return nil
}
