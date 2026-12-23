package store

import "github.com/edsuuu/blobyard/internal/index"

// ErrUncertain é o commit que falhou sem dar para saber se gravou; dali em diante não se escreve.
var ErrUncertain = index.ErrUncertain

// Corrupted lista as versões que uma leitura ou a verificação marcou.
func (s *Store) Corrupted() ([]Object, error) {
	var marked []Object
	err := s.index.View(func(tx *index.Tx) (err error) {
		marked, err = tx.Corrupted()
		return err
	})
	return marked, err
}

func (s *Store) WritesSuspended() bool {
	return s.index.IsSuspended()
}
