package compat

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

const bucketName = "fio"

func createBucket(t *testing.T, client *s3.Client) {
	t.Helper()
	if _, err := client.CreateBucket(context.Background(), &s3.CreateBucketInput{Bucket: aws.String(bucketName)}); err != nil {
		t.Fatal(err)
	}
}

func putObject(t *testing.T, client *s3.Client, key string, content []byte) {
	t.Helper()
	_, err := client.PutObject(context.Background(), &s3.PutObjectInput{
		Bucket: aws.String(bucketName),
		Key:    aws.String(key),
		Body:   bytes.NewReader(content),
	})
	if err != nil {
		t.Fatalf("PutObject %q: %v", key, err)
	}
}

func wantObject(t *testing.T, client *s3.Client, key string, content []byte) {
	t.Helper()
	answer, err := client.GetObject(context.Background(), &s3.GetObjectInput{Bucket: aws.String(bucketName), Key: aws.String(key)})
	if err != nil {
		t.Fatalf("GetObject %q: %v", key, err)
	}
	defer answer.Body.Close()
	received, err := io.ReadAll(answer.Body)
	if err != nil || !bytes.Equal(received, content) {
		t.Errorf("GetObject %q: %d bytes, %v; enviados %d", key, len(received), err, len(content))
	}
}

func listKeys(t *testing.T, client *s3.Client) []string {
	t.Helper()
	answer, err := client.ListObjectsV2(context.Background(), &s3.ListObjectsV2Input{Bucket: aws.String(bucketName)})
	if err != nil {
		t.Fatal(err)
	}
	keys := []string{}
	for _, object := range answer.Contents {
		keys = append(keys, *object.Key)
	}
	return keys
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var failure smithy.APIError
	if !errors.As(err, &failure) || failure.ErrorCode() != code {
		t.Errorf("erro = %v, esperado %s", err, code)
	}
}

func TestFio(t *testing.T) {
	ctx := context.Background()
	server := StartServer(t, ServerOptions{})
	client := server.Client()
	createBucket(t, client)

	contents := map[string][]byte{
		"vazio":             {},
		"a":                 []byte("minúscula"),
		"A":                 []byte("maiúscula"),
		"a//b":              []byte("1"),
		"a/./b":             []byte("2"),
		"a/../b":            []byte("3"),
		"a/b":               []byte("4"),
		"b":                 []byte("5"),
		"com espaço + é.md": []byte("acento"),
		"grande.bin":        randomContent(t, 3<<20+17),
	}
	for key, content := range contents {
		putObject(t, client, key, content)
	}
	algorithms := []types.ChecksumAlgorithm{
		types.ChecksumAlgorithmCrc32, types.ChecksumAlgorithmCrc32c, types.ChecksumAlgorithmCrc64nvme,
		types.ChecksumAlgorithmSha1, types.ChecksumAlgorithmSha256,
	}
	for _, algorithm := range algorithms {
		_, err := client.PutObject(ctx, &s3.PutObjectInput{
			Bucket: aws.String(bucketName), Key: aws.String("b"), Body: strings.NewReader("5"), ChecksumAlgorithm: algorithm,
		})
		if err != nil {
			t.Errorf("checksum %s: %v", algorithm, err)
		}
	}

	server.Stop()
	server.Restart()
	client = server.Client()
	for key, content := range contents {
		wantObject(t, client, key, content)
	}
	if keys := listKeys(t, client); !slices.Equal(keys, slices.Sorted(maps.Keys(contents))) {
		t.Errorf("listagem = %q", keys)
	}

	head, err := client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(bucketName), Key: aws.String("grande.bin")})
	if err != nil || *head.ContentLength != 3<<20+17 {
		t.Errorf("HeadObject = %+v, %v", head, err)
	}
	buckets, err := client.ListBuckets(ctx, &s3.ListBucketsInput{})
	if err != nil || len(buckets.Buckets) != 1 || *buckets.Buckets[0].Name != bucketName {
		t.Errorf("ListBuckets = %+v, %v", buckets, err)
	}

	_, err = client.DeleteBucket(ctx, &s3.DeleteBucketInput{Bucket: aws.String(bucketName)})
	wantCode(t, err, "BucketNotEmpty")
	for key := range contents {
		if _, err := client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(bucketName), Key: aws.String(key)}); err != nil {
			t.Fatal(err)
		}
	}
	_, err = client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(bucketName), Key: aws.String("a")})
	wantCode(t, err, "NoSuchKey")
	if _, err := client.DeleteBucket(ctx, &s3.DeleteBucketInput{Bucket: aws.String(bucketName)}); err != nil {
		t.Fatal(err)
	}
}

func TestFioAssinaturaErrada(t *testing.T) {
	server := StartServer(t, ServerOptions{})
	client := server.Client(func(options *s3.Options) {
		options.Credentials = aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			return aws.Credentials{AccessKeyID: accessKey, SecretAccessKey: "outro-segredo-qualquer"}, nil
		})
	})
	_, err := client.CreateBucket(context.Background(), &s3.CreateBucketInput{Bucket: aws.String(bucketName)})
	wantCode(t, err, "SignatureDoesNotMatch")
}

func TestFioTLSHostVirtual(t *testing.T) {
	server := StartServer(t, ServerOptions{TLS: true, Domain: "localhost", Console: true})
	client := server.Client(func(options *s3.Options) {
		options.UsePathStyle = false
		options.BaseEndpoint = aws.String(strings.Replace(server.Endpoint, "127.0.0.1", "localhost", 1))
	})
	createBucket(t, client)
	if _, err := client.HeadBucket(context.Background(), &s3.HeadBucketInput{Bucket: aws.String(bucketName)}); err != nil {
		t.Error(err)
	}
	if keys := listKeys(t, client); len(keys) != 0 {
		t.Errorf("listagem = %q", keys)
	}
}

func TestFioKill(t *testing.T) {
	server := StartServer(t, ServerOptions{})
	createBucket(t, server.Client())
	putObject(t, server.Client(), "k", []byte("confirmado"))
	server.Kill()
	server.Restart()
	wantObject(t, server.Client(), "k", []byte("confirmado"))
}

func snapshot(t *testing.T, folder string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			files[path] = "pasta"
			return err
		}
		raw, err := os.ReadFile(path)
		files[path] = string(raw)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestFioInicioRecusado(t *testing.T) {
	foreign := t.TempDir()
	if err := os.Mkdir(filepath.Join(foreign, "tmp"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"tmp/x", "notas.txt"} {
		if err := os.WriteFile(filepath.Join(foreign, name), []byte("meu"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	server := StartServer(t, ServerOptions{})
	createBucket(t, server.Client())
	putObject(t, server.Client(), "k", []byte("x"))
	server.Stop()
	withoutIndex := server.Data
	if err := os.Remove(filepath.Join(withoutIndex, "index.db")); err != nil {
		t.Fatal(err)
	}

	missing := filepath.Join(t.TempDir(), "nova")
	tests := []struct {
		name        string
		folder      string
		environment []string
		message     string
	}{
		{name: "pasta alheia", folder: foreign, environment: serverEnvironment(), message: "notas.txt"},
		{name: "sem index.db", folder: withoutIndex, environment: serverEnvironment(), message: "index.db"},
		{name: "sem chave raiz", folder: missing, environment: []string{}, message: "BLOBYARD_ROOT_ACCESS_KEY"},
		{name: "sem segredo", folder: missing, environment: []string{"BLOBYARD_ROOT_ACCESS_KEY=" + accessKey}, message: "BLOBYARD_ROOT_SECRET_KEY"},
		{name: "segredo curto", folder: missing, environment: []string{"BLOBYARD_ROOT_ACCESS_KEY=" + accessKey, "BLOBYARD_ROOT_SECRET_KEY=123456789012345"}, message: "16"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := map[string]string{}
			if tt.folder != missing {
				before = snapshot(t, tt.folder)
			}
			output, err := runBlobyard(t, tt.environment, "serve", "--data", tt.folder, "--listen", "127.0.0.1:0", "--console", "")
			if err == nil || !strings.Contains(output, tt.message) {
				t.Errorf("saída %q, %v; esperado erro com %q", output, err, tt.message)
			}
			if tt.folder != missing && !maps.Equal(before, snapshot(t, tt.folder)) {
				t.Error("a pasta mudou")
			}
		})
	}
	if _, err := os.Stat(missing); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a pasta foi criada sem chave raiz: %v", err)
	}
}

func TestFioPastaEmUso(t *testing.T) {
	server := StartServer(t, ServerOptions{})
	client := server.Client()
	createBucket(t, client)

	started := time.Now()
	output, err := runBlobyard(t, serverEnvironment(), "serve", "--data", server.Data, "--listen", "127.0.0.1:0", "--console", "")
	if err == nil || !strings.Contains(output, "pasta de dados em uso") {
		t.Errorf("saída %q, %v", output, err)
	}
	if waited := time.Since(started); waited > 2*time.Second {
		t.Errorf("o segundo processo levou %v para sair", waited)
	}
	putObject(t, client, "k", []byte("segue atendendo"))
	wantObject(t, client, "k", []byte("segue atendendo"))
}
