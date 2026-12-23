package core

import (
	"errors"
	"strconv"
	"strings"
)

var ErrInvalidRange = errors.New("faixa fora do objeto")

type Span struct {
	Start  int64
	Length int64
}

// ParseRange lê bytes=a-b, bytes=a- e bytes=-n. isPartial é falso quando vale o objeto inteiro:
// cabeçalho ausente, sintaxe errada, que a RFC 9110 manda ignorar, ou mais de uma faixa.
func ParseRange(header string, size int64) (span Span, isPartial bool, err error) {
	whole := Span{Length: size}
	unit, value, _ := strings.Cut(header, "=")
	first, last, hasDash := strings.Cut(strings.TrimSpace(value), "-")
	if !strings.EqualFold(unit, "bytes") || !hasDash {
		return whole, false, nil
	}

	if first == "" {
		length, isNumber := parsePosition(last)
		if !isNumber {
			return whole, false, nil
		}
		length = min(length, size)
		if length == 0 {
			return Span{}, false, ErrInvalidRange
		}
		return Span{Start: size - length, Length: length}, true, nil
	}

	start, isNumber := parsePosition(first)
	end := size - 1
	if isNumber && last != "" {
		end, isNumber = parsePosition(last)
	}
	isBackwards := last != "" && end < start
	if !isNumber || isBackwards {
		return whole, false, nil
	}
	if start >= size {
		return Span{}, false, ErrInvalidRange
	}
	return Span{Start: start, Length: min(end, size-1) - start + 1}, true, nil
}

// parsePosition troca número grande demais pelo maior possível: a faixa só passa do fim.
func parsePosition(text string) (position int64, isNumber bool) {
	if text == "" || strings.Trim(text, "0123456789") != "" {
		return 0, false
	}
	position, _ = strconv.ParseInt(text, 10, 64)
	return position, true
}
