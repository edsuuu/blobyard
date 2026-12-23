package compat

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// consoleSession entra no console como uma pessoa: é o único caminho de fora para criar chave extra.
type consoleSession struct {
	t      *testing.T
	base   string
	client *http.Client
	csrf   string
}

func openConsole(t *testing.T, server *Server) *consoleSession {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	session := &consoleSession{t: t, base: "http://" + server.ConsoleAddress, client: &http.Client{Jar: jar}, csrf: "login"}
	var answer struct{ CSRF string }
	session.call(http.StatusOK, "POST", "/api/session", map[string]string{"accessKey": accessKey, "secretKey": secretKey}, &answer)
	session.csrf = answer.CSRF
	return session
}

func (c *consoleSession) call(status int, method, path string, body, answer any) {
	c.t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		c.t.Fatal(err)
	}
	request, err := http.NewRequest(method, c.base+path, bytes.NewReader(raw))
	if err != nil {
		c.t.Fatal(err)
	}
	request.Header.Set("X-Blobyard-CSRF", c.csrf)
	response, err := c.client.Do(request)
	if err != nil {
		c.t.Fatal(err)
	}
	defer response.Body.Close()
	content, err := io.ReadAll(response.Body)
	if err != nil {
		c.t.Fatal(err)
	}
	if response.StatusCode != status {
		c.t.Fatalf("%s %s = %d %s, esperado %d", method, path, response.StatusCode, content, status)
	}
	if answer == nil {
		return
	}
	if err := json.Unmarshal(content, answer); err != nil {
		c.t.Fatalf("%s %s: %v: %s", method, path, err, content)
	}
}

type extraKey struct {
	AccessKey string
	Secret    string
}

func (c *consoleSession) createKey(bucket string, isReadOnly bool) extraKey {
	c.t.Helper()
	var created extraKey
	c.call(http.StatusCreated, "POST", "/api/keys", map[string]any{"buckets": []string{bucket}, "readOnly": isReadOnly}, &created)
	return created
}

func as(server *Server, key extraKey) *s3.Client {
	return server.Client(func(options *s3.Options) {
		options.Credentials = credentials.NewStaticCredentialsProvider(key.AccessKey, key.Secret, "")
		options.RetryMaxAttempts = 1
	})
}

// HEAD não tem corpo, então o SDK só traz o status.
func wantDenied(t *testing.T, operation string, err error) {
	t.Helper()
	if status, _ := responseOf(err); status != http.StatusForbidden {
		t.Errorf("%s: status %d (%v), esperado 403 AccessDenied", operation, status, err)
		return
	}
	if !strings.HasPrefix(operation, "Head") && !strings.Contains(err.Error(), "AccessDenied") {
		t.Errorf("%s: %v, esperado AccessDenied", operation, err)
	}
}

func TestChaves(t *testing.T) {
	const own, other = "da-chave", "de-outro"
	ctx := context.Background()
	server := StartServer(t, ServerOptions{Console: true})
	root := server.Client()
	for _, bucket := range []string{own, other} {
		if _, err := root.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String(bucket)}); err != nil {
			t.Fatal(err)
		}
		if _, err := root.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(bucket), Key: aws.String("segredo"), Body: strings.NewReader("conteúdo de " + bucket)}); err != nil {
			t.Fatal(err)
		}
	}
	console := openConsole(t, server)
	writerKey := console.createKey(own, false)
	readerKey := console.createKey(own, true)
	writer, reader := as(server, writerKey), as(server, readerKey)

	for name, client := range map[string]*s3.Client{"rw": writer, "ro": reader} {
		t.Run(name+" não alcança o bucket alheio", func(t *testing.T) {
			_, err := client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(other)})
			wantDenied(t, "ListObjectsV2", err)
			_, err = client.ListObjectVersions(ctx, &s3.ListObjectVersionsInput{Bucket: aws.String(other)})
			wantDenied(t, "ListObjectVersions", err)
			_, err = client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(other), Key: aws.String("segredo")})
			wantDenied(t, "GetObject", err)
			_, err = client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(other), Key: aws.String("segredo")})
			wantDenied(t, "HeadObject", err)
			buckets, err := client.ListBuckets(ctx, &s3.ListBucketsInput{})
			if err != nil {
				t.Fatal(err)
			}
			if len(buckets.Buckets) != 1 || *buckets.Buckets[0].Name != own {
				t.Errorf("ListBuckets = %+v", buckets.Buckets)
			}
			if _, err := client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(own), Key: aws.String("segredo")}); err != nil {
				t.Errorf("leitura no próprio bucket: %v", err)
			}
		})
	}

	t.Run("ro não escreve nem apaga", func(t *testing.T) {
		_, err := reader.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(own), Key: aws.String("novo"), Body: strings.NewReader("x")})
		wantDenied(t, "PutObject", err)
		_, err = reader.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(own), Key: aws.String("segredo")})
		wantDenied(t, "DeleteObject", err)
		_, err = reader.DeleteObjects(ctx, &s3.DeleteObjectsInput{Bucket: aws.String(own), Delete: &types.Delete{Objects: []types.ObjectIdentifier{{Key: aws.String("segredo")}}}})
		wantDenied(t, "DeleteObjects", err)
		_, err = reader.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{Bucket: aws.String(own), Key: aws.String("novo")})
		wantDenied(t, "CreateMultipartUpload", err)
		_, err = reader.DeleteBucket(ctx, &s3.DeleteBucketInput{Bucket: aws.String(own)})
		wantDenied(t, "DeleteBucket", err)
		_, err = reader.CopyObject(ctx, &s3.CopyObjectInput{Bucket: aws.String(own), Key: aws.String("novo"), CopySource: aws.String(own + "/segredo")})
		wantDenied(t, "CopyObject", err)
	})

	t.Run("cópia exige leitura na origem", func(t *testing.T) {
		if _, err := writer.CopyObject(ctx, &s3.CopyObjectInput{Bucket: aws.String(own), Key: aws.String("copia"), CopySource: aws.String(own + "/segredo")}); err != nil {
			t.Fatalf("cópia dentro do próprio bucket: %v", err)
		}
		_, err := writer.CopyObject(ctx, &s3.CopyObjectInput{Bucket: aws.String(own), Key: aws.String("roubado"), CopySource: aws.String(other + "/segredo")})
		wantDenied(t, "CopyObject", err)

		upload, err := writer.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{Bucket: aws.String(own), Key: aws.String("roubado")})
		if err != nil {
			t.Fatal(err)
		}
		_, err = writer.UploadPartCopy(ctx, &s3.UploadPartCopyInput{
			Bucket: aws.String(own), Key: aws.String("roubado"), UploadId: upload.UploadId, PartNumber: aws.Int32(1), CopySource: aws.String(other + "/segredo"),
		})
		wantDenied(t, "UploadPartCopy", err)
		parts, err := root.ListParts(ctx, &s3.ListPartsInput{Bucket: aws.String(own), Key: aws.String("roubado"), UploadId: upload.UploadId})
		if err != nil || len(parts.Parts) != 0 {
			t.Errorf("partes depois da cópia recusada = %+v, %v", parts, err)
		}
		listed, err := root.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(own)})
		if err != nil {
			t.Fatal(err)
		}
		names := []string{}
		for _, object := range listed.Contents {
			names = append(names, *object.Key)
		}
		if !slices.Equal(names, []string{"copia", "segredo"}) {
			t.Errorf("objetos no destino = %v", names)
		}
	})

	t.Run("revogada para na requisição seguinte", func(t *testing.T) {
		if _, err := writer.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(own)}); err != nil {
			t.Fatal(err)
		}
		console.call(http.StatusNoContent, "DELETE", "/api/keys/"+writerKey.AccessKey, nil, nil)
		_, err := writer.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(own)})
		wantCode(t, err, "InvalidAccessKeyId")
		if _, err := reader.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(own)}); err != nil {
			t.Errorf("a outra chave parou junto: %v", err)
		}
	})
}
