package sigv4

import (
	"crypto/hmac"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

const (
	algorithm  = "AWS4-HMAC-SHA256"
	service    = "s3"
	terminator = "aws4_request"
	timeLayout = "20060102T150405Z"
	dateLayout = "20060102"
	maxSkew    = 15 * time.Minute

	UnsignedPayload = "UNSIGNED-PAYLOAD"
)

var (
	ErrAnonymous      = errors.New("requisição sem assinatura")
	ErrMalformed      = errors.New("autorização malformada")
	ErrSkewed         = errors.New("relógio fora da janela de 15 minutos")
	ErrUnsignedHeader = errors.New("cabeçalho x-amz-* fora da assinatura")
	ErrExpired        = errors.New("URL assinada vencida")
	ErrMismatch       = errors.New("assinatura não confere")
)

// Signature é o que a requisição declara. Nada nela é confiável antes de Check.
type Signature struct {
	AccessKey   string
	PayloadHash string

	// expires só é diferente de zero em URL assinada.
	expires       time.Duration
	timestamp     string
	date          string
	region        string
	service       string
	terminator    string
	signedHeaders []string
	signature     string
}

func Parse(request *http.Request) (Signature, error) {
	if IsPresigned(request) {
		return parsePresigned(request)
	}
	authorization := request.Header.Get("Authorization")
	if authorization == "" {
		return Signature{}, ErrAnonymous
	}
	fields, found := strings.CutPrefix(authorization, algorithm+" ")
	if !found {
		return Signature{}, fmt.Errorf("%w: use %s", ErrMalformed, algorithm)
	}

	parsed := Signature{
		PayloadHash: request.Header.Get("X-Amz-Content-Sha256"),
		timestamp:   request.Header.Get("X-Amz-Date"),
	}
	var credential string
	for field := range strings.SplitSeq(fields, ",") {
		name, value, _ := strings.Cut(strings.TrimSpace(field), "=")
		switch name {
		case "Credential":
			credential = value
		case "SignedHeaders":
			parsed.signedHeaders = strings.Split(value, ";")
		case "Signature":
			parsed.signature = value
		}
	}
	if parsed.PayloadHash == "" {
		return Signature{}, fmt.Errorf("%w: falta x-amz-content-sha256", ErrMalformed)
	}
	if err := parsed.setCredential(credential); err != nil {
		return Signature{}, err
	}
	return parsed, nil
}

// setCredential conta os campos a partir do fim porque a chave de acesso pode ter barra.
func (s *Signature) setCredential(credential string) error {
	parts := strings.Split(credential, "/")
	scope := len(parts) - 4
	if scope < 1 {
		return fmt.Errorf("%w: credencial incompleta", ErrMalformed)
	}
	s.AccessKey = strings.Join(parts[:scope], "/")
	s.date, s.region, s.service, s.terminator = parts[scope], parts[scope+1], parts[scope+2], parts[scope+3]
	return nil
}

// Check só devolve nil se a requisição foi assinada com secret, agora e para esta região.
func (s Signature) Check(request *http.Request, secret, region string, now time.Time) error {
	signedAt, err := time.Parse(timeLayout, s.timestamp)
	if err != nil {
		return fmt.Errorf("%w: x-amz-date ausente ou inválido", ErrMalformed)
	}
	if s.date != signedAt.Format(dateLayout) {
		return fmt.Errorf("%w: a data da credencial não é a de x-amz-date", ErrMalformed)
	}
	if s.region != region {
		return fmt.Errorf("%w: a região %q está errada; use %q", ErrMalformed, s.region, region)
	}
	if s.service != service || s.terminator != terminator {
		return fmt.Errorf("%w: o escopo tem de terminar em %s/%s", ErrMalformed, service, terminator)
	}
	if !slices.Contains(s.signedHeaders, "host") {
		return fmt.Errorf("%w: host tem de estar assinado", ErrMalformed)
	}
	age := now.Sub(signedAt)
	if age < -maxSkew || s.expires == 0 && age > maxSkew {
		return ErrSkewed
	}
	if s.expires > 0 && age > s.expires {
		return ErrExpired
	}
	for name := range request.Header {
		lower := strings.ToLower(name)
		if strings.HasPrefix(lower, "x-amz-") && !slices.Contains(s.signedHeaders, lower) {
			return fmt.Errorf("%w: %s", ErrUnsignedHeader, lower)
		}
	}

	for _, cleanSpaces := range spaceRules {
		expected, err := s.expected(request, secret, cleanSpaces)
		if err != nil {
			return err
		}
		if hmac.Equal([]byte(expected), []byte(s.signature)) {
			return nil
		}
	}
	return ErrMismatch
}

func (s Signature) expected(request *http.Request, secret string, cleanSpaces func(string) string) (string, error) {
	canonical, err := canonicalRequest(request, s.signedHeaders, s.PayloadHash, cleanSpaces)
	if err != nil {
		return "", err
	}
	text := strings.Join([]string{algorithm, s.timestamp, s.scope(), hexSHA256(canonical)}, "\n")
	return hex.EncodeToString(hmacSHA256(signingKey(secret, s.date, s.region), text)), nil
}

func (s Signature) scope() string {
	return strings.Join([]string{s.date, s.region, s.service, s.terminator}, "/")
}
