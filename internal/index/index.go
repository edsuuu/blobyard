// Package index guarda buckets e versões no bbolt.
package index

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"go.etcd.io/bbolt"
	bolterrors "go.etcd.io/bbolt/errors"
)

const (
	bucketsName = "b"
	keysName    = "k"
	stateName   = "s"
)

var (
	ErrInUse = errors.New("índice em uso por outro processo")
	// ErrUncertain é o commit que falhou sem dar para saber se a transação foi gravada.
	ErrUncertain = errors.New("o índice não confirmou a gravação; escrita suspensa até reiniciar")
	// ErrSuspended é toda escrita depois de um ErrUncertain.
	ErrSuspended = errors.New("escrita suspensa por erro no índice; reinicie o blobyard")

	ErrCorruptRecord  = errors.New("registro do índice corrompido")
	ErrNoSuchBucket   = errors.New("bucket não existe")
	ErrBucketExists   = errors.New("bucket já existe")
	ErrBucketNotEmpty = errors.New("bucket não está vazio")
	ErrNoSuchKey      = errors.New("chave não existe")
	ErrNoSuchVersion  = errors.New("versão não existe")
)

type Index struct {
	// Commit é o Batch do bbolt; os testes trocam para simular falha e queda.
	Commit func(change func(tx *bbolt.Tx) error) error

	db *bbolt.DB
	// committing é travado para leitura durante cada commit e para escrita por quem precisa de um
	// retrato sem commit pela metade.
	committing sync.RWMutex
	suspended  atomic.Bool
}

type Tx struct {
	bolt *bbolt.Tx
}

// Open espera no máximo um segundo pela trava do arquivo. O padrão do bbolt é esperar para sempre.
func Open(path string) (*Index, error) {
	db, err := bbolt.Open(path, 0o600, &bbolt.Options{Timeout: time.Second})
	if errors.Is(err, bolterrors.ErrTimeout) {
		return nil, ErrInUse
	}
	if err != nil {
		return nil, fmt.Errorf("abrir índice: %w", err)
	}
	// O padrão de 10 ms atrasaria toda escrita solitária mais do que o próprio fsync.
	db.MaxBatchDelay = time.Millisecond

	err = db.Update(func(tx *bbolt.Tx) error {
		for _, name := range []string{bucketsName, keysName, stateName} {
			if _, err := tx.CreateBucketIfNotExists([]byte(name)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, errors.Join(fmt.Errorf("preparar índice: %w", err), db.Close())
	}
	return &Index{db: db, Commit: db.Batch}, nil
}

func (i *Index) Close() error {
	return i.db.Close()
}

func (i *Index) View(read func(tx *Tx) error) error {
	return i.db.View(func(tx *bbolt.Tx) error { return read(&Tx{bolt: tx}) })
}

// DurableView é View sobre um retrato que está inteiro no disco. O bbolt grava a página meta e só
// depois sincroniza: durante um commit, e depois de um que falhou, View pode mostrar o que uma
// queda ainda desfaz. Quem apaga arquivo com base no que leu usa esta.
func (i *Index) DurableView(read func(tx *Tx) error) error {
	unlock := sync.OnceFunc(i.committing.Unlock)
	i.committing.Lock()
	defer unlock()
	if i.suspended.Load() {
		return ErrSuspended
	}
	return i.View(func(tx *Tx) error {
		unlock()
		return read(tx)
	})
}

// Batch divide o fsync com as escritas simultâneas. change pode rodar mais de uma vez e só vale
// a última: tem de recomeçar do zero a cada chamada. O erro de change volta como veio e quer dizer
// que nada foi gravado. Erro do próprio commit vira ErrUncertain, e nenhuma escrita passa depois dele.
func (i *Index) Batch(change func(tx *Tx) error) error {
	i.committing.RLock()
	defer i.committing.RUnlock()
	if i.suspended.Load() {
		return ErrSuspended
	}

	var refusal error
	err := i.Commit(func(tx *bbolt.Tx) error {
		refusal = change(&Tx{bolt: tx})
		return refusal
	})
	if refusal != nil {
		return refusal
	}
	if err != nil {
		i.suspended.Store(true)
		return fmt.Errorf("%w: %w", ErrUncertain, err)
	}
	return nil
}

func (i *Index) IsSuspended() bool {
	return i.suspended.Load()
}
