package compat

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

func copyObject(client *s3.Client, source, key string, change func(input *s3.CopyObjectInput)) (*s3.CopyObjectOutput, error) {
	input := &s3.CopyObjectInput{Bucket: aws.String(bucketName), Key: aws.String(key), CopySource: aws.String(source)}
	if change != nil {
		change(input)
	}
	return client.CopyObject(context.Background(), input)
}

func TestCopiaObjeto(t *testing.T) {
	const special = "pasta/a//b + %é ?x=1.txt"
	ctx := context.Background()
	server := StartServer(t, ServerOptions{})
	client := server.Client()
	createBucket(t, client)
	if _, err := client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String("origem")}); err != nil {
		t.Fatal(err)
	}
	content := randomContent(t, 3<<20+5)
	sent, err := client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String("origem"), Key: aws.String(special), Body: strings.NewReader(string(content)), ContentType: aws.String("text/plain"), Metadata: map[string]string{"dono": "a"},
	})
	if err != nil {
		t.Fatal(err)
	}
	source := "origem/" + url.PathEscape(special)

	copied, err := copyObject(client, source, "kept", nil)
	if err != nil {
		t.Fatal(err)
	}
	if *copied.CopyObjectResult.ETag != *sent.ETag || aws.ToString(copied.CopyObjectResult.ChecksumCRC32) != aws.ToString(sent.ChecksumCRC32) || copied.CopyObjectResult.LastModified == nil {
		t.Errorf("resultado = %+v, enviado %s %s", copied.CopyObjectResult, *sent.ETag, aws.ToString(sent.ChecksumCRC32))
	}
	wantObject(t, client, "kept", content)
	head, err := client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(bucketName), Key: aws.String("kept")})
	if err != nil || *head.ContentType != "text/plain" || head.Metadata["dono"] != "a" {
		t.Errorf("metadados copiados = %+v, %v", head, err)
	}

	if _, err := copyObject(client, source, "replaced", func(input *s3.CopyObjectInput) {
		input.MetadataDirective, input.Metadata, input.ContentType = types.MetadataDirectiveReplace, map[string]string{"novo": "b"}, aws.String("text/html")
	}); err != nil {
		t.Fatal(err)
	}
	head, err = client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(bucketName), Key: aws.String("replaced")})
	if err != nil || *head.ContentType != "text/html" || head.Metadata["novo"] != "b" || head.Metadata["dono"] != "" {
		t.Errorf("metadados trocados = %+v, %v", head, err)
	}

	_, err = copyObject(client, source, "z", func(input *s3.CopyObjectInput) { input.CopySourceIfMatch = aws.String(`"outro"`) })
	wantStatus(t, err, http.StatusPreconditionFailed)
	_, err = copyObject(client, "origem/inexistente", "z", nil)
	wantCode(t, err, "NoSuchKey")
	_, err = copyObject(client, "sem-esse-bucket/k", "z", nil)
	wantCode(t, err, "NoSuchBucket")
}

func TestCopiaDeVersao(t *testing.T) {
	server := StartServer(t, ServerOptions{})
	client := server.Client()
	createBucket(t, client)
	setVersioning(t, client, types.BucketVersioningStatusEnabled)
	first := putVersion(t, client, "k", "um")
	putVersion(t, client, "k", "dois")
	restored, err := copyObject(client, bucketName+"/k?versionId="+first, "k", nil)
	if err != nil {
		t.Fatal(err)
	}
	if aws.ToString(restored.CopySourceVersionId) != first || aws.ToString(restored.VersionId) == first {
		t.Errorf("versões = %s de %s", aws.ToString(restored.VersionId), aws.ToString(restored.CopySourceVersionId))
	}
	wantObject(t, client, "k", []byte("um"))
	marker := *deleteVersion(t, client, "k", "").VersionId
	_, err = copyObject(client, bucketName+"/k", "z", nil)
	wantCode(t, err, "NoSuchKey")
	_, err = copyObject(client, bucketName+"/k?versionId="+marker, "z", nil)
	wantCode(t, err, "InvalidRequest")
}

func TestCopiaEmPartes(t *testing.T) {
	server := StartServer(t, ServerOptions{})
	client := server.Client()
	createBucket(t, client)
	content := randomContent(t, 2*partSize+123)
	putObject(t, client, "origem", content)
	uploadID := createUpload(t, client, "destino", nil)
	copyPart := func(number int32, byteRange string) (*s3.UploadPartCopyOutput, error) {
		return client.UploadPartCopy(context.Background(), &s3.UploadPartCopyInput{
			Bucket: aws.String(bucketName), Key: aws.String("destino"), UploadId: aws.String(uploadID), PartNumber: aws.Int32(number),
			CopySource: aws.String(bucketName + "/origem"), CopySourceRange: aws.String(byteRange),
		})
	}
	_, err := copyPart(1, "bytes=0-99999999")
	wantCode(t, err, "InvalidArgument")
	parts := []types.CompletedPart{}
	for position, byteRange := range []string{"bytes=100-6000099", "bytes=6000100-10485882"} {
		number := int32(position + 1)
		copied, err := copyPart(number, byteRange)
		if err != nil {
			t.Fatal(err)
		}
		parts = append(parts, types.CompletedPart{PartNumber: aws.Int32(number), ETag: copied.CopyPartResult.ETag, ChecksumCRC32: copied.CopyPartResult.ChecksumCRC32})
	}
	if _, err := completeUpload(client, "destino", uploadID, parts...); err != nil {
		t.Fatal(err)
	}
	wantObject(t, client, "destino", content[100:])

	// A cópia de um objeto em partes vira um segmento só, com o MD5 do conteúdo.
	copied, err := copyObject(client, bucketName+"/destino", "inteiro", nil)
	if err != nil || strings.Contains(*copied.CopyObjectResult.ETag, "-") || copied.CopyObjectResult.ChecksumType == types.ChecksumTypeComposite {
		t.Errorf("cópia = %+v, %v", copied, err)
	}
	wantObject(t, client, "inteiro", content[100:])
}

func TestCopiaDeCorrompido(t *testing.T) {
	server := StartServer(t, ServerOptions{})
	client := server.Client(withoutRetry)
	createBucket(t, client)
	putObject(t, client, "k", randomContent(t, 3<<20))
	path := filesIn(t, filepath.Join(server.Data, "seg"))[0]
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)-100] ^= 1
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = copyObject(client, bucketName+"/k", "z", nil)
	wantStatus(t, err, http.StatusInternalServerError)
	if keys := listKeys(t, client); !slices.Equal(keys, []string{"k"}) {
		t.Errorf("chaves = %q", keys)
	}
	if got := segmentCount(t, server); got != 1 {
		t.Errorf("%d segmentos", got)
	}
}

// TestCopiaConcorrente copia uma chave que é sobrescrita sem parar: a cópia é sempre de uma versão
// inteira, e a corrida não vira erro.
func TestCopiaConcorrente(t *testing.T) {
	server := StartServer(t, ServerOptions{})
	client := server.Client(withoutRetry)
	createBucket(t, client)
	contents := [][]byte{[]byte(strings.Repeat("a", 2<<20)), []byte(strings.Repeat("b", 2<<20))}
	putObject(t, client, "k", contents[0])
	stop, stopped := make(chan struct{}), make(chan error, 1)
	go func() {
		var failures error
		defer func() { stopped <- failures }()
		for number := 1; ; number++ {
			select {
			case <-stop:
				return
			default:
			}
			_, err := client.PutObject(context.Background(), &s3.PutObjectInput{Bucket: aws.String(bucketName), Key: aws.String("k"), Body: strings.NewReader(string(contents[number%2]))})
			failures = errors.Join(failures, err)
		}
	}()
	for range 40 {
		if _, err := copyObject(client, bucketName+"/k", "copia", nil); err != nil {
			t.Error(err)
			break
		}
		got, err := get(client, "copia", "")
		if err != nil || string(got) != string(contents[0]) && string(got) != string(contents[1]) {
			t.Errorf("a cópia misturou versões: %d bytes, %v", len(got), err)
		}
	}
	close(stop)
	if err := <-stopped; err != nil {
		t.Error(err)
	}
	if strings.Contains(server.Log(), markedLog) {
		t.Error("a corrida marcou uma versão como corrompida")
	}
}
