package s3api

import (
	"errors"
	"net/http"

	"github.com/edsuuu/blobyard/internal/auth"
	"github.com/edsuuu/blobyard/internal/core"
	"github.com/edsuuu/blobyard/internal/store"
)

type apiError struct {
	code    string
	status  int
	message string
}

func (e *apiError) Error() string {
	return e.code + ": " + e.message
}

func (e *apiError) withMessage(message string) *apiError {
	return &apiError{code: e.code, status: e.status, message: message}
}

var (
	errAccessDenied                      = &apiError{code: "AccessDenied", status: http.StatusForbidden, message: "Acesso negado."}
	errSignatureDoesNotMatch             = &apiError{code: "SignatureDoesNotMatch", status: http.StatusForbidden, message: "A assinatura não confere. Verifique o segredo e o relógio."}
	errInvalidAccessKeyID                = &apiError{code: "InvalidAccessKeyId", status: http.StatusForbidden, message: "A chave de acesso não existe."}
	errRequestTimeTooSkewed              = &apiError{code: "RequestTimeTooSkewed", status: http.StatusForbidden, message: "O relógio do cliente está a mais de 15 minutos do relógio do servidor."}
	errAuthorizationHeaderMalformed      = &apiError{code: "AuthorizationHeaderMalformed", status: http.StatusBadRequest, message: "O cabeçalho Authorization está malformado."}
	errAuthorizationQueryParametersError = &apiError{code: "AuthorizationQueryParametersError", status: http.StatusBadRequest, message: "Os parâmetros da URL assinada estão errados."}
	errMissingContentLength              = &apiError{code: "MissingContentLength", status: http.StatusLengthRequired, message: "Informe o tamanho do corpo em Content-Length."}
	errInvalidDigest                     = &apiError{code: "InvalidDigest", status: http.StatusBadRequest, message: "O checksum enviado não tem um formato válido."}
	errBadDigest                         = &apiError{code: "BadDigest", status: http.StatusBadRequest, message: "O conteúdo recebido não confere com o checksum enviado."}
	errXAmzContentSHA256Mismatch         = &apiError{code: "XAmzContentSHA256Mismatch", status: http.StatusBadRequest, message: "O conteúdo recebido não confere com x-amz-content-sha256."}
	errIncompleteBody                    = &apiError{code: "IncompleteBody", status: http.StatusBadRequest, message: "O corpo recebido não tem o tamanho declarado."}
	errEntityTooLarge                    = &apiError{code: "EntityTooLarge", status: http.StatusBadRequest, message: "O envio passa do tamanho máximo."}
	errEntityTooSmall                    = &apiError{code: "EntityTooSmall", status: http.StatusBadRequest, message: "Só a última parte pode ter menos de 5 MiB."}
	errInvalidPart                       = &apiError{code: "InvalidPart", status: http.StatusBadRequest, message: "Uma das partes não existe ou o ETag dela não confere."}
	errInvalidPartOrder                  = &apiError{code: "InvalidPartOrder", status: http.StatusBadRequest, message: "As partes têm de vir em ordem crescente."}
	errNoSuchUpload                      = &apiError{code: "NoSuchUpload", status: http.StatusNotFound, message: "O envio em partes não existe. Pode ter sido concluído ou abortado."}
	errNoSuchBucket                      = &apiError{code: "NoSuchBucket", status: http.StatusNotFound, message: "O bucket não existe."}
	errNoSuchKey                         = &apiError{code: "NoSuchKey", status: http.StatusNotFound, message: "A chave não existe."}
	errNoSuchVersion                     = &apiError{code: "NoSuchVersion", status: http.StatusNotFound, message: "A versão não existe."}
	errBucketAlreadyOwnedByYou           = &apiError{code: "BucketAlreadyOwnedByYou", status: http.StatusConflict, message: "O bucket já existe e é seu."}
	errBucketNotEmpty                    = &apiError{code: "BucketNotEmpty", status: http.StatusConflict, message: "O bucket não está vazio."}
	errInvalidBucketName                 = &apiError{code: "InvalidBucketName", status: http.StatusBadRequest, message: "O nome do bucket não é válido."}
	errKeyTooLong                        = &apiError{code: "KeyTooLongError", status: http.StatusBadRequest, message: "A chave passa de 1024 bytes."}
	errInvalidArgument                   = &apiError{code: "InvalidArgument", status: http.StatusBadRequest, message: "Argumento inválido."}
	errInvalidRange                      = &apiError{code: "InvalidRange", status: http.StatusRequestedRangeNotSatisfiable, message: "A faixa pedida está fora do objeto."}
	errPreconditionFailed                = &apiError{code: "PreconditionFailed", status: http.StatusPreconditionFailed, message: "Uma das condições da requisição não foi atendida."}
	errMethodNotAllowed                  = &apiError{code: "MethodNotAllowed", status: http.StatusMethodNotAllowed, message: "O método não vale para este recurso."}
	errMalformedXML                      = &apiError{code: "MalformedXML", status: http.StatusBadRequest, message: "O XML enviado não é válido."}
	errNotImplemented                    = &apiError{code: "NotImplemented", status: http.StatusNotImplemented, message: "O blobyard não oferece esta operação."}
	errInternal                          = &apiError{code: "InternalError", status: http.StatusInternalServerError, message: "Erro interno. O log do servidor tem o detalhe."}
	errServiceUnavailable                = &apiError{code: "ServiceUnavailable", status: http.StatusServiceUnavailable, message: "O servidor não está aceitando escritas."}
	errSlowDown                          = &apiError{code: "SlowDown", status: http.StatusServiceUnavailable, message: "Tente de novo em instantes."}
	errInvalidRequest                    = &apiError{code: "InvalidRequest", status: http.StatusBadRequest, message: "O pedido não é válido."}
	errInsufficientStorage               = &apiError{code: "InsufficientStorage", status: http.StatusInsufficientStorage, message: "Não há espaço em disco para este envio."}
)

var causes = []struct {
	cause  error
	answer *apiError
}{
	{cause: auth.ErrDenied, answer: errAccessDenied},
	{cause: core.ErrInvalidBucketName, answer: errInvalidBucketName},
	{cause: core.ErrKeyTooLong, answer: errKeyTooLong},
	{cause: core.ErrInvalidKey, answer: errInvalidArgument.withMessage("A chave não pode ser vazia, ter byte zero nem fugir do UTF-8.")},
	{cause: store.ErrNoSuchBucket, answer: errNoSuchBucket},
	{cause: store.ErrNoSuchKey, answer: errNoSuchKey},
	{cause: store.ErrNoSuchVersion, answer: errNoSuchVersion},
	{cause: store.ErrNoSuchUpload, answer: errNoSuchUpload},
	{cause: store.ErrInvalidPart, answer: errInvalidPart},
	{cause: store.ErrPartOrder, answer: errInvalidPartOrder},
	{cause: store.ErrPartTooSmall, answer: errEntityTooSmall},
	{cause: store.ErrChecksumMismatch, answer: errBadDigest.withMessage("O checksum do objeto não confere com o das partes.")},
	{cause: store.ErrSizeMismatch, answer: errInvalidRequest.withMessage("A soma das partes não é o tamanho de x-amz-mp-object-size.")},
	{cause: store.ErrChecksumUnknown, answer: errInvalidRequest.withMessage("O envio em partes foi criado com outro algoritmo ou tipo de checksum.")},
	{cause: core.ErrPreconditionFailed, answer: errPreconditionFailed},
	{cause: store.ErrBucketExists, answer: errBucketAlreadyOwnedByYou},
	{cause: store.ErrBucketNotEmpty, answer: errBucketNotEmpty},
	{cause: store.ErrNoSpace, answer: errInsufficientStorage},
	{cause: store.ErrSuspended, answer: errServiceUnavailable},
}

// answerFor esconde do cliente todo erro que não tem resposta própria.
func answerFor(err error) *apiError {
	if answer, found := errors.AsType[*apiError](err); found {
		return answer
	}
	for _, known := range causes {
		if errors.Is(err, known.cause) {
			return known.answer
		}
	}
	return errInternal
}
