package index

import (
	"errors"
	"slices"
	"testing"
)

func TestRecordDetectsDamage(t *testing.T) {
	segments := []Segment{{ID: "aa", Size: 3}, {ID: "bb", Size: 0}}
	raw, err := encode(Version{ID: "null", Segments: segments})
	if err != nil {
		t.Fatal(err)
	}

	found, err := Refs(raw)
	if err != nil || !slices.Equal(found, segments) {
		t.Errorf("Refs() = %v, %v", found, err)
	}

	for position := range raw {
		damaged := slices.Clone(raw)
		damaged[position] ^= 1
		if _, err := Refs(damaged); !errors.Is(err, ErrCorruptRecord) {
			t.Fatalf("byte %d flipped: err = %v, want ErrCorruptRecord", position, err)
		}
	}
	if _, err := Refs(nil); !errors.Is(err, ErrCorruptRecord) {
		t.Errorf("empty record: err = %v, want ErrCorruptRecord", err)
	}
}
