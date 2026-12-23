package blob

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"

	"github.com/edsuuu/blobyard/internal/disk"
)

// Pending é um segmento inteiro em tmp/, ainda não sincronizado nem visível.
// Quem recebe chama Publish ou Discard, uma vez.
type Pending struct {
	ID   string
	Size int64

	files disk.FS
	file  disk.File
}

// Write consome body até o fim. Em erro, nada fica em tmp/.
func Write(files disk.FS, header Header, body io.Reader) (*Pending, error) {
	line, err := header.encode()
	if err != nil {
		return nil, err
	}

	id := newID()
	file, err := files.Create(temporaryPath(id))
	if err != nil {
		return nil, fmt.Errorf("criar segmento: %w", err)
	}
	pending := &Pending{ID: id, files: files, file: file}

	if err := pending.fill(line, body); err != nil {
		return nil, errors.Join(err, pending.Discard())
	}
	return pending, nil
}

func (p *Pending) fill(header []byte, body io.Reader) error {
	if _, err := p.file.Write(header); err != nil {
		return fmt.Errorf("gravar cabeçalho do segmento: %w", err)
	}

	buffer := make([]byte, BlockSize+sha256.Size)
	for {
		count, ended, err := readBlock(body, buffer[:BlockSize])
		if err != nil {
			return fmt.Errorf("ler corpo: %w", err)
		}
		if count == 0 {
			return nil
		}

		sum := sha256.Sum256(buffer[:count])
		copy(buffer[count:], sum[:])
		if _, err := p.file.Write(buffer[:count+sha256.Size]); err != nil {
			return fmt.Errorf("gravar bloco do segmento: %w", err)
		}
		p.Size += int64(count)
		if ended {
			return nil
		}
	}
}

// readBlock existe porque io.ReadFull devolve io.ErrUnexpectedEOF tanto para o fim normal do
// corpo quanto para o cliente que sumiu no meio do envio.
func readBlock(body io.Reader, block []byte) (count int, ended bool, err error) {
	for count < len(block) {
		read, err := body.Read(block[count:])
		count += read
		if err == io.EOF {
			return count, true, nil
		}
		if err != nil {
			return count, false, err
		}
	}
	return count, false, nil
}

// Publish só devolve nil com os dados e o nome definitivo sincronizados.
func (p *Pending) Publish() error {
	if err := p.file.Sync(); err != nil {
		return errors.Join(fmt.Errorf("sincronizar segmento: %w", err), p.Discard())
	}
	if err := p.file.Close(); err != nil {
		return errors.Join(fmt.Errorf("fechar segmento: %w", err), p.files.Remove(temporaryPath(p.ID)))
	}
	if err := p.files.Rename(temporaryPath(p.ID), segmentPath(p.ID)); err != nil {
		return errors.Join(fmt.Errorf("publicar segmento: %w", err), p.files.Remove(temporaryPath(p.ID)))
	}
	if err := p.files.SyncDir(shardPath(p.ID)); err != nil {
		return errors.Join(fmt.Errorf("sincronizar pasta do segmento: %w", err), Remove(p.files, p.ID))
	}
	return nil
}

func (p *Pending) Discard() error {
	return errors.Join(p.file.Close(), p.files.Remove(temporaryPath(p.ID)))
}
