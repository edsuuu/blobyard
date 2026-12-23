package store

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func openStore(t *testing.T, folder string) *Store {
	t.Helper()
	opened, err := Open(folder)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { opened.Close() })
	return opened
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func snapshot(t *testing.T, folder string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			files[path] = "folder"
			return err
		}
		raw, err := os.ReadFile(path)
		files[path] = string(raw)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestOpenInitializes(t *testing.T) {
	tests := []struct {
		name    string
		suffix  string
		prepare func(t *testing.T, folder string)
	}{
		{name: "missing folder", prepare: func(*testing.T, string) {}},
		{name: "missing folder with trailing slash", suffix: "/", prepare: func(*testing.T, string) {}},
		{name: "empty folder", prepare: func(t *testing.T, folder string) {
			if err := os.MkdirAll(folder, 0o700); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "only system leftovers", prepare: func(t *testing.T, folder string) {
			writeFile(t, filepath.Join(folder, "lost+found", "x"), "x")
			writeFile(t, filepath.Join(folder, ".DS_Store"), "x")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			folder := filepath.Join(t.TempDir(), "um", "dois") + tt.suffix
			tt.prepare(t, folder)
			if err := openStore(t, folder).Close(); err != nil {
				t.Fatal(err)
			}

			format, err := os.ReadFile(filepath.Join(folder, "FORMAT"))
			if err != nil || string(format) != "blobyard 1\n" {
				t.Errorf("FORMAT = %q, %v", format, err)
			}
			info, err := os.Stat(folder)
			if err != nil || info.Mode().Perm() != 0o700 {
				t.Errorf("folder mode = %v, %v", info.Mode(), err)
			}
			shards, err := os.ReadDir(filepath.Join(folder, "seg"))
			if err != nil || len(shards) != 256 {
				t.Errorf("%d folders in seg, %v", len(shards), err)
			}
			openStore(t, folder)
		})
	}
}

func TestOpenRefusesWithoutTouchingAnything(t *testing.T) {
	initialized := func(t *testing.T, folder string) {
		if err := openStore(t, folder).Close(); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(folder, "seg", "ab", "abcd"), "data")
		writeFile(t, filepath.Join(folder, "tmp", "x"), "in progress")
	}
	tests := []struct {
		name    string
		prepare func(t *testing.T, folder string)
		message string
	}{
		{name: "folder of something else", message: "notas.txt", prepare: func(t *testing.T, folder string) {
			writeFile(t, filepath.Join(folder, "tmp", "x"), "mine")
			writeFile(t, filepath.Join(folder, "notas.txt"), "mine too")
		}},
		{name: "index is gone", message: "index.db", prepare: func(t *testing.T, folder string) {
			initialized(t, folder)
			if err := os.Remove(filepath.Join(folder, "index.db")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "index was emptied", message: "index.db", prepare: func(t *testing.T, folder string) {
			initialized(t, folder)
			if err := os.Truncate(filepath.Join(folder, "index.db"), 0); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "future format", message: "FORMAT", prepare: func(t *testing.T, folder string) {
			initialized(t, folder)
			writeFile(t, filepath.Join(folder, "FORMAT"), "blobyard 2\n")
		}},
		{name: "format is gone", message: "index.db", prepare: func(t *testing.T, folder string) {
			initialized(t, folder)
			if err := os.Remove(filepath.Join(folder, "FORMAT")); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			folder := t.TempDir()
			tt.prepare(t, folder)
			before := snapshot(t, folder)

			opened, err := Open(folder)
			if err == nil {
				opened.Close()
				t.Fatal("Open() accepted the folder")
			}
			if !strings.Contains(err.Error(), tt.message) {
				t.Errorf("error %q does not mention %q", err, tt.message)
			}
			if !maps.Equal(before, snapshot(t, folder)) {
				t.Error("the folder changed")
			}
		})
	}
}

func TestOpenCleansTemporaryFilesOnlyWithTheLock(t *testing.T) {
	folder := t.TempDir()
	first := openStore(t, folder)
	leftover := filepath.Join(folder, "tmp", "x")
	writeFile(t, leftover, "in progress")

	if _, err := Open(folder); !errors.Is(err, ErrInUse) {
		t.Errorf("second Open() = %v, want ErrInUse", err)
	}
	if _, err := os.Stat(leftover); err != nil {
		t.Errorf("the second process touched tmp: %v", err)
	}

	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	openStore(t, folder)
	if _, err := os.Stat(leftover); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("leftover still there: %v", err)
	}
}

func TestOpenAcceptsBackupWithoutTheEmptyFolders(t *testing.T) {
	opened, folder := openWithBucket(t)
	kept := put(t, opened, "k", []byte("x")).Segments[0].ID[:2]
	if err := opened.Close(); err != nil {
		t.Fatal(err)
	}
	shards, err := os.ReadDir(filepath.Join(folder, "seg"))
	if err != nil {
		t.Fatal(err)
	}
	for _, shard := range shards {
		if shard.Name() == kept {
			continue
		}
		if err := os.Remove(filepath.Join(folder, "seg", shard.Name())); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(filepath.Join(folder, "tmp")); err != nil {
		t.Fatal(err)
	}

	opened = openStore(t, folder)
	for number := range 20 {
		put(t, opened, fmt.Sprint(number), []byte("x"))
	}
	if got, err := get(opened, "k"); err != nil || string(got) != "x" {
		t.Errorf("k = %q, %v", got, err)
	}
}
