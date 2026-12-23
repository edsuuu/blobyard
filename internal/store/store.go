// Package store é o motor: cada operação combina segmentos no disco com uma transação no índice.
package store

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/edsuuu/blobyard/internal/blob"
	"github.com/edsuuu/blobyard/internal/disk"
	"github.com/edsuuu/blobyard/internal/index"
)

const (
	formatName = "FORMAT"
	indexName  = "index.db"
	format     = "blobyard 1\n"
)

var ErrInUse = errors.New("pasta de dados em uso por outro processo")

var (
	ErrNoSpace = errors.New("sem espaço em disco para o envio")
	// ErrChanged é a leitura que falhou porque a versão foi sobrescrita ou apagada no meio.
	ErrChanged = errors.New("a versão saiu do índice durante a leitura")

	ErrCorrupt        = blob.ErrCorrupt
	ErrSuspended      = index.ErrSuspended
	ErrNoSuchBucket   = index.ErrNoSuchBucket
	ErrBucketExists   = index.ErrBucketExists
	ErrBucketNotEmpty = index.ErrBucketNotEmpty
	ErrNoSuchKey      = index.ErrNoSuchKey
	ErrNoSuchVersion  = index.ErrNoSuchVersion
	ErrNoSuchUpload   = index.ErrNoSuchUpload
)

type (
	Bucket        = index.Bucket
	Version       = index.Version
	ListedVersion = index.ListedVersion
	Object        = index.Object
	Scrub         = index.Scrub
	Upload        = index.Upload
	Part          = index.Part
)

type Store struct {
	// Reserve é o espaço livre, em bytes, que tem de sobrar depois de cada envio. Só pode mudar
	// antes da primeira escrita.
	Reserve uint64

	files disk.FS
	index *index.Index
	// inflight guarda os segmentos já em seg/ que o índice ainda não confirmou.
	inflight sync.Map
}

// Open limpa o caminho antes de tudo: com barra no fim, filepath.Dir devolve a própria pasta, e a
// pasta-mãe ficaria sem sincronizar.
func Open(folder string) (*Store, error) {
	folder = filepath.Clean(folder)
	if err := createFolder(folder); err != nil {
		return nil, fmt.Errorf("criar pasta de dados: %w", err)
	}
	return open(disk.NewOS(folder), folder)
}

// createFolder sincroniza a pasta-mãe de cada pasta criada: sem isso a pasta de dados inteira
// poderia sumir em uma queda. Vale também para a que já existe, que o operador ou um processo morto
// pode ter criado sem sincronizar; aí a falha só avisa, porque quem não pode ler a mãe continua
// podendo usar a pasta.
func createFolder(path string) error {
	err := os.Mkdir(path, 0o700)
	parent := filepath.Dir(path)
	if errors.Is(err, fs.ErrExist) {
		if err := disk.NewOS(parent).SyncDir("."); err != nil {
			slog.Warn("a pasta que contém a pasta de dados não foi sincronizada", "erro", err)
		}
		return nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		if err := createFolder(parent); err != nil {
			return err
		}
		err = os.Mkdir(path, 0o700)
	}
	if err != nil {
		return err
	}
	return disk.NewOS(parent).SyncDir(".")
}

// open recebe os arquivos à parte para os testes trocarem o disco; o índice é sempre real.
func open(files disk.FS, folder string) (*Store, error) {
	fresh, err := inspect(files)
	if err != nil {
		return nil, err
	}
	if fresh {
		if err := createLayout(files); err != nil {
			return nil, fmt.Errorf("inicializar pasta de dados: %w", err)
		}
	}

	opened, err := index.Open(filepath.Join(folder, indexName))
	if errors.Is(err, index.ErrInUse) {
		return nil, ErrInUse
	}
	if err != nil {
		return nil, err
	}

	finish := repairLayout
	if fresh {
		finish = writeFormat
	}
	if err := finish(files); err != nil {
		return nil, errors.Join(err, opened.Close())
	}
	return &Store{files: files, index: opened}, nil
}

func (s *Store) Close() error {
	return s.index.Close()
}

// Index é para quem guarda os próprios registros ao lado dos objetos, como as chaves de acesso.
func (s *Store) Index() *index.Index {
	return s.index
}

// inspect diz se a pasta está pronta para inicializar. Só lê: pasta de outra coisa e pasta de
// dados incompleta são recusadas sem nenhuma alteração.
func inspect(files disk.FS) (fresh bool, err error) {
	entries, err := files.ReadDir(".")
	if err != nil {
		return false, fmt.Errorf("ler pasta de dados: %w", err)
	}
	names := []string{}
	for _, entry := range entries {
		if entry.Name() != "lost+found" && entry.Name() != ".DS_Store" {
			names = append(names, entry.Name())
		}
	}
	if len(names) == 0 {
		return true, nil
	}
	if !slices.Contains(names, formatName) {
		return false, foreignFolderError(names)
	}

	found, err := readFormat(files)
	if err != nil {
		return false, fmt.Errorf("ler %s: %w", formatName, err)
	}
	if found != format {
		return false, fmt.Errorf("%s traz %q e este blobyard só abre %q", formatName, found, format)
	}
	// Vazio conta como ausente: o bbolt criaria um índice novo sobre os dados existentes.
	info, err := files.Stat(indexName)
	if errors.Is(err, fs.ErrNotExist) || err == nil && info.Size() == 0 {
		return false, fmt.Errorf("a pasta tem dados, mas %s sumiu ou está vazio; restaure %s e seg/ do mesmo backup", indexName, indexName)
	}
	if err != nil {
		return false, fmt.Errorf("ler %s: %w", indexName, err)
	}
	return false, nil
}

func foreignFolderError(names []string) error {
	shown := names[:min(len(names), 5)]
	return fmt.Errorf(
		"a pasta não está vazia e não tem %s; nada foi alterado. Conteúdo: %s (%d no total). "+
			"Use uma pasta nova ou vazia. Se foi a primeira inicialização que parou no meio, apague a pasta e rode de novo",
		formatName, strings.Join(shown, ", "), len(names),
	)
}

func readFormat(files disk.FS) (string, error) {
	file, err := files.Open(formatName)
	if err != nil {
		return "", err
	}
	defer file.Close()

	content := make([]byte, 64)
	count, err := file.ReadAt(content, 0)
	if count == 0 && err != nil {
		return "", err
	}
	return string(content[:count]), nil
}

func createLayout(files disk.FS) error {
	names := []string{"tmp", "seg"}
	for shard := range 256 {
		names = append(names, fmt.Sprintf("seg/%02x", shard))
	}
	for _, name := range names {
		if err := files.Mkdir(name); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	return errors.Join(files.SyncDir("seg"), files.SyncDir("."))
}

// writeFormat é o último passo da inicialização. FORMAT só aparece depois de index.db e das
// pastas já estarem duráveis.
func writeFormat(files disk.FS) error {
	if err := files.SyncDir("."); err != nil {
		return fmt.Errorf("sincronizar pasta de dados: %w", err)
	}
	temporary := "tmp/" + formatName
	file, err := files.Create(temporary)
	if err != nil {
		return fmt.Errorf("criar %s: %w", formatName, err)
	}
	_, writeErr := file.Write([]byte(format))
	if err := errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
		return fmt.Errorf("gravar %s: %w", formatName, err)
	}
	if err := files.Rename(temporary, formatName); err != nil {
		return fmt.Errorf("publicar %s: %w", formatName, err)
	}
	if err := files.SyncDir("."); err != nil {
		return fmt.Errorf("sincronizar pasta de dados: %w", err)
	}
	return nil
}

// repairLayout só roda com a trava do índice na mão: antes dela, tmp/ pode ser de outro processo
// em andamento. Backup que pula pasta vazia volta sem tmp/ e sem parte de seg/.
func repairLayout(files disk.FS) error {
	if err := createLayout(files); err != nil {
		return fmt.Errorf("recriar pastas que faltam: %w", err)
	}
	entries, err := files.ReadDir("tmp")
	if err != nil {
		return fmt.Errorf("ler tmp: %w", err)
	}
	for _, entry := range entries {
		if err := files.Remove("tmp/" + entry.Name()); err != nil {
			return fmt.Errorf("limpar tmp: %w", err)
		}
	}
	return nil
}

// removeSegments não devolve erro: o índice já não aponta para eles e o que ficar é órfão.
func (s *Store) removeSegments(segments []index.Segment) {
	for _, segment := range segments {
		if err := blob.Remove(s.files, segment.ID); err != nil {
			slog.Warn("segmento sem uso ficou no disco", "segmento", segment.ID, "erro", err)
		}
	}
}
