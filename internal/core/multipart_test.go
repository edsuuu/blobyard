package core

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"slices"
	"testing"
)

func sumOf(algorithm string, content []byte) []byte {
	checksum := NewChecksum(algorithm)
	checksum.Write(content)
	return checksum.Sum(nil)
}

func TestCombineChecksumsMatchesTheWholeContent(t *testing.T) {
	sizesOfParts := [][]int{
		{0},
		{1},
		{0, 0},
		{0, 5},
		{5, 0},
		{1, 1, 1},
		{9, 0, 4096, 1, 65537},
		{1<<20 + 3, 1 << 20, 7},
	}
	for _, algorithm := range []string{"crc32", "crc32c", "crc64nvme"} {
		for _, sizes := range sizesOfParts {
			var whole []byte
			parts := []PartChecksum{}
			for _, size := range sizes {
				content := make([]byte, size)
				rand.Read(content)
				whole = append(whole, content...)
				parts = append(parts, PartChecksum{Sum: sumOf(algorithm, content), Size: int64(size)})
			}
			got, err := CombineChecksums(algorithm, parts)
			if err != nil || !bytes.Equal(got, sumOf(algorithm, whole)) {
				t.Errorf("%s of parts %v = %x, %v, want %x", algorithm, sizes, got, err, sumOf(algorithm, whole))
			}
		}
	}
}

func TestCombineChecksumsRefusesHashes(t *testing.T) {
	for _, algorithm := range []string{"sha1", "sha256", ""} {
		if CanCombine(algorithm) {
			t.Errorf("CanCombine(%q) = true", algorithm)
		}
		if _, err := CombineChecksums(algorithm, []PartChecksum{{Sum: []byte("x")}}); err == nil {
			t.Errorf("CombineChecksums(%q) worked", algorithm)
		}
	}
}

// TestKnownChecksums confere os algoritmos com o valor de catálogo de "123456789".
func TestKnownChecksums(t *testing.T) {
	known := map[string][]byte{
		"crc32":     {0xcb, 0xf4, 0x39, 0x26},
		"crc32c":    {0xe3, 0x06, 0x92, 0x83},
		"crc64nvme": {0xae, 0x8b, 0x14, 0x86, 0x0a, 0x79, 0x98, 0x88},
	}
	for algorithm, want := range known {
		if got := sumOf(algorithm, []byte("123456789")); !slices.Equal(got, want) {
			t.Errorf("%s = %x, want %x", algorithm, got, want)
		}
	}
}

func TestMultipartETag(t *testing.T) {
	// md5("a") e md5("b"); o resultado foi calculado à parte, com o md5 do sistema.
	got, err := MultipartETag([]string{"0cc175b9c0f1b6a831c399e269772661", "92eb5ffee6ae2fec3ad71c777531578f"})
	if want := "96e024ba2074fe77e8e965ba43a704be-2"; err != nil || got != want {
		t.Errorf("MultipartETag() = %q, %v, want %q", got, err, want)
	}
	if _, err := MultipartETag([]string{"xyz"}); err == nil {
		t.Error("an ETag that is not hexadecimal was accepted")
	}
}

func TestCompositeChecksum(t *testing.T) {
	first, second := sumOf("crc32", []byte("a")), sumOf("crc32", []byte("b"))
	want := base64.StdEncoding.EncodeToString(sumOf("crc32", append(slices.Clone(first), second...))) + "-2"
	got := CompositeChecksum("crc32", []PartChecksum{{Sum: first, Size: 1}, {Sum: second, Size: 1}})
	if got != want {
		t.Errorf("CompositeChecksum() = %q, want %q", got, want)
	}
}
