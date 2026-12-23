package core

import (
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"hash"
	"hash/crc32"
	"hash/crc64"
)

// nvmePolynomial é o do CRC-64/NVME, invertido como a biblioteca padrão espera.
const nvmePolynomial = 0x9a6c9329ac4bc9b5

var checksums = map[string]func() hash.Hash{
	"crc32":     func() hash.Hash { return crc32.NewIEEE() },
	"crc32c":    func() hash.Hash { return crc32.New(crc32.MakeTable(crc32.Castagnoli)) },
	"crc64nvme": func() hash.Hash { return crc64.New(crc64.MakeTable(nvmePolynomial)) },
	"sha1":      sha1.New,
	"sha256":    sha256.New,
}

// NewChecksum devolve nil para algoritmo que o blobyard não confere.
func NewChecksum(algorithm string) hash.Hash {
	create, isKnown := checksums[algorithm]
	if !isKnown {
		return nil
	}
	return create()
}

// PartChecksum é o checksum de uma parte e o tamanho dela.
type PartChecksum struct {
	Sum  []byte
	Size int64
}

// CompositeChecksum é o checksum dos checksums das partes. O sufixo com a quantidade avisa o cliente
// que ele não confere com o conteúdo inteiro.
func CompositeChecksum(algorithm string, parts []PartChecksum) string {
	checksum := NewChecksum(algorithm)
	for _, part := range parts {
		checksum.Write(part.Sum)
	}
	return fmt.Sprintf("%s-%d", base64.StdEncoding.EncodeToString(checksum.Sum(nil)), len(parts))
}

// MultipartETag é o MD5 dos MD5 das partes, com a quantidade delas no fim.
func MultipartETag(etags []string) (string, error) {
	sum := md5.New()
	for _, etag := range etags {
		raw, err := hex.DecodeString(etag)
		if err != nil {
			return "", fmt.Errorf("ETag de parte %q: %w", etag, err)
		}
		sum.Write(raw)
	}
	return fmt.Sprintf("%x-%d", sum.Sum(nil), len(etags)), nil
}
