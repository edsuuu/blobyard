package store

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/edsuuu/blobyard/internal/blob"
	"github.com/edsuuu/blobyard/internal/core"
	"github.com/edsuuu/blobyard/internal/index"
)

const (
	minPartSize = 5 << 20

	ChecksumComposite  = "COMPOSITE"
	ChecksumFullObject = "FULL_OBJECT"
)

var (
	ErrInvalidPart      = errors.New("parte ausente ou diferente da enviada")
	ErrPartOrder        = errors.New("partes fora de ordem")
	ErrPartTooSmall     = errors.New("parte pequena demais")
	ErrChecksumMismatch = errors.New("o checksum do objeto não confere")
	ErrSizeMismatch     = errors.New("o tamanho do objeto não confere")
	// ErrChecksumUnknown é o checksum que o envio não combinou ao ser criado: não há com o que comparar.
	ErrChecksumUnknown = errors.New("o envio em partes não foi criado com esse checksum")
)

// Completion é o que o cliente afirma ao concluir um envio. Campo vazio ou nil não é conferido.
type Completion struct {
	Parts []CompletedPart
	// Checksums e ChecksumType são os do objeto inteiro.
	Checksums    map[string]string
	ChecksumType string
	Size         *int64
	IsOnlyNew    bool
}

type CompletedPart struct {
	Number    int
	ETag      string
	Checksums map[string]string
}

// ChecksumTypeOf lê o tipo no próprio valor: só o composto traz a quantidade de partes depois de um
// hífen, que o base64 não usa.
func ChecksumTypeOf(value string) string {
	if strings.Contains(value, "-") {
		return ChecksumComposite
	}
	return ChecksumFullObject
}

func (s *Store) CreateUpload(bucket string, upload Upload) (Upload, error) {
	upload.Created = time.Now().UTC()
	err := s.index.Batch(func(tx *index.Tx) error { return tx.AddUpload(bucket, &upload) })
	return upload, err
}

func (s *Store) Upload(bucket, key, uploadID string) (Upload, error) {
	var upload Upload
	err := s.index.View(func(tx *index.Tx) (err error) {
		upload, err = tx.Upload(bucket, key, uploadID)
		return err
	})
	return upload, err
}

// PutPart segue as regras de Put. Regravar uma parte apaga o segmento anterior depois do commit.
func (s *Store) PutPart(bucket, key, uploadID string, number int, declared int64, body io.Reader, verify func() (Digest, error)) (Part, error) {
	if _, err := s.Upload(bucket, key, uploadID); err != nil {
		return Part{}, err
	}
	var part Part
	header := blob.Header{Bucket: bucket, Key: key, Kind: blob.KindPart}
	err := s.save(header, declared, body, verify, func(tx *index.Tx, digest Digest, segment index.Segment) (released []index.Segment, err error) {
		part = Part{
			Number:    number,
			Size:      segment.Size,
			ETag:      digest.ETag,
			Modified:  time.Now().UTC(),
			Checksums: digest.Checksums,
			Segments:  []index.Segment{segment},
		}
		return tx.PutPart(bucket, key, uploadID, part)
	})
	if err != nil {
		return Part{}, err
	}
	return part, nil
}

// Parts devolve o envio e todas as partes dele, em ordem de número.
func (s *Store) Parts(bucket, key, uploadID string) (Upload, []Part, error) {
	var upload Upload
	var parts []Part
	err := s.index.View(func(tx *index.Tx) (err error) {
		upload, err = tx.Upload(bucket, key, uploadID)
		if err != nil {
			return err
		}
		parts, err = tx.Parts(bucket, key, uploadID)
		return err
	})
	return upload, parts, err
}

// ListUploads devolve os envios depois de uploadMarker na chave query.After, ou depois da chave inteira
// se uploadMarker vier vazio.
func (s *Store) ListUploads(bucket string, query core.Query, uploadMarker string) (core.Listing[Upload], error) {
	var listing core.Listing[Upload]
	if query.After != "" {
		query.From = index.AfterUpload(query.After, uploadMarker)
	}
	err := s.index.View(func(tx *index.Tx) error {
		seek, err := tx.SeekUploads(bucket)
		if err != nil {
			return err
		}
		listing, err = core.List(seek, query)
		return err
	})
	return listing, err
}

// CompleteUpload publica o objeto apontando para os segmentos das partes: nada é copiado, e a versão
// nova e o fim do envio valem na mesma transação. As partes que ficaram de fora saem do disco.
func (s *Store) CompleteUpload(bucket, key, uploadID string, wanted Completion) (Version, error) {
	var version Version
	var released []index.Segment
	err := s.index.Batch(func(tx *index.Tx) error {
		upload, err := tx.Upload(bucket, key, uploadID)
		if err != nil {
			return err
		}
		parts, err := tx.Parts(bucket, key, uploadID)
		if err != nil {
			return err
		}
		chosen, unused, err := choose(parts, wanted.Parts)
		if err != nil {
			return err
		}
		version, err = assemble(upload, chosen, wanted)
		if err != nil {
			return err
		}
		replaced, err := addVersion(tx, bucket, key, &version, wanted.IsOnlyNew)
		if err != nil {
			return err
		}
		released = append(unused, replaced...)
		_, err = tx.DeleteUpload(bucket, key, uploadID)
		return err
	})
	if err != nil {
		return Version{}, err
	}
	s.removeSegments(released)
	return version, nil
}

// choose separa as partes que o cliente listou e devolve em unused os segmentos das outras. A ordem
// tem de ser crescente, o que também impede a mesma parte duas vezes.
func choose(stored []Part, wanted []CompletedPart) (chosen []Part, unused []index.Segment, err error) {
	last := 0
	for _, asked := range wanted {
		if asked.Number <= last {
			return nil, nil, ErrPartOrder
		}
		last = asked.Number
	}

	left := map[int]Part{}
	for _, part := range stored {
		left[part.Number] = part
	}
	for position, asked := range wanted {
		part, exists := left[asked.Number]
		if !exists || part.ETag != asked.ETag {
			return nil, nil, fmt.Errorf("%w: parte %d", ErrInvalidPart, asked.Number)
		}
		for algorithm, value := range asked.Checksums {
			if part.Checksums[algorithm] != value {
				return nil, nil, fmt.Errorf("%w: checksum %s da parte %d", ErrInvalidPart, algorithm, asked.Number)
			}
		}
		if part.Size < minPartSize && position < len(wanted)-1 {
			return nil, nil, fmt.Errorf("%w: parte %d com %d bytes", ErrPartTooSmall, asked.Number, part.Size)
		}
		chosen = append(chosen, part)
		delete(left, asked.Number)
	}
	for _, part := range left {
		unused = append(unused, part.Segments...)
	}
	return chosen, unused, nil
}

// assemble monta a versão e confere o que o cliente afirmou sobre o objeto inteiro.
func assemble(upload Upload, parts []Part, wanted Completion) (Version, error) {
	version := Version{Headers: upload.Headers, Metadata: upload.Metadata}
	etags := []string{}
	for _, part := range parts {
		version.Size += part.Size
		version.Segments = append(version.Segments, part.Segments...)
		etags = append(etags, part.ETag)
	}
	etag, err := core.MultipartETag(etags)
	if err != nil {
		return Version{}, err
	}
	version.ETag = etag
	if wanted.Size != nil && *wanted.Size != version.Size {
		return Version{}, fmt.Errorf("%w: %d bytes", ErrSizeMismatch, version.Size)
	}

	checksumType := ""
	if upload.Algorithm != "" {
		value, err := objectChecksum(upload, parts)
		if err != nil {
			return Version{}, err
		}
		version.Checksums = map[string]string{upload.Algorithm: value}
		checksumType = ChecksumTypeOf(value)
	}
	if wanted.ChecksumType != "" && wanted.ChecksumType != checksumType {
		return Version{}, ErrChecksumUnknown
	}
	for algorithm, value := range wanted.Checksums {
		if algorithm != upload.Algorithm {
			return Version{}, ErrChecksumUnknown
		}
		if value != version.Checksums[algorithm] {
			return Version{}, ErrChecksumMismatch
		}
	}
	return version, nil
}

func objectChecksum(upload Upload, parts []Part) (string, error) {
	sums := []core.PartChecksum{}
	for _, part := range parts {
		sum, err := base64.StdEncoding.DecodeString(part.Checksums[upload.Algorithm])
		if err != nil || len(sum) == 0 {
			return "", fmt.Errorf("parte %d sem checksum %s: %w", part.Number, upload.Algorithm, errors.Join(index.ErrCorruptRecord, err))
		}
		sums = append(sums, core.PartChecksum{Sum: sum, Size: part.Size})
	}
	if !upload.IsFullObject {
		return core.CompositeChecksum(upload.Algorithm, sums), nil
	}
	combined, err := core.CombineChecksums(upload.Algorithm, sums)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(combined), nil
}

func (s *Store) AbortUpload(bucket, key, uploadID string) error {
	var released []index.Segment
	err := s.index.Batch(func(tx *index.Tx) (err error) {
		released, err = tx.DeleteUpload(bucket, key, uploadID)
		return err
	})
	if err != nil {
		return err
	}
	s.removeSegments(released)
	return nil
}

// AbortStaleUploads aborta os envios que não recebem uma parte desde antes de limit. Falha em um bucket
// não impede os outros.
func (s *Store) AbortStaleUploads(limit time.Time) (aborted int, err error) {
	buckets, err := s.Buckets()
	if err != nil {
		return 0, err
	}
	var failures []error
	for _, bucket := range buckets {
		count, err := s.abortStaleIn(bucket.Name, limit)
		aborted += count
		if err != nil {
			failures = append(failures, fmt.Errorf("bucket %s: %w", bucket.Name, err))
		}
	}
	return aborted, errors.Join(failures...)
}

func (s *Store) abortStaleIn(bucket string, limit time.Time) (aborted int, err error) {
	stale := []Upload{}
	err = s.index.View(func(tx *index.Tx) error {
		seek, err := tx.SeekUploads(bucket)
		if err != nil {
			return err
		}
		from := ""
		for {
			entry, found, err := seek(from)
			if err != nil || !found {
				return err
			}
			from = entry.Next
			hasExpired, err := isStale(tx, bucket, entry.Value, limit)
			if err != nil {
				slog.Error("envio em partes ilegível não expira sozinho; aborte-o à mão", "bucket", bucket, "chave", entry.Key, "envio", entry.Value.ID, "erro", err)
				continue
			}
			if hasExpired {
				stale = append(stale, entry.Value)
			}
		}
	})
	if err != nil {
		return 0, err
	}

	for _, upload := range stale {
		isAborted, err := s.abortIfStale(bucket, upload, limit)
		if err != nil {
			return aborted, err
		}
		if isAborted {
			aborted++
			slog.Info("envio em partes parado foi abortado", "bucket", bucket, "chave", upload.Key, "envio", upload.ID)
		}
	}
	return aborted, nil
}

// abortIfStale confere de novo dentro da transação: uma parte pode ter chegado, ou o envio pode ter sido
// concluído, desde a listagem.
func (s *Store) abortIfStale(bucket string, upload Upload, limit time.Time) (isAborted bool, err error) {
	var released []index.Segment
	err = s.index.Batch(func(tx *index.Tx) (err error) {
		released = nil
		isAborted, err = isStale(tx, bucket, upload, limit)
		if err != nil || !isAborted {
			return err
		}
		released, err = tx.DeleteUpload(bucket, upload.Key, upload.ID)
		return err
	})
	if errors.Is(err, ErrNoSuchUpload) || errors.Is(err, ErrNoSuchBucket) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	s.removeSegments(released)
	return isAborted, nil
}

func isStale(tx *index.Tx, bucket string, upload Upload, limit time.Time) (bool, error) {
	parts, err := tx.Parts(bucket, upload.Key, upload.ID)
	if err != nil {
		return false, err
	}
	last := upload.Created
	for _, part := range parts {
		if part.Modified.After(last) {
			last = part.Modified
		}
	}
	return last.Before(limit), nil
}
