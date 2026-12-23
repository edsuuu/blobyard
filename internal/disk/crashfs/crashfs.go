// Package crashfs é um disco em memória que cai no passo escolhido. Só os testes usam.
package crashfs

import (
	"bytes"
	"errors"
	"io/fs"
	"path"
	"sync"
	"syscall"
	"testing/fstest"
	"time"

	"github.com/edsuuu/blobyard/internal/disk"
)

var ErrCrashed = errors.New("o disco caiu")

// Variant diz o que a queda faz com os nomes criados, trocados e apagados depois do último SyncDir
// da pasta. Em disco real acontecem os dois. O conteúdo sem Sync se perde sempre.
type Variant string

const (
	EntriesLost Variant = "nomes não sincronizados perdidos"
	EntriesKept Variant = "nomes não sincronizados persistidos"
)

type FS struct {
	mutex   sync.Mutex
	current fstest.MapFS
	durable fstest.MapFS
	synced  map[*fstest.MapFile][]byte
	free    uint64
	steps   int
	crashAt int
	crashed bool
}

func New() *FS {
	return &FS{
		current: fstest.MapFS{},
		durable: fstest.MapFS{},
		synced:  map[*fstest.MapFile][]byte{},
		free:    1 << 40,
	}
}

// CrashAt derruba o disco no lugar do passo indicado, contado a partir de agora desde 1. Zero desliga.
func (f *FS) CrashAt(step int) {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	f.steps, f.crashAt = 0, step
}

// Step conta um passo que não é de arquivo, como o commit do índice.
func (f *FS) Step() error {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	return f.step()
}

func (f *FS) step() error {
	f.steps++
	if f.steps == f.crashAt {
		f.crashed = true
	}
	return f.check()
}

func (f *FS) check() error {
	if f.crashed {
		return ErrCrashed
	}
	return nil
}

func (f *FS) Crashed() bool {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	return f.crashed
}

// Restart devolve o disco com o que sobrou da queda. Sem queda antes, derruba agora.
func (f *FS) Restart(variant Variant) {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	names := f.durable
	if variant == EntriesKept {
		names = f.current
	}

	f.current, f.durable = fstest.MapFS{}, fstest.MapFS{}
	synced := map[*fstest.MapFile][]byte{}
	for name, entry := range names {
		if !hasParents(names, name) {
			continue
		}
		survivor := &fstest.MapFile{Data: bytes.Clone(f.synced[entry]), Mode: entry.Mode, ModTime: entry.ModTime}
		f.current[name], f.durable[name] = survivor, survivor
		synced[survivor] = bytes.Clone(survivor.Data)
	}
	f.synced = synced
	f.steps, f.crashAt, f.crashed = 0, 0, false
}

func hasParents(names fstest.MapFS, name string) bool {
	for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
		if names[parent] == nil {
			return false
		}
	}
	return true
}

// SetFree escolhe o espaço livre. Cada escrita desconta dele e falha com ENOSPC quando não cabe.
func (f *FS) SetFree(free uint64) {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	f.free = free
}

func (f *FS) Free() (uint64, error) {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	return f.free, f.check()
}

func (f *FS) Create(name string) (disk.File, error) {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	entry := &fstest.MapFile{Mode: 0o600, ModTime: time.Now()}
	if err := f.add("create", name, entry); err != nil {
		return nil, err
	}
	return &file{files: f, name: name, entry: entry}, nil
}

func (f *FS) Mkdir(name string) error {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	return f.add("mkdir", name, &fstest.MapFile{Mode: 0o700 | fs.ModeDir, ModTime: time.Now()})
}

func (f *FS) add(operation, name string, entry *fstest.MapFile) error {
	if err := f.step(); err != nil {
		return err
	}
	if f.current[name] != nil {
		return &fs.PathError{Op: operation, Path: name, Err: fs.ErrExist}
	}
	if !hasParents(f.current, name) {
		return &fs.PathError{Op: operation, Path: name, Err: fs.ErrNotExist}
	}
	f.current[name] = entry
	return nil
}

func (f *FS) Open(name string) (disk.File, error) {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	entry, err := f.find("open", name)
	if err != nil {
		return nil, err
	}
	return &file{files: f, name: name, entry: entry}, nil
}

func (f *FS) find(operation, name string) (*fstest.MapFile, error) {
	if err := f.check(); err != nil {
		return nil, err
	}
	entry := f.current[name]
	if entry == nil {
		return nil, &fs.PathError{Op: operation, Path: name, Err: fs.ErrNotExist}
	}
	return entry, nil
}

func (f *FS) Rename(oldName, newName string) error {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	if err := f.step(); err != nil {
		return err
	}
	entry, err := f.find("rename", oldName)
	if err != nil {
		return err
	}
	if !hasParents(f.current, newName) {
		return &fs.PathError{Op: "rename", Path: newName, Err: fs.ErrNotExist}
	}
	delete(f.current, oldName)
	f.current[newName] = entry
	return nil
}

func (f *FS) Remove(name string) error {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	if err := f.step(); err != nil {
		return err
	}
	entry, err := f.find("remove", name)
	if err != nil {
		return err
	}
	delete(f.current, name)
	f.free += uint64(len(entry.Data))
	return nil
}

func (f *FS) ReadDir(name string) ([]fs.DirEntry, error) {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	if err := f.check(); err != nil {
		return nil, err
	}
	return f.current.ReadDir(name)
}

func (f *FS) Stat(name string) (fs.FileInfo, error) {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	if err := f.check(); err != nil {
		return nil, err
	}
	return f.current.Stat(name)
}

func (f *FS) SyncDir(name string) error {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	if err := f.step(); err != nil {
		return err
	}
	for child := range f.durable {
		if path.Dir(child) == name {
			delete(f.durable, child)
		}
	}
	for child, entry := range f.current {
		if path.Dir(child) == name {
			f.durable[child] = entry
		}
	}
	return nil
}

type file struct {
	files *FS
	name  string
	entry *fstest.MapFile
}

func (f *file) Write(content []byte) (int, error) {
	f.files.mutex.Lock()
	defer f.files.mutex.Unlock()
	if err := f.files.step(); err != nil {
		return 0, err
	}
	fitting := min(uint64(len(content)), f.files.free)
	f.entry.Data = append(f.entry.Data, content[:fitting]...)
	f.entry.ModTime = time.Now()
	f.files.free -= fitting
	if fitting < uint64(len(content)) {
		return int(fitting), &fs.PathError{Op: "write", Path: f.name, Err: syscall.ENOSPC}
	}
	return len(content), nil
}

func (f *file) ReadAt(buffer []byte, offset int64) (int, error) {
	f.files.mutex.Lock()
	defer f.files.mutex.Unlock()
	if err := f.files.check(); err != nil {
		return 0, err
	}
	return bytes.NewReader(f.entry.Data).ReadAt(buffer, offset)
}

func (f *file) Stat() (fs.FileInfo, error) {
	f.files.mutex.Lock()
	defer f.files.mutex.Unlock()
	if err := f.files.check(); err != nil {
		return nil, err
	}
	return fstest.MapFS{f.name: f.entry}.Stat(f.name)
}

func (f *file) Sync() error {
	f.files.mutex.Lock()
	defer f.files.mutex.Unlock()
	if err := f.files.step(); err != nil {
		return err
	}
	f.files.synced[f.entry] = bytes.Clone(f.entry.Data)
	return nil
}

func (f *file) Close() error {
	f.files.mutex.Lock()
	defer f.files.mutex.Unlock()
	return f.files.check()
}
