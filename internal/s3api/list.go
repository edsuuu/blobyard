package s3api

import (
	"encoding/base64"
	"encoding/xml"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/edsuuu/blobyard/internal/core"
	"github.com/edsuuu/blobyard/internal/sigv4"
	"github.com/edsuuu/blobyard/internal/store"
)

const (
	storageClass = "STANDARD"
	// maxListKeys vale para a página de uma listagem e para o lote de DeleteObjects.
	maxListKeys = 1000
)

var owner = ownerResult{ID: ownerName, DisplayName: ownerName}

// listing é o pedido comum às três listagens.
type listing struct {
	query core.Query
	// encode aplica o encoding-type pedido ao que sai na resposta.
	encode func(string) string
	result listResult
}

// parseListing recebe em limitParameter o nome do limite, que muda com a listagem.
func parseListing(c *call, limitParameter string) (listing, error) {
	wanted := listing{encode: func(text string) string { return text }}
	encoding := c.query.Get("encoding-type")
	switch encoding {
	case "":
	case "url":
		wanted.encode = func(text string) string { return sigv4.Encode(text, true) }
	default:
		return listing{}, errInvalidArgument.withMessage("encoding-type tem de ser url.")
	}

	limit, err := c.limit(limitParameter)
	if err != nil {
		return listing{}, err
	}

	prefix, delimiter := c.query.Get("prefix"), c.query.Get("delimiter")
	wanted.query = core.Query{Prefix: prefix, Delimiter: delimiter, Limit: limit}
	wanted.result = listResult{
		Namespace:    xmlNamespace,
		Name:         c.bucket,
		Prefix:       wanted.encode(prefix),
		Delimiter:    wanted.encode(delimiter),
		EncodingType: encoding,
		MaxKeys:      limit,
	}
	return wanted, nil
}

// limit lê o tamanho de página pedido, que nunca passa de maxListKeys.
func (c *call) limit(parameter string) (int, error) {
	if !c.query.Has(parameter) {
		return maxListKeys, nil
	}
	asked, err := strconv.Atoi(c.query.Get(parameter))
	if err != nil || asked < 0 {
		return 0, errInvalidArgument.withMessage(parameter + " tem de ser um número a partir de 0.")
	}
	return min(asked, maxListKeys), nil
}

// after recusa o byte zero, que no índice separa a chave da versão.
func (l *listing) after(marker string) error {
	if strings.Contains(marker, "\x00") {
		return errInvalidArgument.withMessage("O marcador da listagem não é válido.")
	}
	l.query.After = marker
	return nil
}

// finish preenche o que só se sabe depois de listar.
func (l *listing) finish(isTruncated bool, prefixes []string) listResult {
	l.result.IsTruncated = isTruncated
	for _, common := range prefixes {
		l.result.CommonPrefixes = append(l.result.CommonPrefixes, prefixResult{Prefix: l.encode(common)})
	}
	return l.result
}

func (l *listing) object(entry core.Entry[store.Version]) objectResult {
	return objectResult{
		Key:          l.encode(entry.Key),
		LastModified: xmlTime(entry.Value.Modified),
		ETag:         quoteETag(entry.Value.ETag),
		Size:         entry.Value.Size,
		StorageClass: storageClass,
	}
}

func (s *Server) listObjects(w http.ResponseWriter, c *call) error {
	wanted, err := parseListing(c, "max-keys")
	if err != nil {
		return err
	}
	marker := c.query.Get("marker")
	if err := wanted.after(marker); err != nil {
		return err
	}
	found, err := s.store.List(c.bucket, wanted.query)
	if err != nil {
		return err
	}
	result := listObjectsResult{listResult: wanted.finish(found.IsTruncated, found.Prefixes), Marker: wanted.encode(marker)}
	// Como na AWS, NextMarker só vem com delimitador; sem ele o cliente usa a última chave.
	if found.IsTruncated && wanted.query.Delimiter != "" {
		result.NextMarker = wanted.encode(found.Last)
	}
	for _, entry := range found.Entries {
		object := wanted.object(entry)
		object.Owner = &owner
		result.Contents = append(result.Contents, object)
	}
	writeXML(w, http.StatusOK, result)
	return nil
}

func (s *Server) listObjectsV2(w http.ResponseWriter, c *call) error {
	if c.query.Get("list-type") != "2" {
		return errInvalidArgument.withMessage("list-type tem de ser 2.")
	}
	wanted, err := parseListing(c, "max-keys")
	if err != nil {
		return err
	}
	token, startAfter := c.query.Get("continuation-token"), c.query.Get("start-after")
	marker := startAfter
	if token != "" {
		last, err := base64.RawURLEncoding.DecodeString(token)
		if err != nil {
			return errInvalidArgument.withMessage("O continuation-token não é válido.")
		}
		marker = string(last)
	}
	if err := wanted.after(marker); err != nil {
		return err
	}
	found, err := s.store.List(c.bucket, wanted.query)
	if err != nil {
		return err
	}
	result := listObjectsV2Result{
		listResult:        wanted.finish(found.IsTruncated, found.Prefixes),
		KeyCount:          len(found.Entries) + len(found.Prefixes),
		StartAfter:        wanted.encode(startAfter),
		ContinuationToken: token,
	}
	if found.IsTruncated {
		result.NextContinuationToken = base64.RawURLEncoding.EncodeToString([]byte(found.Last))
	}
	for _, entry := range found.Entries {
		object := wanted.object(entry)
		if c.query.Get("fetch-owner") == "true" {
			object.Owner = &owner
		}
		result.Contents = append(result.Contents, object)
	}
	writeXML(w, http.StatusOK, result)
	return nil
}

func (s *Server) listObjectVersions(w http.ResponseWriter, c *call) error {
	wanted, err := parseListing(c, "max-keys")
	if err != nil {
		return err
	}
	keyMarker, versionMarker := c.query.Get("key-marker"), c.query.Get("version-id-marker")
	if versionMarker != "" && keyMarker == "" {
		return errInvalidArgument.withMessage("version-id-marker só vale junto de key-marker.")
	}
	if err := wanted.after(keyMarker); err != nil {
		return err
	}
	found, err := s.store.ListVersions(c.bucket, wanted.query, versionMarker)
	if errors.Is(err, store.ErrNoSuchVersion) {
		return errInvalidArgument.withMessage("version-id-marker não é uma versão desta chave.")
	}
	if err != nil {
		return err
	}
	result := listVersionsResult{
		listResult:      wanted.finish(found.IsTruncated, found.Prefixes),
		KeyMarker:       wanted.encode(keyMarker),
		VersionIDMarker: versionMarker,
	}
	if found.IsTruncated {
		result.NextKeyMarker = wanted.encode(found.Last)
		// A página pode ter acabado em um prefixo comum, que não tem versão.
		last := len(found.Entries) - 1
		if last >= 0 && found.Entries[last].Key == found.Last {
			result.NextVersionIDMarker = found.Entries[last].Value.Position()
		}
	}
	for _, entry := range found.Entries {
		result.Entries = append(result.Entries, wanted.version(entry))
	}
	writeXML(w, http.StatusOK, result)
	return nil
}

func (l *listing) version(entry core.Entry[store.ListedVersion]) versionResult {
	version := entry.Value
	result := versionResult{
		XMLName:      xml.Name{Local: "DeleteMarker"},
		Key:          l.encode(entry.Key),
		VersionID:    version.ID,
		IsLatest:     version.IsLatest,
		LastModified: xmlTime(version.Modified),
		Owner:        owner,
	}
	if version.Marker {
		return result
	}
	result.XMLName.Local = "Version"
	result.ETag, result.Size, result.StorageClass = quoteETag(version.ETag), &version.Size, storageClass
	return result
}
