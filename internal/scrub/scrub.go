// Package scrub confere em segundo plano o que está no disco.
package scrub

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/edsuuu/blobyard/internal/store"
)

const checkInterval = time.Minute

// Run bloqueia até ctx acabar. Uma volta que não chega ao fim só se repete depois de interval, para
// um erro permanente não reler o disco inteiro a cada minuto.
// Envio em partes parado há mais de uploadExpiry é abortado; 0 desliga só isso.
func Run(ctx context.Context, objects *store.Store, interval, uploadExpiry time.Duration) {
	ticker := time.NewTicker(checkInterval)
	defer ticker.Stop()
	var failed time.Time
	for {
		last, err := objects.LastScrub()
		if err != nil {
			slog.Error("data da última verificação ilegível; verificando de novo", "erro", err)
		}
		if isDue(last.Finished, interval) && isDue(failed, interval) {
			if err := verify(ctx, objects, uploadExpiry); err != nil && ctx.Err() == nil {
				failed = time.Now()
				slog.Error("verificação interrompida", "erro", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// isDue trata data no futuro como vencida: o relógio recuou e a espera não teria fim certo.
func isDue(last time.Time, interval time.Duration) bool {
	elapsed := time.Since(last)
	return elapsed < 0 || elapsed >= interval
}

// verify devolve o pânico como erro porque o bbolt entra em pânico com página estragada, e fora de um
// handler HTTP isso derrubaria o servidor a cada início.
func verify(ctx context.Context, objects *store.Store, uploadExpiry time.Duration) (err error) {
	defer func() {
		if cause := recover(); cause != nil {
			err = fmt.Errorf("pânico na verificação: %v", cause)
		}
	}()

	started := time.Now()
	var result store.Scrub
	unreadable, err := objects.EachVersion(func(object store.Object) error {
		result.Versions++
		err := verifyVersion(ctx, objects, object)
		switch {
		case err == nil, errors.Is(err, store.ErrChanged):
			return nil
		case errors.Is(err, store.ErrCorrupt):
			result.Corrupt++
			return nil
		case ctx.Err() != nil:
			return err
		}
		result.Unverified++
		slog.Warn("versão não verificada", "bucket", object.Bucket, "chave", object.Key, "erro", err)
		return nil
	})
	if err != nil {
		return err
	}
	result.Unverified += unreadable

	result.Orphans, err = objects.CollectOrphans()
	if err != nil {
		slog.Error("coleta de órfãos não terminou", "erro", err)
	}
	if uploadExpiry > 0 {
		result.Uploads, err = objects.AbortStaleUploads(time.Now().Add(-uploadExpiry))
		if err != nil {
			slog.Error("envios em partes parados não foram todos abortados", "erro", err)
		}
	}
	result.Finished = time.Now().UTC()
	if err := objects.SaveScrub(result); err != nil {
		return err
	}
	slog.Info(
		"verificação concluída",
		"versões", result.Versions,
		"corrompidas", result.Corrupt,
		"não verificadas", result.Unverified,
		"órfãos apagados", result.Orphans,
		"envios em partes abortados", result.Uploads,
		"duração", time.Since(started).String(),
	)
	return nil
}

// verifyVersion lê todos os blocos. Quem marca é o próprio leitor; aqui só sai a marca de uma versão
// que voltou a conferir inteira.
func verifyVersion(ctx context.Context, objects *store.Store, object store.Object) error {
	reader := objects.Read(object)
	defer reader.Close()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		_, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return objects.ClearCorrupt(object)
		}
		if err != nil {
			return err
		}
	}
}
