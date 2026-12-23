package core

import (
	"errors"
	"net/http"
	"strings"
	"time"
)

var (
	ErrPreconditionFailed = errors.New("condição não atendida")
	ErrNotModified        = errors.New("o conteúdo não mudou")
)

// Conditions são os cabeçalhos condicionais de uma leitura. Data zero é cabeçalho ausente.
type Conditions struct {
	IfMatch           string
	IfNoneMatch       string
	IfModifiedSince   time.Time
	IfUnmodifiedSince time.Time
}

// Check segue a ordem da RFC 9110: o ETag, quando vem, vale no lugar da data. etag vem sem aspas.
// As datas HTTP não têm fração de segundo, então a de modificação também perde a dela.
func (c Conditions) Check(etag string, modified time.Time) error {
	modified = modified.Truncate(time.Second)
	if c.IfMatch != "" {
		if !matchesETag(c.IfMatch, etag, false) {
			return ErrPreconditionFailed
		}
	} else if !c.IfUnmodifiedSince.IsZero() && modified.After(c.IfUnmodifiedSince) {
		return ErrPreconditionFailed
	}

	if c.IfNoneMatch != "" {
		if matchesETag(c.IfNoneMatch, etag, true) {
			return ErrNotModified
		}
		return nil
	}
	if !c.IfModifiedSince.IsZero() && !modified.After(c.IfModifiedSince) {
		return ErrNotModified
	}
	return nil
}

// IsRangeStillValid avalia If-Range: falso manda ignorar o Range e devolver o objeto inteiro, para o
// cliente não emendar pedaços de versões diferentes.
func IsRangeStillValid(ifRange, etag string, modified time.Time) bool {
	if ifRange == "" {
		return true
	}
	if date, err := http.ParseTime(ifRange); err == nil {
		return date.Equal(modified.Truncate(time.Second))
	}
	return matchesETag(ifRange, etag, false)
}

// matchesETag aceita a lista separada por vírgula, o "*" e o ETag sem aspas, que clientes mandam.
func matchesETag(header, etag string, isWeak bool) bool {
	for candidate := range strings.SplitSeq(header, ",") {
		candidate = strings.TrimSpace(candidate)
		if isWeak {
			candidate = strings.TrimPrefix(candidate, "W/")
		}
		if candidate == "*" || strings.Trim(candidate, `"`) == etag {
			return true
		}
	}
	return false
}
