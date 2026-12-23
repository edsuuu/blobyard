package core

import (
	"errors"
	"slices"
	"testing"
)

func seekIn(keys []string) SeekFunc[int] {
	slices.Sort(keys)
	return func(from string) (Entry[int], bool, error) {
		position, _ := slices.BinarySearch(keys, from)
		if position == len(keys) {
			return Entry[int]{}, false, nil
		}
		return Entry[int]{Key: keys[position], Value: position, Next: keys[position] + "\x01"}, true, nil
	}
}

func TestList(t *testing.T) {
	keys := []string{"a", "a/b", "a//b", "a/../b", "a/./b", "a0", "b", "foto/1", "foto/2", "foto/2/x", "foto\x01", "ção/x"}
	tests := []struct {
		name      string
		prefix    string
		delimiter string
		entries   []string
		prefixes  []string
	}{
		{
			name:    "everything in byte order",
			entries: []string{"a", "a/../b", "a/./b", "a//b", "a/b", "a0", "b", "foto\x01", "foto/1", "foto/2", "foto/2/x", "ção/x"},
		},
		{
			name:      "delimiter groups",
			delimiter: "/",
			entries:   []string{"a", "a0", "b", "foto\x01"},
			prefixes:  []string{"a/", "foto/", "ção/"},
		},
		{
			name:      "prefix and delimiter",
			prefix:    "foto/",
			delimiter: "/",
			entries:   []string{"foto/1", "foto/2"},
			prefixes:  []string{"foto/2/"},
		},
		{name: "prefix without match", prefix: "zz"},
		{name: "prefix equal to a key", prefix: "a0", entries: []string{"a0"}},
		{name: "delimiter with many bytes", prefix: "a", delimiter: "/.", entries: []string{"a", "a//b", "a/b", "a0"}, prefixes: []string{"a/."}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			listing, err := List(seekIn(keys), Query{Prefix: tt.prefix, Delimiter: tt.delimiter, Limit: 1000})
			if err != nil {
				t.Fatal(err)
			}
			entries := []string{}
			for _, entry := range listing.Entries {
				entries = append(entries, entry.Key)
			}
			if !slices.Equal(entries, tt.entries) {
				t.Errorf("entries = %q, want %q", entries, tt.entries)
			}
			if !slices.Equal(listing.Prefixes, tt.prefixes) {
				t.Errorf("prefixes = %q, want %q", listing.Prefixes, tt.prefixes)
			}
		})
	}
}

func TestListPages(t *testing.T) {
	keys := []string{"a", "b/1", "b/2", "c", "d/1", "e"}
	tests := []struct {
		name      string
		query     Query
		items     []string
		truncated bool
	}{
		{name: "limit", query: Query{Limit: 2}, items: []string{"a", "b/1"}, truncated: true},
		{name: "exact limit is not truncated", query: Query{Limit: 6}, items: []string{"a", "b/1", "b/2", "c", "d/1", "e"}},
		{name: "zero", query: Query{}},
		{name: "after a key", query: Query{After: "b/1", From: "b/1\x01", Limit: 2}, items: []string{"b/2", "c"}, truncated: true},
		{name: "after a key that is gone", query: Query{After: "bz", From: "bz\x01", Limit: 1}, items: []string{"c"}, truncated: true},
		{name: "after a prefix", query: Query{Delimiter: "/", After: "b/", From: "b/\x01", Limit: 2}, items: []string{"c", "d/"}, truncated: true},
		{name: "after a key inside a prefix", query: Query{Delimiter: "/", After: "b/1", From: "b/1\x01", Limit: 1}, items: []string{"b/"}, truncated: true},
		{name: "after before the prefix", query: Query{Prefix: "d", After: "a", From: "a\x01", Limit: 9}, items: []string{"d/1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			listing, err := List(seekIn(keys), tt.query)
			if err != nil {
				t.Fatal(err)
			}
			items := []string{}
			for _, entry := range listing.Entries {
				items = append(items, entry.Key)
			}
			items = append(items, listing.Prefixes...)
			slices.Sort(items)
			if !slices.Equal(items, tt.items) || listing.IsTruncated != tt.truncated {
				t.Errorf("items = %q, truncated %v; want %q, %v", items, listing.IsTruncated, tt.items, tt.truncated)
			}
			if len(items) > 0 && listing.Last != items[len(items)-1] {
				t.Errorf("last = %q", listing.Last)
			}
		})
	}
}

func TestListReturnsSeekError(t *testing.T) {
	want := errors.New("broken record")
	_, err := List(func(string) (Entry[int], bool, error) { return Entry[int]{}, false, want }, Query{Limit: 1})
	if !errors.Is(err, want) {
		t.Errorf("List() error = %v, want %v", err, want)
	}
}
