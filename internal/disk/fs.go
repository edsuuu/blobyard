// Package disk é a costura entre o motor e o sistema de arquivos.
package disk

import (
	"io"
	"io/fs"
)

// FS usa caminhos relativos à pasta de dados, separados por barra.
type FS interface {
	// Create falha se o arquivo já existir.
	Create(name string) (File, error)
	Open(name string) (File, error)
	Rename(oldName, newName string) error
	Remove(name string) error
	Mkdir(name string) error
	ReadDir(name string) ([]fs.DirEntry, error)
	Stat(name string) (fs.FileInfo, error)
	// SyncDir torna duráveis as entradas criadas, renomeadas e removidas da pasta.
	SyncDir(name string) error
	// Free devolve os bytes livres para usuário comum.
	Free() (uint64, error)
}

type File interface {
	io.Writer
	io.ReaderAt
	io.Closer
	Stat() (fs.FileInfo, error)
	Sync() error
}
