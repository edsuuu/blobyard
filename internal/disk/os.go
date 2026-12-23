package disk

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// OS grava no disco de verdade, com arquivos 0600 e pastas 0700.
type OS struct {
	root string
}

func NewOS(root string) OS {
	return OS{root: root}
}

func (o OS) path(name string) string {
	return filepath.Join(o.root, filepath.FromSlash(name))
}

func (o OS) Create(name string) (File, error) {
	file, err := os.OpenFile(o.path(name), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	return file, nil
}

func (o OS) Open(name string) (File, error) {
	file, err := os.Open(o.path(name))
	if err != nil {
		return nil, err
	}
	return file, nil
}

func (o OS) Rename(oldName, newName string) error {
	return os.Rename(o.path(oldName), o.path(newName))
}

func (o OS) Remove(name string) error {
	return os.Remove(o.path(name))
}

func (o OS) Mkdir(name string) error {
	return os.Mkdir(o.path(name), 0o700)
}

func (o OS) ReadDir(name string) ([]fs.DirEntry, error) {
	return os.ReadDir(o.path(name))
}

func (o OS) Stat(name string) (fs.FileInfo, error) {
	return os.Stat(o.path(name))
}

func (o OS) SyncDir(name string) error {
	directory, err := os.Open(o.path(name))
	if err != nil {
		return err
	}
	return errors.Join(directory.Sync(), directory.Close())
}

func (o OS) Free() (uint64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(o.root, &stat); err != nil {
		return 0, fmt.Errorf("ler espaço livre: %w", err)
	}
	return uint64(stat.Bavail) * uint64(stat.Bsize), nil
}
