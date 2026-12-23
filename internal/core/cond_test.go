package core

import (
	"errors"
	"testing"
	"time"
)

func TestCheckConditions(t *testing.T) {
	modified := time.Date(2026, 12, 22, 10, 0, 0, 500_000_000, time.UTC)
	same := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	before, after := same.Add(-time.Second), same.Add(time.Second)
	tests := []struct {
		name       string
		conditions Conditions
		want       error
	}{
		{name: "nothing"},
		{name: "match", conditions: Conditions{IfMatch: `"abc"`}},
		{name: "match without quotes", conditions: Conditions{IfMatch: "abc"}},
		{name: "match in a list", conditions: Conditions{IfMatch: `"x", "abc"`}},
		{name: "match any", conditions: Conditions{IfMatch: "*"}},
		{name: "match fails", conditions: Conditions{IfMatch: `"x"`}, want: ErrPreconditionFailed},
		{name: "weak tag never matches strongly", conditions: Conditions{IfMatch: `W/"abc"`}, want: ErrPreconditionFailed},
		{name: "none match", conditions: Conditions{IfNoneMatch: `"x"`}},
		{name: "none match fails", conditions: Conditions{IfNoneMatch: `"abc"`}, want: ErrNotModified},
		{name: "weak tag matches weakly", conditions: Conditions{IfNoneMatch: `W/"abc"`}, want: ErrNotModified},
		{name: "none match any", conditions: Conditions{IfNoneMatch: "*"}, want: ErrNotModified},
		{name: "modified since earlier", conditions: Conditions{IfModifiedSince: before}},
		{name: "not modified in the same second", conditions: Conditions{IfModifiedSince: same}, want: ErrNotModified},
		{name: "unmodified since the same second", conditions: Conditions{IfUnmodifiedSince: same}},
		{name: "modified after the limit", conditions: Conditions{IfUnmodifiedSince: before}, want: ErrPreconditionFailed},
		{name: "match wins over the date", conditions: Conditions{IfMatch: "abc", IfUnmodifiedSince: before}},
		{name: "none match wins over the date", conditions: Conditions{IfNoneMatch: `"x"`, IfModifiedSince: after}},
		{name: "failed match wins over not modified", conditions: Conditions{IfMatch: `"x"`, IfNoneMatch: "abc"}, want: ErrPreconditionFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.conditions.Check("abc", modified); !errors.Is(err, tt.want) {
				t.Errorf("Check() = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestIsRangeStillValid(t *testing.T) {
	modified := time.Date(2026, 12, 22, 10, 0, 0, 500_000_000, time.UTC)
	tests := map[string]bool{
		"":                              true,
		`"abc"`:                         true,
		`"x"`:                           false,
		`W/"abc"`:                       false,
		"Tue, 22 Dec 2026 10:00:00 GMT": true,
		"Tue, 22 Dec 2026 11:00:00 GMT": false,
		"lixo":                          false,
	}
	for value, want := range tests {
		if got := IsRangeStillValid(value, "abc", modified); got != want {
			t.Errorf("IsRangeStillValid(%q) = %v, want %v", value, got, want)
		}
	}
}
