package core

import (
	"errors"
	"testing"
)

func TestParseRange(t *testing.T) {
	whole := Span{Start: 0, Length: 10}
	tests := []struct {
		header    string
		size      int64
		span      Span
		isPartial bool
		err       error
	}{
		{header: "bytes=0-0", size: 10, span: Span{Start: 0, Length: 1}, isPartial: true},
		{header: "bytes=2-5", size: 10, span: Span{Start: 2, Length: 4}, isPartial: true},
		{header: "bytes=2-", size: 10, span: Span{Start: 2, Length: 8}, isPartial: true},
		{header: "bytes=-1", size: 10, span: Span{Start: 9, Length: 1}, isPartial: true},
		{header: "bytes=-99", size: 10, span: whole, isPartial: true},
		{header: "bytes=9-99", size: 10, span: Span{Start: 9, Length: 1}, isPartial: true},
		{header: "bytes=0-99999999999999999999", size: 10, span: whole, isPartial: true},
		{header: "Bytes=0-9", size: 10, span: whole, isPartial: true},

		{header: "bytes=10-", size: 10, err: ErrInvalidRange},
		{header: "bytes=99999999999999999999-", size: 10, err: ErrInvalidRange},
		{header: "bytes=-0", size: 10, err: ErrInvalidRange},
		{header: "bytes=0-", size: 0, err: ErrInvalidRange},
		{header: "bytes=-1", size: 0, err: ErrInvalidRange},

		{header: "", size: 10, span: whole},
		{header: "bytes=0-1,4-5", size: 10, span: whole},
		{header: "bytes=5-2", size: 10, span: whole},
		{header: "bytes=-", size: 10, span: whole},
		{header: "bytes=5", size: 10, span: whole},
		{header: "bytes=a-b", size: 10, span: whole},
		{header: "bytes=+1-2", size: 10, span: whole},
		{header: "bytes=--1", size: 10, span: whole},
		{header: "lines=0-1", size: 10, span: whole},
	}
	for _, tt := range tests {
		t.Run(tt.header, func(t *testing.T) {
			span, isPartial, err := ParseRange(tt.header, tt.size)
			if span != tt.span || isPartial != tt.isPartial || !errors.Is(err, tt.err) {
				t.Errorf("ParseRange(%q, %d) = %+v, %v, %v; want %+v, %v, %v", tt.header, tt.size, span, isPartial, err, tt.span, tt.isPartial, tt.err)
			}
		})
	}
}
