package blob

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"syscall"

	"github.com/edsuuu/blobyard/internal/disk"
)

// maxHeader cobre a maior chave (1024 bytes) com cada byte ocupando seis no JSON, mais o bucket.
const maxHeader = 8 << 10

type Reader struct {
	file   disk.File
	id     string
	start  int64
	size   int64
	buffer []byte
}

// Open recebe o tamanho guardado no índice. Arquivo cortado abre: os blocos que sobraram inteiros
// continuam legíveis, e Block reprova o cortado e os que faltam.
func Open(files disk.FS, id string, size int64) (*Reader, error) {
	file, err := files.Open(segmentPath(id))
	if err != nil {
		return nil, fmt.Errorf("abrir segmento: %w", asDamage(err))
	}
	info, err := file.Stat()
	if err != nil {
		return nil, errors.Join(fmt.Errorf("ler tamanho do segmento: %w", err), file.Close())
	}

	start, found := dataStart(file)
	if !found {
		start = info.Size() - storedSize(size)
	}
	// Arquivo maior que o esperado não é um corte: não dá para saber onde o excesso entrou.
	if start < int64(len(magic)) || start > maxHeader || info.Size() > start+storedSize(size) {
		return nil, errors.Join(fmt.Errorf("%w: %s tem %d bytes", ErrCorrupt, id, info.Size()), file.Close())
	}
	return &Reader{file: file, id: id, start: start, size: size}, nil
}

// dataStart acha o fim do cabeçalho. Se ele está danificado ou ilegível, devolve false e o início
// é contado a partir do fim do arquivo, o que só acerta quando nada foi cortado.
func dataStart(file io.ReaderAt) (int64, bool) {
	buffer := make([]byte, maxHeader)
	count, err := file.ReadAt(buffer, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return 0, false
	}
	header, isSegment := bytes.CutPrefix(buffer[:count], []byte(magic))
	line, _, isWhole := bytes.Cut(header, []byte("\n"))
	if !isSegment || !isWhole || !json.Valid(line) {
		return 0, false
	}
	return int64(len(magic) + len(line) + 1), true
}

func (r *Reader) Blocks() int64 {
	return blockCount(r.size)
}

// Block devolve o bloco já conferido. O conteúdo vale até a próxima chamada.
func (r *Reader) Block(number int64) ([]byte, error) {
	length := min(r.size-number*BlockSize, BlockSize)
	if number < 0 || length <= 0 {
		return nil, fmt.Errorf("bloco %d não existe em %s", number, r.id)
	}
	if r.buffer == nil {
		r.buffer = make([]byte, min(r.size, BlockSize)+sha256.Size)
	}

	stored := r.buffer[:length+sha256.Size]
	_, err := r.file.ReadAt(stored, r.start+number*(BlockSize+sha256.Size))
	if errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: %s acaba no meio do bloco %d", ErrCorrupt, r.id, number)
	}
	if err != nil {
		return nil, fmt.Errorf("ler bloco %d de %s: %w", number, r.id, asDamage(err))
	}
	if sha256.Sum256(stored[:length]) != [sha256.Size]byte(stored[length:]) {
		return nil, fmt.Errorf("%w: %s não confere com o hash no bloco %d", ErrCorrupt, r.id, number)
	}
	return stored[:length], nil
}

// asDamage põe ErrCorrupt em segmento ausente e em setor ilegível. Falta de descritor ou de
// permissão não é dano: marcaria um objeto bom.
func asDamage(err error) error {
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.EIO) {
		return fmt.Errorf("%w: %w", ErrCorrupt, err)
	}
	return err
}

func (r *Reader) Close() error {
	return r.file.Close()
}
