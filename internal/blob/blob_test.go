package blob

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edsuuu/blobyard/internal/disk"
)

func newFolder(t *testing.T) (disk.FS, string) {
	t.Helper()
	folder := t.TempDir()
	for _, name := range []string{"tmp", "seg"} {
		if err := os.Mkdir(filepath.Join(folder, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return disk.NewOS(folder), folder
}

func publish(t *testing.T, files disk.FS, folder string, content []byte) *Pending {
	t.Helper()
	pending, err := Write(files, Header{Bucket: "bucket", Key: "a\nb", Kind: KindObject}, bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(folder, "seg", pending.ID[:2]), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := pending.Publish(); err != nil {
		t.Fatal(err)
	}
	return pending
}

func readAll(files disk.FS, id string, size int64) ([]byte, error) {
	reader, err := Open(files, id, size)
	if err != nil {
		return nil, err
	}
	defer reader.Close()

	content := []byte{}
	for number := range reader.Blocks() {
		block, err := reader.Block(number)
		if err != nil {
			return content, err
		}
		content = append(content, block...)
	}
	return content, nil
}

func randomBytes(size int) []byte {
	content := make([]byte, size)
	rand.Read(content)
	return content
}

func TestRoundTrip(t *testing.T) {
	files, folder := newFolder(t)
	for _, size := range []int{0, 1, BlockSize - 1, BlockSize, BlockSize + 1, 3*BlockSize + 7} {
		content := randomBytes(size)
		pending := publish(t, files, folder, content)
		if pending.Size != int64(size) {
			t.Errorf("Size = %d, want %d", pending.Size, size)
		}
		got, err := readAll(files, pending.ID, pending.Size)
		if err != nil || !bytes.Equal(got, content) {
			t.Errorf("size %d: read %d bytes, err %v", size, len(got), err)
		}
	}

	left, err := os.ReadDir(filepath.Join(folder, "tmp"))
	if err != nil || len(left) != 0 {
		t.Errorf("tmp has %d files after publish, err %v", len(left), err)
	}
}

func TestSegmentFormat(t *testing.T) {
	files, folder := newFolder(t)
	pending := publish(t, files, folder, []byte("oi"))
	raw, err := os.ReadFile(filepath.Join(folder, segmentPath(pending.ID)))
	if err != nil {
		t.Fatal(err)
	}
	want := "BLOBYARDSEG1\n" + `{"bucket":"bucket","key":"a\nb","kind":"object","block":1048576}` + "\noi"
	if len(raw) != len(want)+32 || string(raw[:len(want)]) != want {
		t.Errorf("segment = %q, want prefix %q and 32 bytes of hash", raw, want)
	}
}

func TestDamageIsDetected(t *testing.T) {
	content := randomBytes(2*BlockSize + 100)
	tests := []struct {
		name   string
		damage func(t *testing.T, path string)
	}{
		{name: "one flipped byte in the data", damage: func(t *testing.T, path string) { flipByte(t, path, 200+BlockSize) }},
		{name: "one flipped byte in the last hash", damage: func(t *testing.T, path string) { flipByte(t, path, -1) }},
		{name: "truncated by one byte", damage: func(t *testing.T, path string) { resize(t, path, -1) }},
		{name: "truncated by one block", damage: func(t *testing.T, path string) { resize(t, path, -(BlockSize + 32)) }},
		{name: "extra block at the end", damage: func(t *testing.T, path string) { resize(t, path, BlockSize+32) }},
		{name: "extra byte at the end", damage: func(t *testing.T, path string) { resize(t, path, 1) }},
		{name: "empty file", damage: func(t *testing.T, path string) {
			if err := os.Truncate(path, 0); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files, folder := newFolder(t)
			pending := publish(t, files, folder, content)
			tt.damage(t, filepath.Join(folder, segmentPath(pending.ID)))
			got, err := readAll(files, pending.ID, pending.Size)
			if !errors.Is(err, ErrCorrupt) {
				t.Errorf("err = %v, want ErrCorrupt", err)
			}
			if !bytes.HasPrefix(content, got) {
				t.Error("damaged bytes were returned")
			}
		})
	}
}

func TestDamageOutsideTheBlockDoesNotMatter(t *testing.T) {
	files, folder := newFolder(t)
	content := randomBytes(3 * BlockSize)
	pending := publish(t, files, folder, content)
	flipByte(t, filepath.Join(folder, segmentPath(pending.ID)), 200)

	reader, err := Open(files, pending.ID, pending.Size)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if _, err := reader.Block(0); !errors.Is(err, ErrCorrupt) {
		t.Errorf("block 0: err = %v, want ErrCorrupt", err)
	}
	block, err := reader.Block(2)
	if err != nil || !bytes.Equal(block, content[2*BlockSize:]) {
		t.Errorf("block 2 did not survive damage in block 0: %v", err)
	}
}

// TestTruncatedFileKeepsWholeBlocks cobra o critério 23 em arquivo cortado: bloco inteiro continua
// legível e bloco cortado nunca volta, nem em parte.
func TestTruncatedFileKeepsWholeBlocks(t *testing.T) {
	const stored = BlockSize + 32
	content := randomBytes(3*BlockSize + 100)
	tests := []struct {
		name  string
		cut   int64
		whole int64
	}{
		{name: "one byte of the last hash", cut: 1, whole: 3},
		{name: "the whole last block", cut: 132, whole: 3},
		{name: "one byte of the block before", cut: 133, whole: 2},
		{name: "exactly the size of a full block", cut: stored, whole: 2},
		{name: "all but the header and one byte", cut: 3*stored + 131, whole: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files, folder := newFolder(t)
			pending := publish(t, files, folder, content)
			resize(t, filepath.Join(folder, segmentPath(pending.ID)), -tt.cut)

			reader, err := Open(files, pending.ID, pending.Size)
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			for number := range reader.Blocks() {
				block, err := reader.Block(number)
				if number >= tt.whole {
					if !errors.Is(err, ErrCorrupt) || len(block) != 0 {
						t.Errorf("block %d: %d bytes, err %v, want ErrCorrupt", number, len(block), err)
					}
					continue
				}
				if err != nil || !bytes.Equal(block, content[number*BlockSize:(number+1)*BlockSize]) {
					t.Errorf("block %d did not survive the cut: %v", number, err)
				}
			}
		})
	}
}

// TestDamagedHeaderDoesNotMatter estraga cada byte do cabeçalho, um por vez.
func TestDamagedHeaderDoesNotMatter(t *testing.T) {
	files, folder := newFolder(t)
	content := randomBytes(100)
	pending := publish(t, files, folder, content)
	path := filepath.Join(folder, segmentPath(pending.ID))
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for position := range len(good) - 132 {
		for _, value := range []byte{good[position] ^ 1, '\n'} {
			damaged := bytes.Clone(good)
			damaged[position] = value
			if err := os.WriteFile(path, damaged, 0o600); err != nil {
				t.Fatal(err)
			}
			if got, err := readAll(files, pending.ID, pending.Size); err != nil || !bytes.Equal(got, content) {
				t.Errorf("byte %d as %q: read %d bytes, err %v", position, value, len(got), err)
			}
		}
	}
}

// TestLongestHeaderIsFound usa a maior chave aceita, com cada byte ocupando seis no JSON.
func TestLongestHeaderIsFound(t *testing.T) {
	files, folder := newFolder(t)
	content := randomBytes(BlockSize + 1)
	header := Header{Bucket: strings.Repeat("b", 63), Key: strings.Repeat("\x01", 1024), Kind: KindObject}
	pending, err := Write(files, header, bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(folder, "seg", pending.ID[:2]), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := pending.Publish(); err != nil {
		t.Fatal(err)
	}
	resize(t, filepath.Join(folder, segmentPath(pending.ID)), -1)
	got, err := readAll(files, pending.ID, pending.Size)
	if !errors.Is(err, ErrCorrupt) || !bytes.Equal(got, content[:BlockSize]) {
		t.Errorf("read %d bytes, err %v, want the first block and ErrCorrupt", len(got), err)
	}
}

func TestMissingSegment(t *testing.T) {
	files, _ := newFolder(t)
	if _, err := Open(files, "00000000000000000000000000000000", 1); !errors.Is(err, fs.ErrNotExist) || !errors.Is(err, ErrCorrupt) {
		t.Errorf("err = %v, want fs.ErrNotExist and ErrCorrupt", err)
	}
}

func TestFailedWriteLeavesNothing(t *testing.T) {
	files, folder := newFolder(t)
	// O net/http devolve io.ErrUnexpectedEOF quando o cliente some no meio do corpo.
	for _, want := range []error{errors.New("client went away"), io.ErrUnexpectedEOF} {
		body := io.MultiReader(bytes.NewReader(randomBytes(BlockSize+5)), failingReader{err: want})
		if _, err := Write(files, Header{}, body); !errors.Is(err, want) {
			t.Errorf("err = %v, want %v", err, want)
		}
	}

	pending, err := Write(files, Header{}, bytes.NewReader([]byte("oi")))
	if err != nil {
		t.Fatal(err)
	}
	if err := pending.Discard(); err != nil {
		t.Fatal(err)
	}

	left, err := os.ReadDir(filepath.Join(folder, "tmp"))
	if err != nil || len(left) != 0 {
		t.Errorf("tmp has %d files, err %v", len(left), err)
	}
}

type failingReader struct{ err error }

func (f failingReader) Read([]byte) (int, error) { return 0, f.err }

func flipByte(t *testing.T, path string, position int) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if position < 0 {
		position += len(raw)
	}
	raw[position] ^= 1
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func resize(t *testing.T, path string, delta int64) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, info.Size()+delta); err != nil {
		t.Fatal(err)
	}
}
