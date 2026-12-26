// Package blob grava e lê segmentos: arquivos imutáveis com um SHA-256 depois de cada bloco.
package blob

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"github.com/edsuuu/blobyard/internal/disk"
)

const (
	BlockSize = 1 << 20

	KindObject = "object"
	KindPart   = "part"

	magic = "BLOBYARDSEG1\n"
)

var ErrCorrupt = errors.New("segmento corrompido")

// Header identifica o segmento para uma futura reconstrução do índice. A leitura só usa o
// comprimento dele, para achar o início dos dados.
type Header struct {
	Bucket string `json:"bucket"`
	Key    string `json:"key"`
	Kind   string `json:"kind"`
	Block  int    `json:"block"`
}

func (h Header) encode() ([]byte, error) {
	h.Block = BlockSize
	line, err := json.Marshal(h)
	if err != nil {
		return nil, fmt.Errorf("codificar cabeçalho do segmento: %w", err)
	}
	return append(append([]byte(magic), line...), '\n'), nil
}

func newID() string {
	random := make([]byte, 16)
	rand.Read(random)
	return hex.EncodeToString(random)
}

func temporaryPath(id string) string {
	return "tmp/" + id
}

func shardPath(id string) string {
	return "seg/" + id[:2]
}

func segmentPath(id string) string {
	return shardPath(id) + "/" + id
}

func Remove(files disk.FS, id string) error {
	if err := files.Remove(segmentPath(id)); err != nil {
		return fmt.Errorf("apagar segmento: %w", err)
	}
	return nil
}

// Before devolve os segmentos com data de modificação anterior a limit. Arquivo com nome que não é
// de segmento fica de fora: não foi o blobyard que pôs ali.
func Before(files disk.FS, limit time.Time) ([]string, error) {
	ids := []string{}
	for shard := range 256 {
		folder := fmt.Sprintf("seg/%02x", shard)
		entries, err := files.ReadDir(folder)
		if err != nil {
			return nil, fmt.Errorf("listar segmentos: %w", err)
		}
		for _, entry := range entries {
			id := entry.Name()
			if len(id) != 32 || strings.Trim(id, "0123456789abcdef") != "" || shardPath(id) != folder {
				continue
			}
			info, err := entry.Info()
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("ler data do segmento %s: %w", id, err)
			}
			if info.ModTime().Before(limit) {
				ids = append(ids, id)
			}
		}
	}
	return ids, nil
}

func blockCount(size int64) int64 {
	return (size + BlockSize - 1) / BlockSize
}

func storedSize(size int64) int64 {
	return size + blockCount(size)*sha256.Size
}
