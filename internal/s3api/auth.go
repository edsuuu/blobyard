package s3api

import (
	"bytes"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/edsuuu/blobyard/internal/auth"
	"github.com/edsuuu/blobyard/internal/core"
	"github.com/edsuuu/blobyard/internal/sigv4"
	"github.com/edsuuu/blobyard/internal/store"
)

// call é uma requisição com a assinatura já conferida.
type call struct {
	*http.Request
	accessKey string
	signature sigv4.Signature
	// chunks é nil quando o corpo não vem em aws-chunked.
	chunks *sigv4.ChunkedBody
	bucket string
	key    string
	query  url.Values
}

// authenticate entrega a requisição como os handlers a esperam: assinatura conferida, corpo pronto
// para sair do aws-chunked e Content-Encoding sem ele.
func (s *Server) authenticate(r *http.Request) (*call, error) {
	signature, err := sigv4.Parse(r)
	if err != nil {
		return nil, signatureAnswer(r, err)
	}
	secret, err := s.auth.Secret(signature.AccessKey)
	if errors.Is(err, auth.ErrUnknownKey) {
		return nil, errInvalidAccessKeyID
	}
	if err != nil {
		return nil, err
	}
	if err := signature.Check(r, secret, s.region, time.Now()); err != nil {
		return nil, signatureAnswer(r, err)
	}
	if err := refuseQueryHeaders(r); err != nil {
		return nil, err
	}

	c := &call{Request: r, accessKey: signature.AccessKey, signature: signature}
	if signature.IsChunked() {
		c.chunks = signature.DecodeBody(r.Body, secret)
	}
	removeChunkedEncoding(r.Header)
	return c, nil
}

func signatureAnswer(r *http.Request, err error) error {
	switch {
	case errors.Is(err, sigv4.ErrAnonymous), errors.Is(err, sigv4.ErrUnsignedHeader), errors.Is(err, sigv4.ErrExpired):
		return errAccessDenied.withMessage("Acesso negado: " + err.Error() + ".")
	case errors.Is(err, sigv4.ErrMalformed) && sigv4.IsPresigned(r):
		return errAuthorizationQueryParametersError.withMessage(err.Error() + ".")
	case errors.Is(err, sigv4.ErrMalformed):
		return errAuthorizationHeaderMalformed.withMessage(err.Error() + ".")
	case errors.Is(err, sigv4.ErrSkewed):
		return errRequestTimeTooSkewed
	case errors.Is(err, sigv4.ErrMismatch):
		return errSignatureDoesNotMatch
	}
	return err
}

// refuseQueryHeaders existe porque o SDK JS move cabeçalhos x-amz-* para a query da URL assinada.
// A query nunca vale como cabeçalho, e ignorar calado perderia o metadado ou, em x-amz-copy-source,
// gravaria um objeto vazio no lugar da cópia.
func refuseQueryHeaders(r *http.Request) error {
	for name := range r.URL.Query() {
		header := http.CanonicalHeaderKey(name)
		if isUnsupportedHeader(header) || strings.HasPrefix(header, metadataPrefix) {
			return errNotImplemented.withMessage("O blobyard não aceita " + name + " na query da URL. Envie como cabeçalho assinado.")
		}
	}
	return nil
}

// removeChunkedEncoding tira aws-chunked de Content-Encoding: é como o SDK transporta o corpo, não
// como o objeto está codificado.
func removeChunkedEncoding(headers http.Header) {
	kept := []string{}
	isChunked := false
	for coding := range strings.SplitSeq(strings.Join(headers.Values("Content-Encoding"), ","), ",") {
		coding = strings.TrimSpace(coding)
		if strings.EqualFold(coding, "aws-chunked") {
			isChunked = true
			continue
		}
		if coding != "" {
			kept = append(kept, coding)
		}
	}
	if !isChunked {
		return
	}
	headers.Del("Content-Encoding")
	if len(kept) > 0 {
		headers.Set("Content-Encoding", strings.Join(kept, ","))
	}
}

const (
	checksumPrefix  = "X-Amz-Checksum-"
	decodedLength   = "X-Amz-Decoded-Content-Length"
	declaredTrailer = "X-Amz-Trailer"
)

// checksumOptions têm o prefixo dos checksums e não são checksum.
var checksumOptions = []string{"algorithm", "mode", "type"}

type contentCheck struct {
	hash     hash.Hash
	declared []byte
	mismatch *apiError
}

// payload é o corpo com tudo o que o cliente declarou sobre ele. size é o tamanho do conteúdo.
type payload struct {
	size      int64
	body      io.Reader
	received  int64
	etag      hash.Hash
	checks    []contentCheck
	checksums map[string]string

	chunks *sigv4.ChunkedBody
	// trailer é o algoritmo do checksum que chega depois do corpo; vazio quando não há.
	trailer     string
	trailerHash hash.Hash
	// computed é o algoritmo que o servidor calcula sem o cliente ter declarado; vazio quando não há.
	computed     string
	computedHash hash.Hash
}

// openPayload recusa declaração inválida antes de ler o corpo.
func (c *call) openPayload() (*payload, error) {
	size, err := c.contentSize()
	if err != nil {
		return nil, err
	}
	p := &payload{size: size, etag: md5.New(), checksums: map[string]string{}, chunks: c.chunks}

	if c.chunks == nil {
		if err := p.declareSHA256(c.signature.PayloadHash); err != nil {
			return nil, err
		}
	}
	if encoded := c.Header.Get("Content-Md5"); encoded != "" {
		if err := p.declare(p.etag, encoded); err != nil {
			return nil, err
		}
	}
	if err := p.declareChecksums(c.Header); err != nil {
		return nil, err
	}

	hashes := []io.Writer{p.etag}
	for _, check := range p.checks {
		if check.hash != p.etag {
			hashes = append(hashes, check.hash)
		}
	}
	if p.trailerHash != nil {
		hashes = append(hashes, p.trailerHash)
	}
	var source io.Reader = c.Body
	if c.chunks != nil {
		source = c.chunks
	}
	p.body = io.TeeReader(source, io.MultiWriter(hashes...))
	return p, nil
}

// compute garante o checksum de algorithm no resultado, mesmo que o cliente não o tenha declarado: o
// checksum do objeto em partes sai do de cada parte. Vale antes de ler o corpo.
func (p *payload) compute(algorithm string) {
	_, isDeclared := p.checksums[algorithm]
	if algorithm == "" || isDeclared || p.trailer == algorithm {
		return
	}
	p.computed, p.computedHash = algorithm, core.NewChecksum(algorithm)
	p.body = io.TeeReader(p.body, p.computedHash)
}

// contentSize é o tamanho do objeto. Em aws-chunked, Content-Length conta também a moldura.
func (c *call) contentSize() (int64, error) {
	if c.chunks == nil {
		isUndeclared := c.ContentLength < 0 || c.ContentLength == 0 && c.Header.Get("Content-Length") == ""
		if isUndeclared {
			return 0, errMissingContentLength
		}
		return c.ContentLength, nil
	}

	declared := c.Header.Get(decodedLength)
	if declared == "" {
		return 0, errMissingContentLength.withMessage("Informe o tamanho do conteúdo em x-amz-decoded-content-length.")
	}
	size, err := strconv.ParseUint(declared, 10, 63)
	if err != nil {
		return 0, errInvalidArgument.withMessage("x-amz-decoded-content-length não é um tamanho válido.")
	}
	return int64(size), nil
}

// declareChecksums aceita um checksum só, em cabeçalho ou em trailer. Algoritmo desconhecido é
// recusado: ignorado, o cliente acreditaria que o blobyard conferiu.
func (p *payload) declareChecksums(headers http.Header) error {
	for name := range headers {
		algorithm, isChecksum := strings.CutPrefix(name, checksumPrefix)
		algorithm = strings.ToLower(algorithm)
		if !isChecksum || slices.Contains(checksumOptions, algorithm) {
			continue
		}
		checksum := core.NewChecksum(algorithm)
		if checksum == nil {
			return errNotImplemented.withMessage("O blobyard não confere " + name + ".")
		}
		if err := p.declare(checksum, headers.Get(name)); err != nil {
			return err
		}
		p.checksums[algorithm] = headers.Get(name)
	}

	declared := headers.Get(declaredTrailer)
	if declared != "" {
		algorithm, _ := strings.CutPrefix(strings.ToLower(declared), strings.ToLower(checksumPrefix))
		checksum := core.NewChecksum(algorithm)
		if checksum == nil {
			return errNotImplemented.withMessage("O blobyard não confere o trailer " + declared + ".")
		}
		p.trailer, p.trailerHash = algorithm, checksum
	}
	if len(p.checksums) > 1 || len(p.checksums) == 1 && p.trailer != "" {
		return errInvalidArgument.withMessage("Envie um único checksum x-amz-checksum-*.")
	}
	return nil
}

func (p *payload) declareSHA256(declared string) error {
	if declared == sigv4.UnsignedPayload {
		return nil
	}
	if strings.HasPrefix(declared, "STREAMING-") {
		return errNotImplemented.withMessage("O blobyard não aceita corpo em " + declared + ".")
	}
	sum, err := hex.DecodeString(declared)
	if err != nil || len(sum) != sha256.Size {
		return errInvalidArgument.withMessage("x-amz-content-sha256 não é um SHA-256 em hexadecimal nem " + sigv4.UnsignedPayload + ".")
	}
	p.checks = append(p.checks, contentCheck{hash: sha256.New(), declared: sum, mismatch: errXAmzContentSHA256Mismatch})
	return nil
}

func (p *payload) declare(checksum hash.Hash, encoded string) error {
	declared, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(declared) != checksum.Size() {
		return errInvalidDigest
	}
	p.checks = append(p.checks, contentCheck{hash: checksum, declared: declared, mismatch: errBadDigest})
	return nil
}

// Read corta assim que o corpo passa do tamanho declarado: em aws-chunked, só ele limita quanto o
// cliente grava em disco.
func (p *payload) Read(buffer []byte) (int, error) {
	count, err := p.body.Read(buffer)
	p.received += int64(count)
	if errors.Is(err, sigv4.ErrMismatch) {
		return count, errSignatureDoesNotMatch
	}
	if err != nil && err != io.EOF {
		return count, fmt.Errorf("%w: %w", errIncompleteBody, err)
	}
	if p.received > p.size {
		return count, errIncompleteBody
	}
	return count, err
}

// verify só vale depois de ler o corpo até o fim. É a função que o motor chama antes de tornar
// o conteúdo visível.
func (p *payload) verify() (store.Digest, error) {
	if p.received != p.size {
		return store.Digest{}, errIncompleteBody
	}
	if err := p.declareTrailer(); err != nil {
		return store.Digest{}, err
	}
	for _, check := range p.checks {
		if !bytes.Equal(check.hash.Sum(nil), check.declared) {
			return store.Digest{}, check.mismatch
		}
	}
	if p.computed != "" {
		p.checksums[p.computed] = base64.StdEncoding.EncodeToString(p.computedHash.Sum(nil))
	}
	return store.Digest{ETag: hex.EncodeToString(p.etag.Sum(nil)), Checksums: p.checksums}, nil
}

// declareTrailer exige exatamente o trailer que x-amz-trailer anunciou. Só o anúncio está sob a
// assinatura dos cabeçalhos em todos os modos.
func (p *payload) declareTrailer() error {
	received := map[string]string{}
	if p.chunks != nil {
		received = p.chunks.Trailers()
	}
	if p.trailer == "" && len(received) == 0 {
		return nil
	}
	encoded, isPresent := received[strings.ToLower(checksumPrefix)+p.trailer]
	if !isPresent || len(received) != 1 {
		return errIncompleteBody.withMessage("Os trailers recebidos não são os anunciados em x-amz-trailer.")
	}
	p.checksums[p.trailer] = encoded
	return p.declare(p.trailerHash, encoded)
}
