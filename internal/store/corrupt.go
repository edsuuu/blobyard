package store

import (
	"log/slog"

	"github.com/edsuuu/blobyard/internal/index"
)

// MarkCorrupt marca a versão danificada. exists é falso se ela já saiu do índice: a leitura
// falhou por causa de uma sobrescrita ou de um DELETE, e não há dano.
func (s *Store) MarkCorrupt(object Object) (exists bool, err error) {
	return s.setCorrupt(object, true)
}

// ClearCorrupt só cabe a quem leu a versão inteira. Uma leitura com Range não prova nada sobre o resto.
func (s *Store) ClearCorrupt(object Object) error {
	_, err := s.setCorrupt(object, false)
	return err
}

// setCorrupt confere antes em uma transação de leitura: ler de novo um objeto já marcado não
// custa um commit.
func (s *Store) setCorrupt(object Object, isCorrupt bool) (exists bool, err error) {
	var current Version
	err = s.index.View(func(tx *index.Tx) (err error) {
		current, exists, err = tx.Current(object)
		return err
	})
	if err != nil || !exists || current.Corrupt == isCorrupt {
		return exists, err
	}

	err = s.index.Batch(func(tx *index.Tx) (err error) {
		exists, err = tx.SetCorrupt(object, isCorrupt)
		return err
	})
	if err != nil || !exists {
		return exists, err
	}
	if isCorrupt {
		slog.Error("versão marcada como corrompida", "bucket", object.Bucket, "chave", object.Key, "versão", object.Version.ID)
		return true, nil
	}
	slog.Info("versão voltou a conferir; marca retirada", "bucket", object.Bucket, "chave", object.Key, "versão", object.Version.ID)
	return true, nil
}
