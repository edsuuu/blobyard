package store

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/edsuuu/blobyard/internal/blob"
	"github.com/edsuuu/blobyard/internal/disk"
	"github.com/edsuuu/blobyard/internal/disk/crashfs"
	"github.com/edsuuu/blobyard/internal/index"
	"go.etcd.io/bbolt"
)

// crashScenario é uma operação interrompida. before é o que estava confirmado antes dela e after, o
// que tem de valer depois que ela devolve nil.
type crashScenario struct {
	name   string
	before map[string][]byte
	after  map[string][]byte
	run    func(opened *Store) error
	// prepare roda depois de gravar before e antes da queda; o que ela confirma também não se perde.
	prepare func(t *testing.T, opened *Store)
	// wrap troca o disco que o motor enxerga, para simular um motor com defeito.
	wrap func(files *crashfs.FS) disk.FS
}

// openCrashing usa disco simulado para os segmentos e bbolt real para o índice. A durabilidade do
// bbolt não é posta à prova aqui: o commit conta como dois passos, um antes e um depois. O de antes fica
// dentro da transação, para uma queda no meio dela não ser gravada.
func openCrashing(t *testing.T, files *crashfs.FS, seen disk.FS, folder string) *Store {
	t.Helper()
	opened, err := open(seen, folder)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { opened.Close() })
	commit := opened.index.Commit
	opened.index.Commit = func(change func(tx *bbolt.Tx) error) error {
		err := commit(func(tx *bbolt.Tx) error {
			if err := change(tx); err != nil {
				return err
			}
			return files.Step()
		})
		if err != nil {
			return err
		}
		return files.Step()
	}
	return opened
}

// crashEverywhere repete o cenário com uma queda em cada passo e devolve o que cada uma quebrou. A
// última volta não derruba nada durante a operação: a queda vem logo depois da confirmação.
func crashEverywhere(t *testing.T, scenario crashScenario, variant crashfs.Variant) (violations []string) {
	t.Helper()
	for step := 1; ; step++ {
		files := crashfs.New()
		var seen disk.FS = files
		if scenario.wrap != nil {
			seen = scenario.wrap(files)
		}
		folder := t.TempDir()
		opened := openCrashing(t, files, seen, folder)
		if err := opened.CreateBucket("bucket"); err != nil {
			t.Fatal(err)
		}
		// O motor confere se index.db existe na mesma pasta; no disco simulado basta um arquivo.
		placeIndex(t, files)
		for key, content := range scenario.before {
			put(t, opened, key, content)
		}
		if scenario.prepare != nil {
			scenario.prepare(t, opened)
		}

		files.CrashAt(step)
		err := scenario.run(opened)
		isInterrupted := files.Crashed()
		if err != nil && !isInterrupted {
			t.Fatal(err)
		}
		if err := opened.Close(); err != nil {
			t.Fatal(err)
		}
		files.Restart(variant)

		allowed := []map[string][]byte{scenario.after}
		if err != nil {
			allowed = append(allowed, scenario.before)
		}
		reopened := openCrashing(t, files, files, folder)
		violation := checkAfterCrash(reopened, allowed)
		if violation == nil && err != nil {
			violation = checkRetry(reopened, scenario)
		}
		if violation != nil {
			violations = append(violations, fmt.Sprintf("queda no passo %d, confirmada=%v: %v", step, err == nil, violation))
		}
		if !isInterrupted {
			return violations
		}
	}
}

func placeIndex(t *testing.T, files *crashfs.FS) {
	t.Helper()
	file, err := files.Create(indexName)
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.Write([]byte("x"))
	if err := errors.Join(err, file.Sync(), files.SyncDir(".")); err != nil {
		t.Fatal(err)
	}
}

// checkRetry repete a operação que não foi confirmada: se ela não valeu, tudo o que ela precisa tem de
// estar lá.
func checkRetry(opened *Store, scenario crashScenario) error {
	if checkAfterCrash(opened, []map[string][]byte{scenario.after}) == nil {
		return nil
	}
	if err := scenario.run(opened); err != nil {
		return fmt.Errorf("ao repetir a operação: %w", err)
	}
	return checkAfterCrash(opened, []map[string][]byte{scenario.after})
}

// checkAfterCrash lê tudo, coleta os órfãos como se um dia tivesse passado e lê tudo de novo.
func checkAfterCrash(opened *Store, allowed []map[string][]byte) error {
	for _, moment := range []string{"ao reabrir", "depois da coleta"} {
		found := map[string][]byte{}
		unreadable, err := opened.EachVersion(func(object Object) error {
			content, err := get(opened, object.Key)
			if err != nil {
				return fmt.Errorf("chave %s listada e ilegível: %w", object.Key, err)
			}
			found[object.Key] = content
			return nil
		})
		if err != nil || unreadable != 0 {
			return fmt.Errorf("%s: %d registros ilegíveis, %v", moment, unreadable, err)
		}
		isAllowed := false
		for _, state := range allowed {
			isAllowed = isAllowed || maps.EqualFunc(found, state, bytes.Equal)
		}
		if !isAllowed {
			return fmt.Errorf("%s: as chaves não têm o conteúdo de antes nem o de depois", moment)
		}

		future := time.Now().Add(time.Hour)
		if _, err := opened.collectOrphans(future); err != nil {
			return err
		}
		left, err := blob.Before(opened.files, future)
		if err != nil {
			return err
		}
		// As partes de um envio em andamento também são dados confirmados.
		referenced := []string{}
		if err := opened.index.View(func(tx *index.Tx) error {
			return tx.References(func(id string) { referenced = append(referenced, id) })
		}); err != nil {
			return err
		}
		slices.Sort(left)
		slices.Sort(referenced)
		if !slices.Equal(left, referenced) {
			return fmt.Errorf("%s: segmentos no disco %q e no índice %q", moment, left, referenced)
		}
	}
	leftovers, err := opened.files.ReadDir("tmp")
	if err != nil || len(leftovers) != 0 {
		return fmt.Errorf("%d arquivos em tmp, %v", len(leftovers), err)
	}
	return nil
}

func putRun(key string, content []byte) func(opened *Store) error {
	return func(opened *Store) error {
		_, err := opened.Put("bucket", key, Version{}, bytes.NewReader(content), noChecks)
		return err
	}
}

// multipartScenarios concluem sobre um objeto que já existe, com uma parte que fica de fora: é o caso em
// que há segmento antigo e segmento sem uso para apagar.
func multipartScenarios(t *testing.T, bystander, old []byte) []crashScenario {
	big, last := bytes.Repeat([]byte("parte"), minPartSize/5), []byte("fim")
	before := map[string][]byte{"b": bystander, "k": old}
	var uploadID string
	var wanted Completion
	prepare := func(t *testing.T, opened *Store) {
		uploadID = createUpload(t, opened, "k", "").ID
		wanted = Completion{Parts: []CompletedPart{
			completed(putPart(t, opened, "k", uploadID, 1, big)),
			completed(putPart(t, opened, "k", uploadID, 3, last)),
		}}
		putPart(t, opened, "k", uploadID, 2, []byte("fora"))
	}
	return []crashScenario{
		{
			name:    "complete",
			before:  before,
			after:   map[string][]byte{"b": bystander, "k": slices.Concat(big, last)},
			prepare: prepare,
			run: func(opened *Store) error {
				_, err := opened.CompleteUpload("bucket", "k", uploadID, wanted)
				return err
			},
		},
		{
			name:    "part sent again",
			before:  before,
			after:   before,
			prepare: prepare,
			run: func(opened *Store) error {
				_, err := opened.PutPart("bucket", "k", uploadID, 1, 0, bytes.NewReader(old), noChecks)
				return err
			},
		},
	}
}

func TestCrashAtEveryStep(t *testing.T) {
	old, bystander := bytes.Repeat([]byte("velho"), 100), []byte("vizinho")
	fresh := bytes.Repeat([]byte("novo"), blob.BlockSize/2+9)
	scenarios := []crashScenario{
		{
			name:   "put",
			before: map[string][]byte{"b": bystander},
			after:  map[string][]byte{"b": bystander, "k": fresh},
			run:    putRun("k", fresh),
		},
		{
			name:   "put of an empty object",
			before: map[string][]byte{},
			after:  map[string][]byte{"k": {}},
			run:    putRun("k", nil),
		},
		{
			name:   "overwrite",
			before: map[string][]byte{"b": bystander, "k": old},
			after:  map[string][]byte{"b": bystander, "k": fresh},
			run:    putRun("k", fresh),
		},
		{
			name:   "delete",
			before: map[string][]byte{"b": bystander, "k": old},
			after:  map[string][]byte{"b": bystander},
			run:    func(opened *Store) error { return remove(opened, "k") },
		},
	}
	scenarios = append(scenarios, multipartScenarios(t, bystander, old)...)
	for _, scenario := range scenarios {
		for _, variant := range []crashfs.Variant{crashfs.EntriesLost, crashfs.EntriesKept} {
			t.Run(scenario.name+"/"+string(variant), func(t *testing.T) {
				for _, violation := range crashEverywhere(t, scenario, variant) {
					t.Error(violation)
				}
			})
		}
	}
}

type withoutDirSync struct{ *crashfs.FS }

func (withoutDirSync) SyncDir(string) error { return nil }

type withoutFileSync struct{ *crashfs.FS }

func (w withoutFileSync) Create(name string) (disk.File, error) {
	file, err := w.FS.Create(name)
	if err != nil || name == "tmp/"+formatName {
		return file, err
	}
	return unsyncedFile{File: file}, nil
}

type unsyncedFile struct{ disk.File }

func (unsyncedFile) Sync() error { return nil }

// TestCrashCheckerCatchesBrokenOrders põe à prova o próprio conferidor: cada motor com defeito tem de
// ser reprovado na variante que mostra o defeito dele. Apagar antes do commit só aparece com os
// nomes persistidos; deixar de sincronizar a pasta, só com os nomes perdidos.
func TestCrashCheckerCatchesBrokenOrders(t *testing.T) {
	old, fresh := []byte("velho"), []byte("novo")
	overwrite := crashScenario{
		before: map[string][]byte{"k": old},
		after:  map[string][]byte{"k": fresh},
		run:    putRun("k", fresh),
	}
	unlinkFirst := crashScenario{
		before: map[string][]byte{"k": old},
		after:  map[string][]byte{},
		run: func(opened *Store) error {
			version, err := opened.Head("bucket", "k", "")
			if err != nil {
				return err
			}
			opened.removeSegments(version.Segments)
			return opened.index.Batch(func(tx *index.Tx) error {
				_, err := removeVersion(tx, "bucket", "k", nullVersion)
				return err
			})
		},
	}
	noDirSync, noFileSync := overwrite, overwrite
	noDirSync.wrap = func(files *crashfs.FS) disk.FS { return withoutDirSync{FS: files} }
	noFileSync.wrap = func(files *crashfs.FS) disk.FS { return withoutFileSync{FS: files} }

	tests := []struct {
		name     string
		scenario crashScenario
		caughtBy map[crashfs.Variant]bool
	}{
		{name: "unlink before commit", scenario: unlinkFirst, caughtBy: map[crashfs.Variant]bool{crashfs.EntriesKept: true}},
		{name: "folder never synced", scenario: noDirSync, caughtBy: map[crashfs.Variant]bool{crashfs.EntriesLost: true}},
		{name: "file never synced", scenario: noFileSync, caughtBy: map[crashfs.Variant]bool{crashfs.EntriesLost: true, crashfs.EntriesKept: true}},
	}
	for _, tt := range tests {
		for _, variant := range []crashfs.Variant{crashfs.EntriesLost, crashfs.EntriesKept} {
			t.Run(tt.name+"/"+string(variant), func(t *testing.T) {
				violations := crashEverywhere(t, tt.scenario, variant)
				if (len(violations) > 0) != tt.caughtBy[variant] {
					t.Errorf("violations = %q, want caught = %v", violations, tt.caughtBy[variant])
				}
			})
		}
	}
}
