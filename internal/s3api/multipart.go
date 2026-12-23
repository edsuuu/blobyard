package s3api

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/edsuuu/blobyard/internal/core"
	"github.com/edsuuu/blobyard/internal/store"
)

const (
	maxPartNumber     = 10000
	checksumAlgorithm = checksumPrefix + "Algorithm"
	checksumTypeName  = checksumPrefix + "Type"
)

func (c *call) uploadID() string {
	return c.query.Get("uploadId")
}

// checksumAlgorithm devolve o algoritmo que o cliente pede para o servidor calcular; vazio se nenhum.
func (c *call) checksumAlgorithm() (string, error) {
	algorithm := strings.ToLower(c.Header.Get(checksumAlgorithm))
	if algorithm != "" && core.NewChecksum(algorithm) == nil {
		return "", errNotImplemented.withMessage("O blobyard não calcula o checksum " + algorithm + ".")
	}
	return algorithm, nil
}

// uploadChecksum segue os padrões da AWS: CRC64NVME só existe para o objeto inteiro, SHA só composto, e
// os outros dois CRC são compostos se o cliente não disser nada.
func (c *call) uploadChecksum() (algorithm string, isFullObject bool, err error) {
	algorithm, err = c.checksumAlgorithm()
	if err != nil {
		return "", false, err
	}
	asked := c.Header.Get(checksumTypeName)
	isUnknown := asked != "" && asked != store.ChecksumComposite && asked != store.ChecksumFullObject
	isImpossible := asked == store.ChecksumFullObject && !core.CanCombine(algorithm) ||
		asked == store.ChecksumComposite && (algorithm == "" || algorithm == "crc64nvme")
	if isUnknown || isImpossible {
		return "", false, errInvalidRequest.withMessage("O tipo de checksum " + asked + " não vale para este algoritmo.")
	}
	return algorithm, asked == store.ChecksumFullObject || algorithm == "crc64nvme", nil
}

func uploadChecksumType(upload store.Upload) string {
	if upload.Algorithm == "" {
		return ""
	}
	if upload.IsFullObject {
		return store.ChecksumFullObject
	}
	return store.ChecksumComposite
}

func (s *Server) createUpload(w http.ResponseWriter, c *call) error {
	headers, metadata, err := describedBy(c.Header)
	if err != nil {
		return err
	}
	algorithm, isFullObject, err := c.uploadChecksum()
	if err != nil {
		return err
	}
	upload, err := s.store.CreateUpload(c.bucket, store.Upload{
		Key:          c.key,
		Headers:      headers,
		Metadata:     metadata,
		Algorithm:    algorithm,
		IsFullObject: isFullObject,
	})
	if err != nil {
		return err
	}
	if algorithm != "" {
		w.Header().Set(checksumAlgorithm, strings.ToUpper(algorithm))
		w.Header().Set(checksumTypeName, uploadChecksumType(upload))
	}
	writeXML(w, http.StatusOK, createUploadResult{Namespace: xmlNamespace, Bucket: c.bucket, Key: c.key, UploadID: upload.ID})
	return nil
}

// uploadPart devolve o checksum da parte porque os SDKs só o repetem na conclusão se o receberem.
func (s *Server) uploadPart(w http.ResponseWriter, c *call) error {
	number, err := strconv.Atoi(c.query.Get("partNumber"))
	if err != nil || number < 1 || number > maxPartNumber {
		return errInvalidArgument.withMessage("partNumber tem de ser um número de 1 a 10000.")
	}
	upload, err := s.store.Upload(c.bucket, c.key, c.uploadID())
	if err != nil {
		return err
	}
	if _, isCopy := c.Header[copySource]; isCopy {
		return retryChanged(func() error { return s.copyPart(w, c, upload, number) })
	}

	body, err := c.openPayload()
	if err != nil {
		return err
	}
	if body.size > maxObjectSize {
		return errEntityTooLarge
	}
	body.compute(upload.Algorithm)
	part, err := s.store.PutPart(c.bucket, c.key, upload.ID, number, body.size, body, body.verify)
	if err != nil {
		return err
	}
	setDigest(w.Header(), part.ETag, part.Checksums)
	return nil
}

func (s *Server) completeUpload(w http.ResponseWriter, c *call) error {
	wanted, err := c.completion()
	if err != nil {
		return err
	}
	version, err := s.store.CompleteUpload(c.bucket, c.key, c.uploadID(), wanted)
	if err != nil {
		return err
	}
	setVersionID(w.Header(), version.ID, "")
	scheme := "http://"
	if c.TLS != nil {
		scheme = "https://"
	}
	writeXML(w, http.StatusOK, completeUploadResult{
		Namespace:      xmlNamespace,
		Location:       scheme + c.Host + c.URL.EscapedPath(),
		Bucket:         c.bucket,
		Key:            c.key,
		ETag:           quoteETag(version.ETag),
		checksumResult: checksumsOf(version.Checksums),
		ChecksumType:   checksumType(version.Checksums),
	})
	return nil
}

// completion lê o pedido de conclusão. Os checksums do cabeçalho são do objeto, não do XML: saem dali
// antes de o corpo ser conferido.
func (c *call) completion() (store.Completion, error) {
	isOnlyNew, err := c.isOnlyNew()
	if err != nil {
		return store.Completion{}, err
	}
	wanted := store.Completion{
		IsOnlyNew:    isOnlyNew,
		ChecksumType: c.Header.Get(checksumTypeName),
		Checksums:    map[string]string{},
	}
	if declared := c.Header.Get("X-Amz-Mp-Object-Size"); declared != "" {
		size, err := strconv.ParseInt(declared, 10, 64)
		if err != nil {
			return store.Completion{}, errInvalidArgument.withMessage("x-amz-mp-object-size não é um tamanho válido.")
		}
		wanted.Size = &size
	}
	for name := range c.Header {
		algorithm, isChecksum := strings.CutPrefix(name, checksumPrefix)
		algorithm = strings.ToLower(algorithm)
		if isChecksum && core.NewChecksum(algorithm) != nil {
			wanted.Checksums[algorithm] = c.Header.Get(name)
			c.Header.Del(name)
		}
	}

	var request completeUploadRequest
	if err := readXML(c, &request); err != nil {
		return store.Completion{}, err
	}
	if len(request.Parts) == 0 || len(request.Parts) > maxPartNumber {
		return store.Completion{}, errMalformedXML.withMessage("Informe de 1 a 10000 partes.")
	}
	for _, part := range request.Parts {
		wanted.Parts = append(wanted.Parts, store.CompletedPart{
			Number:    part.PartNumber,
			ETag:      strings.Trim(part.ETag, `"`),
			Checksums: part.declared(),
		})
	}
	return wanted, nil
}

func (s *Server) abortUpload(w http.ResponseWriter, c *call) error {
	if err := s.store.AbortUpload(c.bucket, c.key, c.uploadID()); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) listParts(w http.ResponseWriter, c *call) error {
	limit, err := c.limit("max-parts")
	if err != nil {
		return err
	}
	marker := 0
	if asked := c.query.Get("part-number-marker"); asked != "" {
		marker, err = strconv.Atoi(asked)
		if err != nil || marker < 0 {
			return errInvalidArgument.withMessage("part-number-marker tem de ser um número a partir de 0.")
		}
	}
	upload, parts, err := s.store.Parts(c.bucket, c.key, c.uploadID())
	if err != nil {
		return err
	}
	result := listPartsResult{
		Namespace:         xmlNamespace,
		Bucket:            c.bucket,
		Key:               c.key,
		UploadID:          upload.ID,
		Initiator:         owner,
		Owner:             owner,
		StorageClass:      storageClass,
		ChecksumAlgorithm: strings.ToUpper(upload.Algorithm),
		ChecksumType:      uploadChecksumType(upload),
		PartNumberMarker:  marker,
		MaxParts:          limit,
	}
	for _, part := range parts {
		if part.Number <= marker {
			continue
		}
		if len(result.Parts) == limit {
			result.IsTruncated = limit > 0
			break
		}
		result.NextPartNumberMarker = part.Number
		result.Parts = append(result.Parts, partResult{
			PartNumber:     part.Number,
			LastModified:   xmlTime(part.Modified),
			ETag:           quoteETag(part.ETag),
			Size:           part.Size,
			checksumResult: checksumsOf(part.Checksums),
		})
	}
	writeXML(w, http.StatusOK, result)
	return nil
}

func (s *Server) listUploads(w http.ResponseWriter, c *call) error {
	wanted, err := parseListing(c, "max-uploads")
	if err != nil {
		return err
	}
	keyMarker, uploadMarker := c.query.Get("key-marker"), c.query.Get("upload-id-marker")
	if err := wanted.after(keyMarker); err != nil {
		return err
	}
	found, err := s.store.ListUploads(c.bucket, wanted.query, uploadMarker)
	if err != nil {
		return err
	}
	common := wanted.finish(found.IsTruncated, found.Prefixes)
	result := listUploadsResult{
		Namespace:      xmlNamespace,
		Bucket:         c.bucket,
		Prefix:         common.Prefix,
		Delimiter:      common.Delimiter,
		EncodingType:   common.EncodingType,
		KeyMarker:      wanted.encode(keyMarker),
		UploadIDMarker: uploadMarker,
		MaxUploads:     common.MaxKeys,
		IsTruncated:    common.IsTruncated,
		CommonPrefixes: common.CommonPrefixes,
	}
	for _, entry := range found.Entries {
		upload := entry.Value
		result.Uploads = append(result.Uploads, uploadResult{
			Key:               wanted.encode(entry.Key),
			UploadID:          upload.ID,
			Initiator:         owner,
			Owner:             owner,
			StorageClass:      storageClass,
			Initiated:         xmlTime(upload.Created),
			ChecksumAlgorithm: strings.ToUpper(upload.Algorithm),
			ChecksumType:      uploadChecksumType(upload),
		})
	}
	if found.IsTruncated {
		result.NextKeyMarker = wanted.encode(found.Last)
		// A página pode ter acabado em um prefixo comum, que não tem envio.
		last := len(found.Entries) - 1
		if last >= 0 && found.Entries[last].Key == found.Last {
			result.NextUploadIDMarker = found.Entries[last].Value.ID
		}
	}
	writeXML(w, http.StatusOK, result)
	return nil
}
