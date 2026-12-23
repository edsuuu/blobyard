package s3api

import (
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"hash"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/edsuuu/blobyard/internal/auth"
	"github.com/edsuuu/blobyard/internal/core"
	"github.com/edsuuu/blobyard/internal/store"
)

const copySource = "X-Amz-Copy-Source"

// openSource exige leitura no bucket de origem antes de tocar no motor: a rota só conferiu a escrita no
// destino, e sem isto uma chave restrita copiaria para si o que não pode ler. Quem chama fecha reader.
func (s *Server) openSource(w http.ResponseWriter, c *call) (version store.Version, reader *store.Reader, err error) {
	bucket, key, versionID, err := parseCopySource(c.Header.Get(copySource))
	if err != nil {
		return store.Version{}, nil, err
	}
	if err := s.auth.Authorize(c.accessKey, bucket, auth.Read); err != nil {
		return store.Version{}, nil, err
	}
	version, reader, err = s.store.Get(bucket, key, versionID)
	if err != nil {
		return store.Version{}, nil, err
	}
	if version.Marker && versionID != "" {
		return store.Version{}, nil, errInvalidRequest.withMessage("A origem da cópia não pode ser um marcador de exclusão.")
	}
	if version.Marker {
		return store.Version{}, nil, errNoSuchKey
	}
	// Em cópia não existe 304: toda condição que falha é 412.
	if conditionsIn(c.Header, copySource+"-").Check(version.ETag, version.Modified) != nil {
		return store.Version{}, nil, errPreconditionFailed
	}
	if version.ID != "null" || versionID != "" {
		w.Header().Set(copySource+"-Version-Id", version.ID)
	}
	return version, reader, nil
}

// parseCopySource lê [/]bucket/chave[?versionId=id] com a chave codificada como em uma URL. O bucket
// passa pela validação porque nome vazio, para auth, é o serviço inteiro.
func parseCopySource(header string) (bucket, key, versionID string, err error) {
	path, versionID, hasVersion := strings.Cut(header, "?versionId=")
	if hasVersion && versionID == "" {
		return "", "", "", errInvalidArgument.withMessage("versionId veio vazio em x-amz-copy-source.")
	}
	path, err = url.PathUnescape(path)
	if err != nil {
		return "", "", "", errInvalidArgument.withMessage("x-amz-copy-source não está codificado como URL.")
	}
	bucket, key, _ = strings.Cut(strings.TrimPrefix(path, "/"), "/")
	if err := core.ValidateBucketName(bucket); err != nil {
		return "", "", "", err
	}
	return bucket, key, versionID, core.ValidateKey(key)
}

// digesting calcula o ETag e o checksum do que passa por body. A leitura da origem já é conferida bloco
// a bloco, então não há nada a comparar no fim.
func digesting(body io.Reader, algorithm string) (io.Reader, func() (store.Digest, error)) {
	etag := md5.New()
	hashes := map[string]hash.Hash{}
	body = io.TeeReader(body, etag)
	if checksum := core.NewChecksum(algorithm); checksum != nil {
		hashes[algorithm] = checksum
		body = io.TeeReader(body, checksum)
	}
	return body, func() (store.Digest, error) {
		digest := store.Digest{ETag: hex.EncodeToString(etag.Sum(nil)), Checksums: map[string]string{}}
		for name, checksum := range hashes {
			digest.Checksums[name] = base64.StdEncoding.EncodeToString(checksum.Sum(nil))
		}
		return digest, nil
	}
}

// changesNothing diz se a cópia regravaria o objeto igual por cima dele mesmo, o que o S3 recusa. Com
// versionId a cópia restaura uma versão, e a classe de armazenamento vale como mudança só por vir no pedido.
func (c *call) changesNothing(origin store.Version, algorithm string) bool {
	bucket, key, versionID, err := parseCopySource(c.Header.Get(copySource))
	if err != nil || bucket != c.bucket || key != c.key || versionID != "" {
		return false
	}
	_, hasChecksum := origin.Checksums[algorithm]
	return c.Header.Get("X-Amz-Metadata-Directive") != "REPLACE" &&
		c.Header.Get("X-Amz-Storage-Class") == "" &&
		(algorithm == "" || hasChecksum)
}

// copyObject regrava o conteúdo pelo caminho normal de escrita. Sem algoritmo pedido, a cópia leva um
// checksum do mesmo tipo do da origem.
func (s *Server) copyObject(w http.ResponseWriter, c *call) error {
	isOnlyNew, err := c.isOnlyNew()
	if err != nil {
		return err
	}
	algorithm, err := c.checksumAlgorithm()
	if err != nil {
		return err
	}
	origin, reader, err := s.openSource(w, c)
	if err != nil {
		return err
	}
	defer reader.Close()
	if origin.Size > maxObjectSize {
		return errInvalidRequest.withMessage("CopyObject vai até 5 GiB. Para origem maior, use UploadPartCopy.")
	}

	headers, metadata := origin.Headers, origin.Metadata
	switch c.Header.Get("X-Amz-Metadata-Directive") {
	case "", "COPY":
	case "REPLACE":
		headers, metadata, err = describedBy(c.Header)
		if err != nil {
			return err
		}
	default:
		return errInvalidArgument.withMessage("x-amz-metadata-directive tem de ser COPY ou REPLACE.")
	}
	if c.changesNothing(origin, algorithm) {
		return errInvalidRequest.withMessage("A cópia de um objeto sobre ele mesmo tem de mudar algo. Use x-amz-metadata-directive: REPLACE.")
	}
	if algorithm == "" {
		for name := range origin.Checksums {
			algorithm = name
		}
	}

	put := s.store.Put
	if isOnlyNew {
		put = s.store.PutIfAbsent
	}
	body, verify := digesting(reader, algorithm)
	version, err := put(c.bucket, c.key, store.Version{Headers: headers, Metadata: metadata, Size: origin.Size}, body, verify)
	if err != nil {
		return err
	}
	setVersionID(w.Header(), version.ID, "")
	writeXML(w, http.StatusOK, copyResult{
		XMLName:        xml.Name{Local: "CopyObjectResult"},
		Namespace:      xmlNamespace,
		LastModified:   xmlTime(version.Modified),
		ETag:           quoteETag(version.ETag),
		checksumResult: checksumsOf(version.Checksums),
		ChecksumType:   checksumType(version.Checksums),
	})
	return nil
}

// checksumType devolve vazio se não há checksum.
func checksumType(checksums map[string]string) string {
	for _, value := range checksums {
		return store.ChecksumTypeOf(value)
	}
	return ""
}

func (s *Server) copyPart(w http.ResponseWriter, c *call, upload store.Upload, number int) error {
	origin, reader, err := s.openSource(w, c)
	if err != nil {
		return err
	}
	defer reader.Close()

	length := origin.Size
	if wanted := c.Header.Get(copySource + "-Range"); wanted != "" {
		span, _, err := core.ParseRange(wanted, origin.Size)
		// Ao contrário do Range de um GET, a faixa tem de caber inteira: cortada, a parte sairia menor sem
		// o cliente saber.
		if err != nil || wanted != fmt.Sprintf("bytes=%d-%d", span.Start, span.Start+span.Length-1) {
			return errInvalidArgument.withMessage("x-amz-copy-source-range tem de ser bytes=início-fim, dentro da origem.")
		}
		reader.Limit(span.Start, span.Length)
		length = span.Length
	}
	if length > maxObjectSize {
		return errInvalidRequest.withMessage("Uma parte vai até 5 GiB. Use x-amz-copy-source-range.")
	}

	body, verify := digesting(reader, upload.Algorithm)
	part, err := s.store.PutPart(c.bucket, c.key, upload.ID, number, length, body, verify)
	if err != nil {
		return err
	}
	writeXML(w, http.StatusOK, copyResult{
		XMLName:        xml.Name{Local: "CopyPartResult"},
		Namespace:      xmlNamespace,
		LastModified:   xmlTime(part.Modified),
		ETag:           quoteETag(part.ETag),
		checksumResult: checksumsOf(part.Checksums),
	})
	return nil
}
