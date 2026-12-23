// Package sigv4 confere a assinatura AWS Signature Version 4 sem disco nem rede.
package sigv4

import (
	"cmp"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

const upperHex = "0123456789ABCDEF"

// Encode é o URI-encode da AWS: só letras, dígitos e -._~ ficam como estão.
func Encode(text string, keepSlash bool) string {
	var encoded strings.Builder
	for _, char := range []byte(text) {
		isLetter := char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z'
		isDigit := char >= '0' && char <= '9'
		if isLetter || isDigit || strings.IndexByte("-._~", char) >= 0 || keepSlash && char == '/' {
			encoded.WriteByte(char)
			continue
		}
		encoded.Write([]byte{'%', upperHex[char>>4], upperHex[char&15]})
	}
	return encoded.String()
}

func canonicalRequest(request *http.Request, signedHeaders []string, payloadHash string, cleanSpaces func(string) string) (string, error) {
	query, err := canonicalQuery(request.URL.RawQuery)
	if err != nil {
		return "", err
	}
	var headers strings.Builder
	for _, name := range signedHeaders {
		headers.WriteString(name + ":" + headerValue(request, name, cleanSpaces) + "\n")
	}
	return strings.Join([]string{
		request.Method,
		Encode(request.URL.Path, true),
		query,
		headers.String(),
		strings.Join(signedHeaders, ";"),
		payloadHash,
	}, "\n"), nil
}

// canonicalQuery deixa a própria assinatura de fora, como manda a URL assinada.
func canonicalQuery(raw string) (string, error) {
	type parameter struct{ name, value string }
	parameters := []parameter{}
	for pair := range strings.SplitSeq(raw, "&") {
		if pair == "" {
			continue
		}
		rawName, rawValue, _ := strings.Cut(pair, "=")
		name, nameErr := url.QueryUnescape(rawName)
		value, valueErr := url.QueryUnescape(rawValue)
		if nameErr != nil || valueErr != nil {
			return "", fmt.Errorf("%w: query inválida", ErrMalformed)
		}
		if name == signatureParameter {
			continue
		}
		parameters = append(parameters, parameter{name: Encode(name, false), value: Encode(value, false)})
	}
	slices.SortFunc(parameters, func(a, b parameter) int {
		return cmp.Or(strings.Compare(a.name, b.name), strings.Compare(a.value, b.value))
	})

	pairs := make([]string, 0, len(parameters))
	for _, parameter := range parameters {
		pairs = append(pairs, parameter.name+"="+parameter.value)
	}
	return strings.Join(pairs, "&"), nil
}

// spaceRules são as formas de limpar espaço em cabeçalho antes de assinar. Os clientes da AWS só
// concordam no espaço comum; no Unicode, como o U+202F dos nomes de captura de tela do macOS, e no
// tab, cada um faz de um jeito.
var spaceRules = []func(value string) string{
	// SDK Go: junta só o espaço comum e apara qualquer um.
	func(value string) string { return strings.TrimSpace(joinSpaces(value, " ")) },
	// SDK PHP: junta só espaço ASCII.
	func(value string) string { return joinSpaces(value, " \t") },
	// AWS CLI: junta e apara qualquer um.
	func(value string) string { return strings.Join(strings.Fields(value), " ") },
}

func joinSpaces(value, spaces string) string {
	words := strings.FieldsFunc(value, func(char rune) bool { return strings.ContainsRune(spaces, char) })
	return strings.Join(words, " ")
}

// headerValue busca fora de Header o que o net/http tira de lá.
func headerValue(request *http.Request, name string, cleanSpaces func(string) string) string {
	switch name {
	case "host":
		return request.Host
	case "content-length":
		return strconv.FormatInt(request.ContentLength, 10)
	case "transfer-encoding":
		return strings.Join(request.TransferEncoding, ",")
	}
	values := []string{}
	for _, value := range request.Header.Values(name) {
		values = append(values, cleanSpaces(value))
	}
	return strings.Join(values, ",")
}

func hmacSHA256(key []byte, text string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(text))
	return mac.Sum(nil)
}

func hexSHA256(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func signingKey(secret, date, region string) []byte {
	key := hmacSHA256([]byte("AWS4"+secret), date)
	key = hmacSHA256(key, region)
	key = hmacSHA256(key, service)
	return hmacSHA256(key, terminator)
}
