package compat

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/feature/s3/manager"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
	"github.com/aws/smithy-go/logging"
)

var literalKeys = []string{"a//b", "a/./b", "a/../b"}

// checksumsOfDigits são os checksums de "123456789" em base64, calculados fora do blobyard.
var checksumsOfDigits = map[types.ChecksumAlgorithm]string{
	types.ChecksumAlgorithmCrc32:     "y/Q5Jg==",
	types.ChecksumAlgorithmCrc32c:    "4waSgw==",
	types.ChecksumAlgorithmCrc64nvme: "rosUhgp5mIg=",
	types.ChecksumAlgorithmSha1:      "98O8HYCOBHMq32eZZczDTKeuNEE=",
	types.ChecksumAlgorithmSha256:    "FeKw08M4keuw8e9gnsQZQgwg4yDOlMZfvIwzEkSOsiU=",
}

// hostRecorder guarda o host de cada requisição: é o que prova o estilo de endereço usado. O cliente
// pode ignorar a opção em silêncio, e o blobyard atende os dois estilos no mesmo servidor.
type hostRecorder struct {
	mutex sync.Mutex
	next  http.RoundTripper
	hosts []string
}

func (h *hostRecorder) RoundTrip(request *http.Request) (*http.Response, error) {
	h.mutex.Lock()
	h.hosts = append(h.hosts, request.URL.Hostname())
	h.mutex.Unlock()
	return h.next.RoundTrip(request)
}

// wrongStyle devolve um host fora do estilo pedido; vazio quando todos conferem.
func (h *hostRecorder) wrongStyle(style string) string {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	virtual := 0
	for _, host := range h.hosts {
		isVirtual := strings.HasSuffix(host, ".localhost")
		if isVirtual {
			virtual++
		}
		if style == pathStyle && host != "127.0.0.1" {
			return host
		}
		// ListBuckets não tem bucket e vai para o nome base.
		if style == virtualStyle && !isVirtual && host != "localhost" {
			return host
		}
	}
	if style == virtualStyle && virtual == 0 {
		return "nenhuma requisição em <bucket>.localhost"
	}
	return ""
}

func goClient(r *run, recorder *hostRecorder, access, secret string) (*s3.Client, error) {
	loaded, err := config.LoadDefaultConfig(
		context.Background(),
		config.WithRegion(region),
		config.WithHTTPClient(&http.Client{Transport: recorder}),
		config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(access, secret, "")),
	)
	if err != nil {
		return nil, err
	}
	return s3.NewFromConfig(loaded, func(options *s3.Options) {
		options.BaseEndpoint = aws.String(r.endpoint)
		options.UsePathStyle = r.style == pathStyle
		options.Logger = logging.Nop{}
	}), nil
}

// curl usa --path-as-is: sem ele, /./ e /../ saem da URL assinada antes do envio.
func curl(r *run, arguments ...string) (status, body string, err error) {
	base := []string{"--silent", "--show-error", "--path-as-is", "--write-out", "\n%{http_code}"}
	if r.server.CA != "" {
		base = append(base, "--cacert", r.server.CA)
	}
	output, err := exec.Command("curl", append(base, arguments...)...).Output()
	if err != nil {
		return "", "", fmt.Errorf("curl: %w", err)
	}
	position := bytes.LastIndexByte(output, '\n')
	return string(output[position+1:]), string(output[:position]), nil
}

func codeIs(err error, code string) error {
	var failure smithy.APIError
	return expect(errors.As(err, &failure) && failure.ErrorCode() == code, "erro = %v, esperado %s", err, code)
}

func readAll(body io.ReadCloser) (string, error) {
	defer body.Close()
	content, err := io.ReadAll(body)
	return string(content), err
}

// runGoClient percorre a v1 inteira pelo SDK Go. Os scripts dos outros clientes seguem a mesma ordem.
func runGoClient(t *testing.T, r *run) {
	ctx := context.Background()
	transport := &http.Transport{DialContext: (&net.Dialer{}).DialContext, TLSClientConfig: &tls.Config{RootCAs: r.server.pool}}
	defer transport.CloseIdleConnections()
	recorder := &hostRecorder{next: transport}
	client, err := goClient(r, recorder, accessKey, secretKey)
	if err != nil {
		t.Fatal(err)
	}
	r.record(versionEntry, passed, "SDK for Go v2 "+moduleVersion(t, "github.com/aws/aws-sdk-go-v2")+", service/s3 "+moduleVersion(t, "github.com/aws/aws-sdk-go-v2/service/s3"))

	bucket, other := aws.String("matriz-origem"), aws.String("matriz-destino")

	put := func(target *string, key, content string) (*s3.PutObjectOutput, error) {
		return client.PutObject(ctx, &s3.PutObjectInput{Bucket: target, Key: aws.String(key), Body: strings.NewReader(content)})
	}
	get := func(target *string, key, versionID string) (string, error) {
		input := &s3.GetObjectInput{Bucket: target, Key: aws.String(key)}
		if versionID != "" {
			input.VersionId = aws.String(versionID)
		}
		answer, err := client.GetObject(ctx, input)
		if err != nil {
			return "", err
		}
		return readAll(answer.Body)
	}
	wantContent := func(target *string, key, content string) error {
		received, err := get(target, key, "")
		if err != nil {
			return err
		}
		return expect(received == content, "%q devolveu %d bytes diferentes dos enviados", key, len(received))
	}
	keysOf := func(target *string) ([]string, error) {
		answer, err := client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: target})
		if err != nil {
			return nil, err
		}
		keys := []string{}
		for _, object := range answer.Contents {
			keys = append(keys, aws.ToString(object.Key))
		}
		return keys, nil
	}

	r.check(t, "CreateBucket", func() error {
		for _, name := range []*string{bucket, other} {
			if _, err := client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: name}); err != nil {
				return err
			}
		}
		_, err := client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: bucket})
		return codeIs(err, "BucketAlreadyOwnedByYou")
	})
	r.check(t, "HeadBucket", func() error {
		_, err := client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: bucket})
		return err
	})
	r.check(t, "ListBuckets", func() error {
		answer, err := client.ListBuckets(ctx, &s3.ListBucketsInput{})
		if err != nil {
			return err
		}
		return expect(len(answer.Buckets) == 2, "%d buckets", len(answer.Buckets))
	})
	r.check(t, "GetBucketLocation", func() error {
		answer, err := client.GetBucketLocation(ctx, &s3.GetBucketLocationInput{Bucket: bucket})
		if err != nil {
			return err
		}
		return expect(answer.LocationConstraint == "", "região %q", answer.LocationConstraint)
	})
	r.check(t, "GetBucketAcl", func() error {
		answer, err := client.GetBucketAcl(ctx, &s3.GetBucketAclInput{Bucket: bucket})
		if err != nil {
			return err
		}
		return expect(len(answer.Grants) == 1 && answer.Grants[0].Permission == types.PermissionFullControl, "ACL %+v", answer.Grants)
	})
	refusals := []struct{ operation, access, secret, code string }{
		{"segredo errado é recusado", accessKey, "outro-segredo-qualquer", "SignatureDoesNotMatch"},
		{"chave desconhecida é recusada", "NAOEXISTE", secretKey, "InvalidAccessKeyId"},
	}
	for _, refusal := range refusals {
		r.check(t, refusal.operation, func() error {
			stranger, err := goClient(r, recorder, refusal.access, refusal.secret)
			if err != nil {
				return err
			}
			_, err = stranger.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: bucket})
			return codeIs(err, refusal.code)
		})
	}

	const text = "conteúdo do documento"
	var etag *string
	r.check(t, "PutObject", func() error {
		answer, err := client.PutObject(ctx, &s3.PutObjectInput{
			Bucket: bucket, Key: aws.String("doc.txt"), Body: strings.NewReader(text), ContentType: aws.String("text/plain"),
			CacheControl: aws.String("max-age=60"), ContentDisposition: aws.String("inline"), ContentLanguage: aws.String("pt-BR"),
			Metadata: map[string]string{"dono": "x"},
		})
		if err != nil {
			return err
		}
		etag = answer.ETag
		return expect(len(aws.ToString(etag)) == 34, "ETag %s", aws.ToString(etag))
	})
	r.check(t, "HeadObject", func() error {
		head, err := client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: bucket, Key: aws.String("doc.txt")})
		if err != nil {
			return err
		}
		return expect(aws.ToInt64(head.ContentLength) == int64(len(text)), "tamanho %d", aws.ToInt64(head.ContentLength))
	})
	r.check(t, "GetObject", func() error { return wantContent(bucket, "doc.txt", text) })
	r.check(t, "metadados e cabeçalhos preservados", func() error {
		head, err := client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: bucket, Key: aws.String("doc.txt")})
		if err != nil {
			return err
		}
		got := []string{
			aws.ToString(head.ContentType), aws.ToString(head.CacheControl), aws.ToString(head.ContentDisposition),
			aws.ToString(head.ContentLanguage), head.Metadata["dono"],
		}
		return expect(slices.Equal(got, []string{"text/plain", "max-age=60", "inline", "pt-BR", "x"}), "voltou %q", got)
	})
	r.check(t, "x-amz-acl aceito no PUT e GetObjectAcl privada", func() error {
		_, err := client.PutObject(ctx, &s3.PutObjectInput{Bucket: bucket, Key: aws.String("acl"), Body: strings.NewReader("x"), ACL: types.ObjectCannedACLPublicRead})
		if err != nil {
			return err
		}
		answer, err := client.GetObjectAcl(ctx, &s3.GetObjectAclInput{Bucket: bucket, Key: aws.String("acl")})
		if err != nil {
			return err
		}
		return expect(len(answer.Grants) == 1 && answer.Grants[0].Grantee.Type == types.TypeCanonicalUser, "ACL %+v", answer.Grants)
	})

	r.check(t, "chave com espaço, acento, + e %", func() error {
		const key = "pasta/com espaço + é %41.bin"
		if _, err := put(bucket, key, "especial"); err != nil {
			return err
		}
		keys, err := keysOf(bucket)
		if err != nil {
			return err
		}
		if !slices.Contains(keys, key) {
			return fmt.Errorf("a listagem devolveu %q", keys)
		}
		return wantContent(bucket, key, "especial")
	})
	r.check(t, "chave de 1024 bytes", func() error {
		key := strings.Repeat("é", 512)
		if _, err := put(bucket, key, "longa"); err != nil {
			return err
		}
		return wantContent(bucket, key, "longa")
	})
	// a/b e b entram antes: uma chave normalizada cairia em cima deles.
	for _, key := range []string{"a/b", "b"} {
		if _, err := put(bucket, key, key); err != nil {
			t.Errorf("%s: %v", key, err)
		}
	}
	for _, key := range literalKeys {
		r.check(t, "chave "+key, func() error {
			if _, err := put(bucket, key, key); err != nil {
				return err
			}
			keys, err := keysOf(bucket)
			if err != nil {
				return err
			}
			if !slices.Contains(keys, key) {
				return fmt.Errorf("a listagem devolveu %q", keys)
			}
			for _, neighbor := range []string{"a/b", "b", key} {
				if err := wantContent(bucket, neighbor, neighbor); err != nil {
					return err
				}
			}
			return nil
		})
	}

	r.check(t, "Range", func() error {
		put(bucket, "digitos", "123456789")
		for wanted, expected := range map[string]string{"bytes=1-3": "234", "bytes=7-": "89", "bytes=-2": "89"} {
			answer, err := client.GetObject(ctx, &s3.GetObjectInput{Bucket: bucket, Key: aws.String("digitos"), Range: aws.String(wanted)})
			if err != nil {
				return err
			}
			received, err := readAll(answer.Body)
			if err != nil || received != expected {
				return fmt.Errorf("%s = %q, %v", wanted, received, err)
			}
		}
		return nil
	})
	r.check(t, "If-Match e If-None-Match no GET", func() error {
		answer, err := client.GetObject(ctx, &s3.GetObjectInput{Bucket: bucket, Key: aws.String("doc.txt"), IfMatch: etag})
		if err != nil {
			return err
		}
		answer.Body.Close()
		_, err = client.GetObject(ctx, &s3.GetObjectInput{Bucket: bucket, Key: aws.String("doc.txt"), IfMatch: aws.String(`"outro"`)})
		if status, _ := responseOf(err); status != http.StatusPreconditionFailed {
			return fmt.Errorf("If-Match errado: %v", err)
		}
		_, err = client.GetObject(ctx, &s3.GetObjectInput{Bucket: bucket, Key: aws.String("doc.txt"), IfNoneMatch: etag})
		status, _ := responseOf(err)
		return expect(status == http.StatusNotModified, "If-None-Match igual: %v", err)
	})
	r.check(t, "If-None-Match: * no PUT", func() error {
		input := &s3.PutObjectInput{Bucket: bucket, Key: aws.String("unica"), Body: strings.NewReader("primeiro"), IfNoneMatch: aws.String("*")}
		if _, err := client.PutObject(ctx, input); err != nil {
			return err
		}
		input.Body = strings.NewReader("segundo")
		_, err := client.PutObject(ctx, input)
		if err := codeIs(err, "PreconditionFailed"); err != nil {
			return err
		}
		return wantContent(bucket, "unica", "primeiro")
	})

	for algorithm, sum := range checksumsOfDigits {
		r.check(t, "checksum "+strings.ToLower(string(algorithm)), func() error {
			key := aws.String("checksum-" + string(algorithm))
			_, err := client.PutObject(ctx, &s3.PutObjectInput{Bucket: bucket, Key: key, Body: strings.NewReader("123456789"), ChecksumAlgorithm: algorithm})
			if err != nil {
				return err
			}
			answer, err := client.GetObject(ctx, &s3.GetObjectInput{Bucket: bucket, Key: key, ChecksumMode: types.ChecksumModeEnabled})
			if err != nil {
				return err
			}
			if _, err := readAll(answer.Body); err != nil {
				return err
			}
			got := map[types.ChecksumAlgorithm]*string{
				types.ChecksumAlgorithmCrc32: answer.ChecksumCRC32, types.ChecksumAlgorithmCrc32c: answer.ChecksumCRC32C,
				types.ChecksumAlgorithmCrc64nvme: answer.ChecksumCRC64NVME, types.ChecksumAlgorithmSha1: answer.ChecksumSHA1,
				types.ChecksumAlgorithmSha256: answer.ChecksumSHA256,
			}[algorithm]
			return expect(aws.ToString(got) == sum, "checksum devolvido %q, esperado %q", aws.ToString(got), sum)
		})
	}
	r.check(t, "checksum errado é recusado", func() error {
		_, err := client.PutObject(ctx, &s3.PutObjectInput{
			Bucket: bucket, Key: aws.String("recusado"), Body: strings.NewReader("123456780"),
			ChecksumSHA256: aws.String(checksumsOfDigits[types.ChecksumAlgorithmSha256]),
		})
		if err := codeIs(err, "BadDigest"); err != nil {
			return err
		}
		_, err = client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: bucket, Key: aws.String("recusado")})
		status, _ := responseOf(err)
		return expect(status == http.StatusNotFound, "o objeto recusado existe: %v", err)
	})

	listed := []string{"p/1", "p/2", "p/3", "q r/é+1", "z"}
	lists := aws.String("matriz-lista")
	if _, err := client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: lists}); err != nil {
		t.Error(err)
	}
	for _, key := range listed {
		put(lists, key, key)
	}
	r.check(t, "ListObjectsV2", func() error {
		keys := []string{}
		pages := s3.NewListObjectsV2Paginator(client, &s3.ListObjectsV2Input{Bucket: lists, MaxKeys: aws.Int32(2)})
		for pages.HasMorePages() {
			answer, err := pages.NextPage(ctx)
			if err != nil {
				return err
			}
			for _, object := range answer.Contents {
				keys = append(keys, aws.ToString(object.Key))
			}
		}
		if !slices.Equal(keys, listed) {
			return fmt.Errorf("paginada: %q", keys)
		}
		grouped, err := client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: lists, Delimiter: aws.String("/")})
		if err != nil {
			return err
		}
		return expect(len(grouped.CommonPrefixes) == 2 && len(grouped.Contents) == 1, "com delimitador: %d prefixos e %d chaves", len(grouped.CommonPrefixes), len(grouped.Contents))
	})
	r.check(t, "ListObjects", func() error {
		keys := []string{}
		input := &s3.ListObjectsInput{Bucket: lists, MaxKeys: aws.Int32(2)}
		for range len(listed) {
			answer, err := client.ListObjects(ctx, input)
			if err != nil {
				return err
			}
			for _, object := range answer.Contents {
				keys = append(keys, aws.ToString(object.Key))
			}
			if !aws.ToBool(answer.IsTruncated) {
				break
			}
			input.Marker = aws.String(keys[len(keys)-1])
		}
		return expect(slices.Equal(keys, listed), "paginada: %q", keys)
	})
	r.check(t, "ListObjectVersions", func() error {
		keys := []string{}
		pages := s3.NewListObjectVersionsPaginator(client, &s3.ListObjectVersionsInput{Bucket: lists, MaxKeys: aws.Int32(2)})
		for pages.HasMorePages() {
			answer, err := pages.NextPage(ctx)
			if err != nil {
				return err
			}
			for _, version := range answer.Versions {
				keys = append(keys, aws.ToString(version.Key))
			}
		}
		return expect(slices.Equal(keys, listed), "paginada: %q", keys)
	})

	r.check(t, "CopyObject", func() error {
		_, err := client.CopyObject(ctx, &s3.CopyObjectInput{Bucket: other, Key: aws.String("copia"), CopySource: aws.String("matriz-origem/doc.txt")})
		if err != nil {
			return err
		}
		_, err = client.CopyObject(ctx, &s3.CopyObjectInput{
			Bucket: other, Key: aws.String("trocada"), CopySource: aws.String("matriz-origem/doc.txt"),
			MetadataDirective: types.MetadataDirectiveReplace, Metadata: map[string]string{"dono": "y"},
		})
		if err != nil {
			return err
		}
		for key, owner := range map[string]string{"copia": "x", "trocada": "y"} {
			head, err := client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: other, Key: aws.String(key)})
			if err != nil {
				return err
			}
			if head.Metadata["dono"] != owner {
				return fmt.Errorf("%s com metadado %v", key, head.Metadata)
			}
		}
		return wantContent(other, "copia", text)
	})

	versioned := aws.String("matriz-versoes")
	if _, err := client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: versioned}); err != nil {
		t.Error(err)
	}
	r.check(t, "PutBucketVersioning", func() error {
		_, err := client.PutBucketVersioning(ctx, &s3.PutBucketVersioningInput{
			Bucket: versioned, VersioningConfiguration: &types.VersioningConfiguration{Status: types.BucketVersioningStatusEnabled},
		})
		return err
	})
	r.check(t, "GetBucketVersioning", func() error {
		answer, err := client.GetBucketVersioning(ctx, &s3.GetBucketVersioningInput{Bucket: versioned})
		if err != nil {
			return err
		}
		return expect(answer.Status == types.BucketVersioningStatusEnabled, "situação %q", answer.Status)
	})
	r.check(t, "ciclo de versões e marcador de exclusão", func() error {
		first, err := put(versioned, "v", "um")
		if err != nil {
			return err
		}
		if _, err := put(versioned, "v", "dois"); err != nil {
			return err
		}
		if received, err := get(versioned, "v", aws.ToString(first.VersionId)); err != nil || received != "um" {
			return fmt.Errorf("GET da primeira versão = %q, %v", received, err)
		}
		deleted, err := client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: versioned, Key: aws.String("v")})
		if err != nil {
			return err
		}
		if !aws.ToBool(deleted.DeleteMarker) {
			return errors.New("o DELETE não criou marcador")
		}
		_, err = get(versioned, "v", "")
		if err := codeIs(err, "NoSuchKey"); err != nil {
			return err
		}
		all, err := client.ListObjectVersions(ctx, &s3.ListObjectVersionsInput{Bucket: versioned})
		if err != nil {
			return err
		}
		if len(all.Versions) != 2 || len(all.DeleteMarkers) != 1 {
			return fmt.Errorf("%d versões e %d marcadores", len(all.Versions), len(all.DeleteMarkers))
		}
		for _, id := range []*string{deleted.VersionId, first.VersionId} {
			if _, err := client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: versioned, Key: aws.String("v"), VersionId: id}); err != nil {
				return err
			}
		}
		_, err = get(versioned, "v", aws.ToString(first.VersionId))
		if err := codeIs(err, "NoSuchVersion"); err != nil {
			return err
		}
		return wantContent(versioned, "v", "dois")
	})

	part := bytes.Repeat([]byte("p"), partSize)
	var uploadID *string
	var parts []types.CompletedPart
	r.check(t, "CreateMultipartUpload", func() error {
		answer, err := client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{Bucket: other, Key: aws.String("em-partes")})
		if err != nil {
			return err
		}
		uploadID = answer.UploadId
		return nil
	})
	r.check(t, "UploadPart", func() error {
		answer, err := client.UploadPart(ctx, &s3.UploadPartInput{Bucket: other, Key: aws.String("em-partes"), UploadId: uploadID, PartNumber: aws.Int32(1), Body: bytes.NewReader(part)})
		if err != nil {
			return err
		}
		parts = append(parts, types.CompletedPart{PartNumber: aws.Int32(1), ETag: answer.ETag, ChecksumCRC32: answer.ChecksumCRC32})
		return nil
	})
	r.check(t, "UploadPartCopy", func() error {
		answer, err := client.UploadPartCopy(ctx, &s3.UploadPartCopyInput{
			Bucket: other, Key: aws.String("em-partes"), UploadId: uploadID, PartNumber: aws.Int32(2),
			CopySource: aws.String("matriz-origem/digitos"), CopySourceRange: aws.String("bytes=0-3"),
		})
		if err != nil {
			return err
		}
		parts = append(parts, types.CompletedPart{PartNumber: aws.Int32(2), ETag: answer.CopyPartResult.ETag, ChecksumCRC32: answer.CopyPartResult.ChecksumCRC32})
		return nil
	})
	r.check(t, "ListParts", func() error {
		answer, err := client.ListParts(ctx, &s3.ListPartsInput{Bucket: other, Key: aws.String("em-partes"), UploadId: uploadID})
		if err != nil {
			return err
		}
		return expect(len(answer.Parts) == 2 && aws.ToInt64(answer.Parts[0].Size) == partSize, "%d partes", len(answer.Parts))
	})
	r.check(t, "ListMultipartUploads", func() error {
		answer, err := client.ListMultipartUploads(ctx, &s3.ListMultipartUploadsInput{Bucket: other})
		if err != nil {
			return err
		}
		return expect(len(answer.Uploads) == 1 && aws.ToString(answer.Uploads[0].UploadId) == aws.ToString(uploadID), "%d envios", len(answer.Uploads))
	})
	r.check(t, "CompleteMultipartUpload", func() error {
		answer, err := client.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{
			Bucket: other, Key: aws.String("em-partes"), UploadId: uploadID, MultipartUpload: &types.CompletedMultipartUpload{Parts: parts},
		})
		if err != nil {
			return err
		}
		if !strings.HasSuffix(aws.ToString(answer.ETag), `-2"`) {
			return fmt.Errorf("ETag %s", aws.ToString(answer.ETag))
		}
		return wantContent(other, "em-partes", string(part)+"1234")
	})
	r.check(t, "AbortMultipartUpload", func() error {
		created, err := client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{Bucket: other, Key: aws.String("abortado")})
		if err != nil {
			return err
		}
		if _, err := client.AbortMultipartUpload(ctx, &s3.AbortMultipartUploadInput{Bucket: other, Key: aws.String("abortado"), UploadId: created.UploadId}); err != nil {
			return err
		}
		_, err = client.ListParts(ctx, &s3.ListPartsInput{Bucket: other, Key: aws.String("abortado"), UploadId: created.UploadId})
		return codeIs(err, "NoSuchUpload")
	})
	r.check(t, "envio de 64 MiB em partes pela ferramenta do cliente", func() error {
		content := randomContent(t, 64<<20)
		uploaded, err := manager.NewUploader(client).Upload(ctx, &s3.PutObjectInput{Bucket: other, Key: aws.String("grande"), Body: bytes.NewReader(content)})
		if err != nil {
			return err
		}
		if !strings.HasSuffix(aws.ToString(uploaded.ETag), `-13"`) {
			return fmt.Errorf("ETag %s", aws.ToString(uploaded.ETag))
		}
		received := manager.NewWriteAtBuffer(nil)
		if _, err := manager.NewDownloader(client).Download(ctx, received, &s3.GetObjectInput{Bucket: other, Key: aws.String("grande")}); err != nil {
			return err
		}
		return expect(bytes.Equal(received.Bytes(), content), "o download devolveu outro conteúdo")
	})

	presigner := s3.NewPresignClient(client)
	signedGet := func(key string) (string, error) {
		signed, err := presigner.PresignGetObject(ctx, &s3.GetObjectInput{Bucket: bucket, Key: aws.String(key)})
		if err != nil {
			return "", err
		}
		return signed.URL, nil
	}
	signedPut := func(key string) (string, error) {
		signed, err := presigner.PresignPutObject(ctx, &s3.PutObjectInput{Bucket: bucket, Key: aws.String(key)})
		if err != nil {
			return "", err
		}
		return signed.URL, nil
	}
	wantSigned := func(url, content string) error {
		status, body, err := curl(r, url)
		if err != nil {
			return err
		}
		return expect(status == "200" && body == content, "GET assinado = %s %.200s", status, body)
	}
	sendSigned := func(url, content string) error {
		status, body, err := curl(r, "--request", "PUT", "--data-binary", content, url)
		if err != nil {
			return err
		}
		return expect(status == "200", "PUT assinado = %s %.200s", status, body)
	}
	r.check(t, "URL assinada de GET", func() error {
		url, err := signedGet("doc.txt")
		if err != nil {
			return err
		}
		if err := wantSigned(url, text); err != nil {
			return err
		}
		status, _, err := curl(r, strings.Replace(url, "doc.txt", "outro", 1))
		if err != nil {
			return err
		}
		return expect(status == "403", "URL adulterada = %s", status)
	})
	r.check(t, "URL assinada de PUT", func() error {
		url, err := signedPut("assinado")
		if err != nil {
			return err
		}
		if err := sendSigned(url, "enviado sem credencial"); err != nil {
			return err
		}
		return wantContent(bucket, "assinado", "enviado sem credencial")
	})
	r.check(t, "URL assinada com //, /./ e /../", func() error {
		for _, key := range literalKeys {
			url, err := signedPut(key)
			if err != nil {
				return err
			}
			if err := sendSigned(url, "assinado "+key); err != nil {
				return fmt.Errorf("%s: %w", key, err)
			}
			url, err = signedGet(key)
			if err != nil {
				return err
			}
			if err := wantSigned(url, "assinado "+key); err != nil {
				return fmt.Errorf("%s: %w", key, err)
			}
		}
		return wantContent(bucket, "b", "b")
	})

	r.check(t, "operação fora da v1 responde NotImplemented", func() error {
		_, err := client.GetBucketPolicy(ctx, &s3.GetBucketPolicyInput{Bucket: bucket})
		return codeIs(err, "NotImplemented")
	})
	r.check(t, "DeleteObject", func() error {
		if _, err := client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: lists, Key: aws.String("z")}); err != nil {
			return err
		}
		_, err := get(lists, "z", "")
		return codeIs(err, "NoSuchKey")
	})
	r.check(t, "DeleteObjects", func() error {
		identifiers := []types.ObjectIdentifier{}
		for _, key := range listed[:4] {
			identifiers = append(identifiers, types.ObjectIdentifier{Key: aws.String(key)})
		}
		answer, err := client.DeleteObjects(ctx, &s3.DeleteObjectsInput{Bucket: lists, Delete: &types.Delete{Objects: identifiers}})
		if err != nil {
			return err
		}
		keys, err := keysOf(lists)
		if err != nil {
			return err
		}
		return expect(len(answer.Deleted) == 4 && len(keys) == 0, "%d apagados, sobrou %q", len(answer.Deleted), keys)
	})
	r.check(t, "DeleteBucket", func() error {
		_, err := client.DeleteBucket(ctx, &s3.DeleteBucketInput{Bucket: bucket})
		if err := codeIs(err, "BucketNotEmpty"); err != nil {
			return err
		}
		_, err = client.DeleteBucket(ctx, &s3.DeleteBucketInput{Bucket: lists})
		return err
	})
	r.check(t, "estilo de endereço conferido nas requisições", func() error {
		wrong := recorder.wrongStyle(r.style)
		return expect(wrong == "", "host fora do estilo: %s", wrong)
	})
}

func moduleVersion(t *testing.T, module string) string {
	t.Helper()
	output, err := exec.Command("go", "list", "-m", "-f", "{{.Version}}", module).Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(output))
}
