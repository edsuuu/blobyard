package crashfs

import (
	"errors"
	"io/fs"
	"syscall"
	"testing"

	"github.com/edsuuu/blobyard/internal/disk"
)

var _ disk.FS = (*FS)(nil)

func write(t *testing.T, files *FS, name, content string, isSynced bool) {
	t.Helper()
	file, err := files.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if !isSynced {
		return
	}
	if err := file.Sync(); err != nil {
		t.Fatal(err)
	}
}

// sizeOf devolve -1 para arquivo que não existe.
func sizeOf(files *FS, name string) int64 {
	info, err := files.Stat(name)
	if err != nil {
		return -1
	}
	return info.Size()
}

func TestRestartKeepsOnlyWhatTheVariantPromises(t *testing.T) {
	tests := []struct {
		variant Variant
		sizes   map[string]int64
	}{
		{variant: EntriesLost, sizes: map[string]int64{"d/durable": 3, "d/moved": -1, "d/original": 3, "d/removed": 3, "d/unsynced": -1, "d/hollow": 0, "lost/child": -1}},
		{variant: EntriesKept, sizes: map[string]int64{"d/durable": 3, "d/moved": 3, "d/original": -1, "d/removed": -1, "d/unsynced": 0, "d/hollow": 0, "lost/child": 3}},
	}
	for _, tt := range tests {
		t.Run(string(tt.variant), func(t *testing.T) {
			files := New()
			if err := errors.Join(files.Mkdir("d"), files.SyncDir(".")); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"d/durable", "d/original", "d/removed"} {
				write(t, files, name, "abc", true)
			}
			write(t, files, "d/hollow", "abc", false)
			if err := errors.Join(files.SyncDir("d"), files.Rename("d/original", "d/moved"), files.Remove("d/removed")); err != nil {
				t.Fatal(err)
			}
			write(t, files, "d/unsynced", "abc", false)
			if err := files.Mkdir("lost"); err != nil {
				t.Fatal(err)
			}
			write(t, files, "lost/child", "abc", true)
			if err := files.SyncDir("lost"); err != nil {
				t.Fatal(err)
			}

			files.Restart(tt.variant)
			for name, want := range tt.sizes {
				if got := sizeOf(files, name); got != want {
					t.Errorf("%s: size %d, want %d", name, got, want)
				}
			}
		})
	}
}

func TestNothingWorksBetweenTheCrashAndTheRestart(t *testing.T) {
	files := New()
	write(t, files, "x", "abc", true)
	opened, err := files.Open("x")
	if err != nil {
		t.Fatal(err)
	}

	files.CrashAt(2)
	if err := files.Mkdir("before"); err != nil {
		t.Fatal(err)
	}
	if err := files.Mkdir("during"); !errors.Is(err, ErrCrashed) || !files.Crashed() {
		t.Errorf("step 2: err = %v, crashed = %v", err, files.Crashed())
	}
	_, readErr := opened.ReadAt(make([]byte, 1), 0)
	_, statErr := files.Stat("x")
	for _, err := range []error{readErr, statErr, opened.Sync(), opened.Close(), files.Remove("x"), files.SyncDir("."), files.Step()} {
		if !errors.Is(err, ErrCrashed) {
			t.Errorf("err = %v, want ErrCrashed", err)
		}
	}

	files.Restart(EntriesKept)
	if sizeOf(files, "x") != 3 || sizeOf(files, "before") == -1 || sizeOf(files, "during") != -1 {
		t.Errorf("x = %d, before = %d, during = %d", sizeOf(files, "x"), sizeOf(files, "before"), sizeOf(files, "during"))
	}
}

func TestFullDisk(t *testing.T) {
	files := New()
	files.SetFree(5)
	write(t, files, "x", "abc", true)
	file, err := files.Create("y")
	if err != nil {
		t.Fatal(err)
	}
	if count, err := file.Write([]byte("abc")); count != 2 || !errors.Is(err, syscall.ENOSPC) {
		t.Errorf("Write() = %d, %v", count, err)
	}
	if err := errors.Join(files.Remove("x"), files.Remove("y")); err != nil {
		t.Fatal(err)
	}
	if free, err := files.Free(); free != 5 || err != nil {
		t.Errorf("Free() = %d, %v", free, err)
	}
	if _, err := files.Open("x"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Open() after Remove(): %v", err)
	}
}
