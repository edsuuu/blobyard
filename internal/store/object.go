package store

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"syscall"
	"time"

	"github.com/edsuuu/blobyard/internal/blob"
	"github.com/edsuuu/blobyard/internal/core"
	"github.com/edsuuu/blobyard/internal/index"
)

const nullVersion = index.NullVersion

// Digest é o que se sabe do conteúdo depois de ler o corpo inteiro.
type Digest struct {
	ETag      string
	Checksums map[string]string
}

// Put grava body e só devolve nil com dado e índice sincronizados. verify roda no fim do corpo,
// antes de qualquer efeito visível; se falhar, nada é gravado. De version entram só os
// cabeçalhos, os metadados e o tamanho declarado, que a reserva confere antes de ler o corpo.
// Com ErrUncertain nenhum segmento é apagado, nem o novo nem o antigo: não dá para saber qual dos
// dois o índice vai citar depois de reiniciar.
func (s *Store) Put(bucket, key string, version Version, body io.Reader, verify func() (Digest, error)) (Version, error) {
	return s.put(bucket, key, version, body, verify, false)
}

// PutIfAbsent é Put que devolve core.ErrPreconditionFailed se o objeto existir. A conferência é
// feita na mesma transação que grava, então entre dois envios simultâneos só um entra.
func (s *Store) PutIfAbsent(bucket, key string, version Version, body io.Reader, verify func() (Digest, error)) (Version, error) {
	return s.put(bucket, key, version, body, verify, true)
}

func (s *Store) put(bucket, key string, version Version, body io.Reader, verify func() (Digest, error), isOnlyNew bool) (Version, error) {
	if _, err := s.Bucket(bucket); err != nil {
		return Version{}, err
	}
	header := blob.Header{Bucket: bucket, Key: key, Kind: blob.KindObject}
	err := s.save(header, version.Size, body, verify, func(tx *index.Tx, digest Digest, segment index.Segment) (released []index.Segment, err error) {
		version.Size = segment.Size
		version.ETag = digest.ETag
		version.Checksums = digest.Checksums
		version.Segments = []index.Segment{segment}
		return addVersion(tx, bucket, key, &version, isOnlyNew)
	})
	if err != nil {
		return Version{}, err
	}
	return version, nil
}

// save é o caminho de todo conteúdo novo: reserva, segmento sincronizado e, por último, record na
// transação que o torna visível. record pode rodar mais de uma vez e devolve os segmentos que deixam
// de ter referência.
func (s *Store) save(
	header blob.Header,
	declared int64,
	body io.Reader,
	verify func() (Digest, error),
	record func(tx *index.Tx, digest Digest, segment index.Segment) (released []index.Segment, err error),
) error {
	if s.index.IsSuspended() {
		return ErrSuspended
	}
	if err := s.checkRoom(declared); err != nil {
		return err
	}

	pending, err := blob.Write(s.files, header, body)
	if errors.Is(err, syscall.ENOSPC) {
		return fmt.Errorf("%w: %w", ErrNoSpace, err)
	}
	if err != nil {
		return err
	}
	digest, err := verify()
	if err != nil {
		return errors.Join(err, pending.Discard())
	}
	s.inflight.Store(pending.ID, nil)
	if err := pending.Publish(); err != nil {
		s.inflight.Delete(pending.ID)
		return err
	}

	segment := index.Segment{ID: pending.ID, Size: pending.Size}
	var released []index.Segment
	err = s.index.Batch(func(tx *index.Tx) (err error) {
		released, err = record(tx, digest, segment)
		return err
	})
	if errors.Is(err, index.ErrUncertain) {
		return err
	}
	s.inflight.Delete(pending.ID)
	if err != nil {
		s.removeSegments([]index.Segment{segment})
		return err
	}
	s.removeSegments(released)
	return nil
}

// addVersion grava a versão como a mais nova da chave, conforme o versionamento do bucket, e devolve os
// segmentos da versão que ela substitui.
func addVersion(tx *index.Tx, bucket, key string, version *Version, isOnlyNew bool) (released []index.Segment, err error) {
	target, err := tx.Bucket(bucket)
	if err != nil {
		return nil, err
	}
	if isOnlyNew {
		if err := refuseExisting(tx, bucket, key); err != nil {
			return nil, err
		}
	}
	version.ID, version.Corrupt, version.Modified = "", false, time.Now().UTC()
	var replaced Version
	if core.ReplacesNull(target.Versioning) {
		version.ID = nullVersion
		replaced, err = removeVersion(tx, bucket, key, nullVersion)
		if err != nil {
			return nil, err
		}
	}
	return replaced.Segments, tx.AddVersion(bucket, key, version)
}

// refuseExisting trata o marcador de exclusão como ausência: para o cliente o objeto não existe.
func refuseExisting(tx *index.Tx, bucket, key string) error {
	latest, err := tx.Latest(bucket, key)
	if errors.Is(err, index.ErrNoSuchKey) {
		return nil
	}
	if err != nil {
		return err
	}
	if !latest.Marker {
		return core.ErrPreconditionFailed
	}
	return nil
}

// checkRoom recusa o envio que deixaria o disco abaixo da reserva.
// ponytail: a conta é por requisição; vários envios grandes ao mesmo tempo ainda podem encher o
// disco. Saída: descontar o que falta dos envios em curso.
func (s *Store) checkRoom(declared int64) error {
	free, err := s.files.Free()
	if err != nil {
		return err
	}
	if free < s.Reserve+uint64(declared) {
		return fmt.Errorf("%w: %d bytes livres, %d declarados e reserva de %d", ErrNoSpace, free, declared, s.Reserve)
	}
	return nil
}

// Head devolve a versão pedida; versionID vazio é a mais nova. Ela pode ser um marcador de exclusão
// (Marker), que não tem conteúdo: quem chama decide o que responder.
func (s *Store) Head(bucket, key, versionID string) (Version, error) {
	var version Version
	err := s.index.View(func(tx *index.Tx) (err error) {
		if versionID == "" {
			version, err = tx.Latest(bucket, key)
			return err
		}
		version, err = tx.Find(bucket, key, versionID)
		return err
	})
	return version, err
}

// Get é Head com um leitor do conteúdo, que o chamador fecha.
func (s *Store) Get(bucket, key, versionID string) (Version, *Reader, error) {
	version, err := s.Head(bucket, key, versionID)
	if err != nil {
		return Version{}, nil, err
	}
	return version, s.Read(Object{Bucket: bucket, Key: key, Version: version}), nil
}

// Read devolve um leitor do objeto inteiro, que o chamador fecha.
func (s *Store) Read(object Object) *Reader {
	return &Reader{store: s, object: object, segments: object.Version.Segments, left: object.Version.Size}
}

// Reader percorre os segmentos de uma versão, bloco a bloco.
type Reader struct {
	store    *Store
	object   Object
	segments []index.Segment
	skip     int64
	left     int64
	current  *blob.Reader
	block    int64
	// rest é o que Read ainda não entregou do último pedaço.
	rest []byte
}

// Limit restringe a leitura a uma faixa que cabe no objeto. Vale antes do primeiro Next.
func (r *Reader) Limit(start, length int64) {
	r.skip, r.left = start, length
}

// Next devolve o próximo pedaço já conferido, válido até a chamada seguinte, ou io.EOF no fim.
// Falha por dano marca a versão e devolve ErrCorrupt. Se a versão saiu do índice, a falha não
// é dano e o erro é ErrChanged.
func (r *Reader) Next() ([]byte, error) {
	content, err := r.next()
	if !errors.Is(err, ErrCorrupt) {
		return content, err
	}
	exists, markErr := r.store.MarkCorrupt(r.object)
	if markErr != nil {
		slog.Error("dano encontrado, mas a marca não foi gravada", "bucket", r.object.Bucket, "chave", r.object.Key, "erro", markErr)
		return nil, err
	}
	if !exists {
		return nil, fmt.Errorf("%w: %w", ErrChanged, err)
	}
	return nil, err
}

func (r *Reader) next() ([]byte, error) {
	for r.left > 0 {
		if r.current == nil {
			if len(r.segments) == 0 {
				return nil, fmt.Errorf("%w: os segmentos somam menos que o tamanho do objeto", ErrCorrupt)
			}
			segment := r.segments[0]
			r.segments = r.segments[1:]
			if r.skip >= segment.Size {
				r.skip -= segment.Size
				continue
			}
			opened, err := blob.Open(r.store.files, segment.ID, segment.Size)
			if err != nil {
				return nil, err
			}
			r.current, r.block, r.skip = opened, r.skip/blob.BlockSize, r.skip%blob.BlockSize
		}
		if r.block == r.current.Blocks() {
			if err := r.Close(); err != nil {
				return nil, err
			}
			continue
		}

		content, err := r.current.Block(r.block)
		if err != nil {
			return nil, err
		}
		content = content[r.skip:]
		content = content[:min(int64(len(content)), r.left)]
		r.block, r.skip, r.left = r.block+1, 0, r.left-int64(len(content))
		return content, nil
	}
	return nil, io.EOF
}

// Read entrega o mesmo que Next, para quem copia. Não misture os dois na mesma leitura.
func (r *Reader) Read(buffer []byte) (int, error) {
	if len(r.rest) == 0 {
		content, err := r.Next()
		if err != nil {
			return 0, err
		}
		r.rest = content
	}
	count := copy(buffer, r.rest)
	r.rest = r.rest[count:]
	return count, nil
}

func (r *Reader) Close() error {
	if r.current == nil {
		return nil
	}
	current := r.current
	r.current = nil
	return current.Close()
}
