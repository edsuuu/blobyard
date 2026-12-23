package disk

import (
	"errors"
	"io/fs"
	"testing"
)

func TestOS(t *testing.T) {
	files := NewOS(t.TempDir())
	if free, err := files.Free(); err != nil || free == 0 {
		t.Errorf("Free() = %d, %v", free, err)
	}

	file, err := files.Create("x")
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(file.Sync(), file.Close(), files.SyncDir(".")); err != nil {
		t.Error(err)
	}
	if _, err := files.Create("x"); !errors.Is(err, fs.ErrExist) {
		t.Errorf("Create() over an existing file: %v", err)
	}
}
