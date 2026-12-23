package store

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"time"

	"github.com/edsuuu/blobyard/internal/blob"
	"github.com/edsuuu/blobyard/internal/index"
)

const (
	orphanAge = 24 * time.Hour
	pageSize  = 100
)

func (s *Store) LastScrub() (Scrub, error) {
	var last Scrub
	err := s.index.View(func(tx *index.Tx) (err error) {
		last, err = tx.LastScrub()
		return err
	})
	return last, err
}

func (s *Store) SaveScrub(finished Scrub) error {
	return s.index.Batch(func(tx *index.Tx) error { return tx.SaveScrub(finished) })
}

// EachVersion visita todas as versões fora de transação, para uma leitura longa não segurar o
// índice. unreadable conta os registros ilegíveis, que vão para o log.
func (s *Store) EachVersion(visit func(object Object) error) (unreadable int, err error) {
	var last index.Position
	for more := true; more; {
		var page []Object
		var damaged []error
		err := s.index.View(func(tx *index.Tx) error {
			page, damaged, last, more = tx.VersionsAfter(last, pageSize)
			return nil
		})
		if err != nil {
			return unreadable, err
		}
		for _, failure := range damaged {
			slog.Error("registro do índice ilegível", "erro", failure)
		}
		unreadable += len(damaged)
		for _, object := range page {
			if err := visit(object); err != nil {
				return unreadable, err
			}
		}
	}
	return unreadable, nil
}

// CollectOrphans apaga os segmentos com mais de 24 horas que nenhum registro cita.
func (s *Store) CollectOrphans() (removed int, err error) {
	return s.collectOrphans(time.Now().Add(-orphanAge))
}

func (s *Store) collectOrphans(limit time.Time) (removed int, err error) {
	candidates, err := s.orphanCandidates(limit)
	if err != nil {
		return 0, err
	}
	if err := s.dropReferenced(candidates); err != nil {
		return 0, err
	}
	for id := range candidates {
		err := blob.Remove(s.files, id)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			slog.Warn("segmento órfão ficou no disco", "segmento", id, "erro", err)
			continue
		}
		removed++
	}
	return removed, nil
}

// orphanCandidates tira os segmentos em trânsito depois de listar a pasta, nunca antes: a data de
// modificação não protege quem ficou parado entre o rename e o commit.
// ponytail: os ids antigos ficam todos na memória, cerca de 100 bytes cada. Saída: coletar por pasta.
func (s *Store) orphanCandidates(limit time.Time) (map[string]struct{}, error) {
	ids, err := blob.Before(s.files, limit)
	if err != nil {
		return nil, err
	}
	candidates := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if _, isInflight := s.inflight.Load(id); !isInflight {
			candidates[id] = struct{}{}
		}
	}
	return candidates, nil
}

// dropReferenced lê o índice inteiro em uma transação só: um Complete move a referência de u/ para
// o/, e em duas transações ela poderia não aparecer em nenhuma.
// ponytail: a transação longa segura as páginas livres do bbolt, e o índice pode crescer durante a
// coleta. Se justo nesse intervalo o bbolt precisar aumentar o mapa do arquivo, as requisições esperam
// a leitura acabar. Saída: contagem de referências no índice.
func (s *Store) dropReferenced(candidates map[string]struct{}) error {
	err := s.index.DurableView(func(tx *index.Tx) error {
		return tx.References(func(id string) { delete(candidates, id) })
	})
	if err != nil {
		return fmt.Errorf("nenhum órfão foi apagado: %w", err)
	}
	return nil
}
