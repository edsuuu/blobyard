package sigv4

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// MaxExpires é a maior validade que a AWS aceita em URL assinada.
const MaxExpires = 7 * 24 * time.Hour

const signatureParameter = "X-Amz-Signature"

// Credential assina URLs em nome de uma chave.
type Credential struct {
	AccessKey string
	Secret    string
	Region    string
}

// IsPresigned reconhece também a URL SigV2, para a recusa explicar o motivo em vez de dizer que
// falta assinatura.
func IsPresigned(request *http.Request) bool {
	query := request.URL.Query()
	return query.Has("X-Amz-Algorithm") || query.Has("X-Amz-Credential") || query.Has(signatureParameter) || query.Has("AWSAccessKeyId")
}

// parsePresigned ignora os outros parâmetros x-amz-* da query: eles só entram na assinatura.
func parsePresigned(request *http.Request) (Signature, error) {
	if request.Header.Get("Authorization") != "" {
		return Signature{}, fmt.Errorf("%w: assine na URL ou no cabeçalho Authorization, não nos dois", ErrMalformed)
	}
	query, err := url.ParseQuery(request.URL.RawQuery)
	if err != nil {
		return Signature{}, fmt.Errorf("%w: query inválida", ErrMalformed)
	}
	if query.Get("X-Amz-Algorithm") != algorithm {
		return Signature{}, fmt.Errorf("%w: assine a URL com %s (no AWS CLI, signature_version = s3v4)", ErrMalformed, algorithm)
	}
	seconds, err := strconv.ParseInt(query.Get("X-Amz-Expires"), 10, 64)
	if err != nil || seconds < 1 || seconds > int64(MaxExpires/time.Second) {
		return Signature{}, fmt.Errorf("%w: X-Amz-Expires tem de ficar entre 1 e %d segundos", ErrMalformed, MaxExpires/time.Second)
	}

	parsed := Signature{
		PayloadHash:   UnsignedPayload,
		expires:       time.Duration(seconds) * time.Second,
		timestamp:     query.Get("X-Amz-Date"),
		signedHeaders: strings.Split(query.Get("X-Amz-SignedHeaders"), ";"),
		signature:     query.Get(signatureParameter),
	}
	if declared := request.Header.Get("X-Amz-Content-Sha256"); declared != "" {
		parsed.PayloadHash = declared
	}
	if err := parsed.setCredential(query.Get("X-Amz-Credential")); err != nil {
		return Signature{}, err
	}
	return parsed, nil
}

// Presign devolve target com a assinatura na query, válida por expires a partir de now.
func Presign(method string, target url.URL, credential Credential, expires time.Duration, now time.Time) (string, error) {
	if expires < time.Second || expires > MaxExpires {
		return "", fmt.Errorf("%w: a validade tem de ficar entre 1 segundo e %v", ErrMalformed, MaxExpires)
	}
	signature := Signature{
		PayloadHash:   UnsignedPayload,
		timestamp:     now.UTC().Format(timeLayout),
		date:          now.UTC().Format(dateLayout),
		region:        credential.Region,
		service:       service,
		terminator:    terminator,
		signedHeaders: []string{"host"},
	}
	parameters := []string{
		"X-Amz-Algorithm=" + algorithm,
		"X-Amz-Credential=" + Encode(credential.AccessKey+"/"+signature.scope(), false),
		"X-Amz-Date=" + signature.timestamp,
		"X-Amz-Expires=" + strconv.FormatInt(int64(expires/time.Second), 10),
		"X-Amz-SignedHeaders=host",
	}
	if target.RawQuery != "" {
		parameters = append(parameters, target.RawQuery)
	}
	target.RawQuery = strings.Join(parameters, "&")
	target.RawPath = Encode(target.Path, true)

	expected, err := signature.expected(&http.Request{Method: method, URL: &target, Host: target.Host}, credential.Secret, spaceRules[0])
	if err != nil {
		return "", err
	}
	target.RawQuery += "&" + signatureParameter + "=" + expected
	return target.String(), nil
}
