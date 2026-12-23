package sigv4

import (
	"bufio"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"slices"
	"strconv"
	"strings"
)

// Valores de x-amz-content-sha256 em que o corpo vem em pedaços aws-chunked.
const (
	ChunkedUnsignedTrailer = "STREAMING-UNSIGNED-PAYLOAD-TRAILER"
	ChunkedSigned          = "STREAMING-AWS4-HMAC-SHA256-PAYLOAD"
	ChunkedSignedTrailer   = "STREAMING-AWS4-HMAC-SHA256-PAYLOAD-TRAILER"
)

const (
	chunkSignature   = "chunk-signature="
	trailerSignature = "x-amz-trailer-signature"
	maxTrailers      = 8
)

var ErrChunk = errors.New("corpo aws-chunked malformado")

func (s Signature) IsChunked() bool {
	return slices.Contains([]string{ChunkedUnsignedTrailer, ChunkedSigned, ChunkedSignedTrailer}, s.PayloadHash)
}

// ChunkedBody entrega o conteúdo sem a moldura aws-chunked. A assinatura de um pedaço só é
// conferida no fim dele: o conteúdo só vale depois de io.EOF.
type ChunkedBody struct {
	source      *bufio.Reader
	signer      *chunkSigner
	hasTrailers bool
	trailers    map[string]string

	remaining int64
	signature string
	hash      hash.Hash
	ended     error
}

// DecodeBody só vale para Signature já aprovada por Check e com IsChunked.
func (s Signature) DecodeBody(body io.Reader, secret string) *ChunkedBody {
	decoded := &ChunkedBody{
		source:      bufio.NewReader(body),
		hasTrailers: s.PayloadHash != ChunkedSigned,
		trailers:    map[string]string{},
		hash:        sha256.New(),
	}
	if s.PayloadHash != ChunkedUnsignedTrailer {
		decoded.signer = &chunkSigner{
			key:      signingKey(secret, s.date, s.region),
			context:  s.timestamp + "\n" + s.scope(),
			previous: s.signature,
		}
	}
	return decoded
}

// Trailers só está completo depois de io.EOF. Os nomes vêm em minúsculas.
func (b *ChunkedBody) Trailers() map[string]string {
	return b.trailers
}

func (b *ChunkedBody) Read(buffer []byte) (int, error) {
	if b.ended != nil || len(buffer) == 0 {
		return 0, b.ended
	}
	if b.remaining == 0 {
		if b.ended = b.nextChunk(); b.ended != nil {
			return 0, b.ended
		}
	}

	count, err := b.source.Read(buffer[:min(int64(len(buffer)), b.remaining)])
	if b.signer != nil {
		b.hash.Write(buffer[:count])
	}
	b.remaining -= int64(count)
	switch {
	case b.remaining == 0:
		b.ended = b.closeChunk()
	case count == 0:
		b.ended = cut(err)
	}
	return count, b.ended
}

// nextChunk devolve io.EOF quando o corpo terminou e tudo nele confere.
func (b *ChunkedBody) nextChunk() error {
	line, err := b.line()
	if err != nil {
		return err
	}
	digits, extension, _ := strings.Cut(line, ";")
	size, err := strconv.ParseUint(digits, 16, 63)
	if err != nil {
		return fmt.Errorf("%w: tamanho de pedaço inválido", ErrChunk)
	}
	b.remaining = int64(size)
	b.signature, _ = strings.CutPrefix(extension, chunkSignature)
	if size > 0 {
		return nil
	}

	if err := b.checkChunk(); err != nil {
		return err
	}
	if err := b.readTrailers(); err != nil {
		return err
	}
	if _, err := b.source.ReadByte(); err != io.EOF {
		return errors.Join(fmt.Errorf("%w: há bytes depois do fim", ErrChunk), err)
	}
	return io.EOF
}

func (b *ChunkedBody) closeChunk() error {
	line, err := b.line()
	if err != nil {
		return err
	}
	if line != "" {
		return fmt.Errorf("%w: o pedaço passa do tamanho declarado", ErrChunk)
	}
	return b.checkChunk()
}

func (b *ChunkedBody) checkChunk() error {
	if b.signer == nil {
		return nil
	}
	digest := hex.EncodeToString(b.hash.Sum(nil))
	b.hash.Reset()
	return b.signer.check(b.signature, algorithm+"-PAYLOAD", hexSHA256(""), digest)
}

// readTrailers vai até a linha vazia que encerra o corpo.
func (b *ChunkedBody) readTrailers() error {
	var signed strings.Builder
	received := ""
	for {
		line, err := b.line()
		if err != nil {
			return err
		}
		if line == "" {
			break
		}
		name, value, found := strings.Cut(line, ":")
		name, value = strings.ToLower(strings.TrimSpace(name)), strings.TrimSpace(value)
		_, isRepeated := b.trailers[name]
		if !found || !b.hasTrailers || isRepeated || len(b.trailers) == maxTrailers {
			return fmt.Errorf("%w: trailer inesperado", ErrChunk)
		}
		if b.signer != nil && name == trailerSignature {
			received = value
			continue
		}
		b.trailers[name] = value
		signed.WriteString(name + ":" + value + "\n")
	}
	if b.signer == nil || !b.hasTrailers {
		return nil
	}
	return b.signer.check(received, algorithm+"-TRAILER", hexSHA256(signed.String()))
}

// line não passa do buffer de b.source: linha maior que ele é recusada sem ocupar memória.
func (b *ChunkedBody) line() (string, error) {
	raw, err := b.source.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		return "", fmt.Errorf("%w: linha longa demais", ErrChunk)
	}
	if err != nil {
		return "", cut(err)
	}
	line, found := strings.CutSuffix(string(raw), "\r\n")
	if !found {
		return "", fmt.Errorf("%w: linha sem CRLF", ErrChunk)
	}
	return line, nil
}

// cut impede que um corpo cortado no meio passe por corpo terminado.
func cut(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

// chunkSigner encadeia as assinaturas: a de cada pedaço depende da anterior, e a primeira, da
// assinatura dos cabeçalhos.
type chunkSigner struct {
	key      []byte
	context  string
	previous string
}

func (c *chunkSigner) check(received, kind string, digests ...string) error {
	text := strings.Join(append([]string{kind, c.context, c.previous}, digests...), "\n")
	expected := hex.EncodeToString(hmacSHA256(c.key, text))
	if !hmac.Equal([]byte(expected), []byte(received)) {
		return fmt.Errorf("%w: pedaço ou trailer adulterado", ErrMismatch)
	}
	c.previous = expected
	return nil
}
