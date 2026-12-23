package compat

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go/logging"
)

// segmentCount conta os arquivos de dados no disco: é como se vê de fora se um segmento sobrou.
func segmentCount(t *testing.T, server *Server) int {
	t.Helper()
	count := 0
	err := filepath.WalkDir(filepath.Join(server.Data, "seg"), func(_ string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			count++
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return count
}

func responseOf(err error) (status int, header http.Header) {
	var failure *awshttp.ResponseError
	if !errors.As(err, &failure) {
		return 0, http.Header{}
	}
	return failure.HTTPStatusCode(), failure.Response.Header
}

func wantStatus(t *testing.T, err error, status int) {
	t.Helper()
	got, _ := responseOf(err)
	if status == http.StatusOK && err == nil {
		return
	}
	if got != status {
		t.Errorf("status = %d (%v), esperado %d", got, err, status)
	}
}

func TestObjetoCondicoes(t *testing.T) {
	ctx := context.Background()
	server := StartServer(t, ServerOptions{})
	client := server.Client()
	createBucket(t, client)
	put, err := client.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(bucketName), Key: aws.String("k"), Body: strings.NewReader("conteudo")})
	if err != nil {
		t.Fatal(err)
	}
	past, future := time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
	other := aws.String(`"outro"`)

	tests := []struct {
		name            string
		ifMatch         *string
		ifNoneMatch     *string
		ifModifiedSince *time.Time
		ifUnmodified    *time.Time
		status          int
	}{
		{name: "If-Match certo", ifMatch: put.ETag, status: 200},
		{name: "If-Match *", ifMatch: aws.String("*"), status: 200},
		{name: "If-Match errado", ifMatch: other, status: 412},
		{name: "If-None-Match igual", ifNoneMatch: put.ETag, status: 304},
		{name: "If-None-Match outro", ifNoneMatch: other, status: 200},
		{name: "não mudou desde", ifModifiedSince: &future, status: 304},
		{name: "mudou desde", ifModifiedSince: &past, status: 200},
		{name: "mudou depois do limite", ifUnmodified: &past, status: 412},
		{name: "não mudou depois do limite", ifUnmodified: &future, status: 200},
		{name: "If-Match vence a data", ifMatch: put.ETag, ifUnmodified: &past, status: 200},
		{name: "If-None-Match vence a data", ifNoneMatch: other, ifModifiedSince: &future, status: 200},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			answer, err := client.GetObject(ctx, &s3.GetObjectInput{
				Bucket: aws.String(bucketName), Key: aws.String("k"),
				IfMatch: tt.ifMatch, IfNoneMatch: tt.ifNoneMatch, IfModifiedSince: tt.ifModifiedSince, IfUnmodifiedSince: tt.ifUnmodified,
			})
			if err == nil {
				answer.Body.Close()
			}
			wantStatus(t, err, tt.status)
			_, err = client.HeadObject(ctx, &s3.HeadObjectInput{
				Bucket: aws.String(bucketName), Key: aws.String("k"),
				IfMatch: tt.ifMatch, IfNoneMatch: tt.ifNoneMatch, IfModifiedSince: tt.ifModifiedSince, IfUnmodifiedSince: tt.ifUnmodified,
			})
			wantStatus(t, err, tt.status)
		})
	}
}

func TestObjetoSoSeNaoExistir(t *testing.T) {
	ctx := context.Background()
	server := StartServer(t, ServerOptions{})
	client := server.Client()
	createBucket(t, client)

	create := func(key, content string) error {
		_, err := client.PutObject(ctx, &s3.PutObjectInput{
			Bucket: aws.String(bucketName), Key: aws.String(key), Body: strings.NewReader(content), IfNoneMatch: aws.String("*"),
		})
		return err
	}
	for round := range 10 {
		key := fmt.Sprintf("disputa-%d", round)
		contents := [2]string{"primeiro", "segundo"}
		var failures [2]error
		var group sync.WaitGroup
		for writer := range contents {
			group.Go(func() { failures[writer] = create(key, contents[writer]) })
		}
		group.Wait()

		winner := 0
		if failures[0] != nil {
			winner = 1
		}
		if failures[winner] != nil {
			t.Fatalf("os dois falharam: %v; %v", failures[0], failures[1])
		}
		wantCode(t, failures[1-winner], "PreconditionFailed")
		wantObject(t, client, key, []byte(contents[winner]))
		if got := segmentCount(t, server); got != round+1 {
			t.Fatalf("%d segmentos no disco, esperados %d: o do perdedor ficou", got, round+1)
		}
	}
}

func TestObjetoFaixa(t *testing.T) {
	ctx := context.Background()
	server := StartServer(t, ServerOptions{})
	client := server.Client()
	createBucket(t, client)
	putObject(t, client, "k", []byte("0123456789"))

	for wanted, expected := range map[string]string{"bytes=0-0": "0", "bytes=-1": "9", "bytes=0-1,4-5": "0123456789"} {
		answer, err := client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(bucketName), Key: aws.String("k"), Range: aws.String(wanted)})
		if err != nil {
			t.Fatalf("%s: %v", wanted, err)
		}
		received, err := io.ReadAll(answer.Body)
		answer.Body.Close()
		if err != nil || string(received) != expected {
			t.Errorf("%s = %q, %v; esperado %q", wanted, received, err, expected)
		}
	}
	_, err := client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(bucketName), Key: aws.String("k"), Range: aws.String("bytes=10-")})
	wantCode(t, err, "InvalidRange")
}

type logLines struct {
	mutex   sync.Mutex
	content bytes.Buffer
}

func (l *logLines) Logf(_ logging.Classification, format string, values ...any) {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	fmt.Fprintf(&l.content, format+"\n", values...)
}

func (l *logLines) take() string {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	defer l.content.Reset()
	return l.content.String()
}

func TestObjetoChecksumDevolvido(t *testing.T) {
	const missing = "Response has no supported checksum"
	ctx := context.Background()
	server := StartServer(t, ServerOptions{})
	log := &logLines{}
	client := server.Client(func(options *s3.Options) { options.Logger = log })
	createBucket(t, client)

	read := func(key string) *s3.GetObjectOutput {
		t.Helper()
		answer, err := client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(bucketName), Key: aws.String(key), ChecksumMode: types.ChecksumModeEnabled})
		if err != nil {
			t.Fatal(err)
		}
		defer answer.Body.Close()
		if _, err := io.ReadAll(answer.Body); err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		return answer
	}

	without := server.Client(func(options *s3.Options) {
		options.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
	})
	putObject(t, without, "sem", []byte("123456789"))
	read("sem")
	if got := log.take(); !strings.Contains(got, missing) {
		t.Fatalf("o controle não vale, o SDK não avisou: %q", got)
	}

	putObject(t, client, "crc32", []byte("123456789"))
	_, err := client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(bucketName), Key: aws.String("sha256"), Body: strings.NewReader("123456789"), ChecksumAlgorithm: types.ChecksumAlgorithmSha256,
	})
	if err != nil {
		t.Fatal(err)
	}
	log.take()
	if got := aws.ToString(read("crc32").ChecksumCRC32); got != "y/Q5Jg==" {
		t.Errorf("crc32 = %q", got)
	}
	if got := aws.ToString(read("sha256").ChecksumSHA256); got != "FeKw08M4keuw8e9gnsQZQgwg4yDOlMZfvIwzEkSOsiU=" {
		t.Errorf("sha256 = %q", got)
	}
	head, err := client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(bucketName), Key: aws.String("crc32"), ChecksumMode: types.ChecksumModeEnabled})
	if err != nil || aws.ToString(head.ChecksumCRC32) != "y/Q5Jg==" || head.ChecksumType != types.ChecksumTypeFullObject {
		t.Errorf("HeadObject = %+v, %v", head, err)
	}

	// O checksum do objeto inteiro não vale para um pedaço: o SDK recusaria a resposta.
	part, err := client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(bucketName), Key: aws.String("crc32"), Range: aws.String("bytes=0-3"), ChecksumMode: types.ChecksumModeEnabled,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer part.Body.Close()
	if received, err := io.ReadAll(part.Body); err != nil || string(received) != "1234" || part.ChecksumCRC32 != nil {
		t.Errorf("pedaço = %q, %v, checksum %v", received, err, aws.ToString(part.ChecksumCRC32))
	}
	log.take()
	read("crc32")
	if got := log.take(); strings.Contains(got, missing) {
		t.Errorf("log do SDK: %s", got)
	}
}

func TestObjetoCabecalhosDeResposta(t *testing.T) {
	ctx := context.Background()
	server := StartServer(t, ServerOptions{})
	client := server.Client()
	createBucket(t, client)
	putObject(t, client, "k", []byte("x"))

	answer, err := client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(bucketName), Key: aws.String("k"),
		ResponseContentType: aws.String("text/csv"), ResponseContentDisposition: aws.String(`attachment; filename="ação.csv"`),
		ResponseCacheControl: aws.String("no-store"), ResponseContentLanguage: aws.String("pt-BR"),
	})
	if err != nil {
		t.Fatal(err)
	}
	answer.Body.Close()
	if aws.ToString(answer.ContentType) != "text/csv" || aws.ToString(answer.CacheControl) != "no-store" || aws.ToString(answer.ContentLanguage) != "pt-BR" {
		t.Errorf("cabeçalhos = %v %v %v", aws.ToString(answer.ContentType), aws.ToString(answer.CacheControl), aws.ToString(answer.ContentLanguage))
	}
	if got := aws.ToString(answer.ContentDisposition); !strings.HasPrefix(got, "attachment") {
		t.Errorf("Content-Disposition = %q", got)
	}
}

func TestObjetoApagarVarios(t *testing.T) {
	ctx := context.Background()
	server := StartServer(t, ServerOptions{})
	client := server.Client()
	createBucket(t, client)
	keys := []string{"a", "a//b", "a/./b", "a/../b", "com espaço + & <é>", "fica"}
	for _, key := range keys {
		putObject(t, client, key, []byte(key))
	}
	identifiers := func(names ...string) []types.ObjectIdentifier {
		objects := []types.ObjectIdentifier{}
		for _, name := range names {
			objects = append(objects, types.ObjectIdentifier{Key: aws.String(name)})
		}
		return objects
	}

	answer, err := client.DeleteObjects(ctx, &s3.DeleteObjectsInput{
		Bucket: aws.String(bucketName), Delete: &types.Delete{Objects: identifiers(append(keys[:5:5], "não existe")...)},
	})
	if err != nil {
		t.Fatal(err)
	}
	deleted := []string{}
	for _, object := range answer.Deleted {
		deleted = append(deleted, aws.ToString(object.Key))
	}
	if !slices.Equal(deleted, append(keys[:5:5], "não existe")) || len(answer.Errors) != 0 {
		t.Errorf("apagados = %q, erros %+v", deleted, answer.Errors)
	}
	if got := listKeys(t, client); !slices.Equal(got, []string{"fica"}) || segmentCount(t, server) != 1 {
		t.Errorf("sobrou %q e %d segmentos", got, segmentCount(t, server))
	}

	quiet, err := client.DeleteObjects(ctx, &s3.DeleteObjectsInput{
		Bucket: aws.String(bucketName), Delete: &types.Delete{Objects: identifiers("fica"), Quiet: aws.Bool(true)},
	})
	if err != nil || len(quiet.Deleted) != 0 || len(quiet.Errors) != 0 {
		t.Errorf("quiet = %+v, %v", quiet, err)
	}

	many := make([]string, 1001)
	for number := range many {
		many[number] = fmt.Sprint(number)
	}
	_, err = client.DeleteObjects(ctx, &s3.DeleteObjectsInput{Bucket: aws.String(bucketName), Delete: &types.Delete{Objects: identifiers(many...)}})
	wantCode(t, err, "MalformedXML")
	thousand, err := client.DeleteObjects(ctx, &s3.DeleteObjectsInput{Bucket: aws.String(bucketName), Delete: &types.Delete{Objects: identifiers(many[:1000]...)}})
	if err != nil || len(thousand.Deleted) != 1000 {
		t.Fatalf("1000 chaves: %v", err)
	}
	_, err = client.DeleteObjects(ctx, &s3.DeleteObjectsInput{Bucket: aws.String("nada"), Delete: &types.Delete{Objects: identifiers("a")}})
	wantCode(t, err, "NoSuchBucket")
}

func TestObjetoACLETags(t *testing.T) {
	ctx := context.Background()
	server := StartServer(t, ServerOptions{})
	client := server.Client()
	createBucket(t, client)

	for _, acl := range []types.ObjectCannedACL{types.ObjectCannedACLPrivate, types.ObjectCannedACLPublicRead} {
		_, err := client.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(bucketName), Key: aws.String(string(acl)), Body: strings.NewReader("x"), ACL: acl})
		if err != nil {
			t.Fatal(err)
		}
		answer, err := client.GetObjectAcl(ctx, &s3.GetObjectAclInput{Bucket: aws.String(bucketName), Key: aws.String(string(acl))})
		if err != nil {
			t.Fatal(err)
		}
		wantPrivate(t, answer.Owner, answer.Grants)

		tagging, err := client.GetObjectTagging(ctx, &s3.GetObjectTaggingInput{Bucket: aws.String(bucketName), Key: aws.String(string(acl))})
		if err != nil {
			t.Fatal(err)
		}
		if len(tagging.TagSet) != 0 {
			t.Fatalf("tags = %v, quero nenhuma", tagging.TagSet)
		}

		anonymous, err := server.HTTPClient().Get(server.Endpoint + "/" + bucketName + "/" + string(acl))
		if err != nil {
			t.Fatal(err)
		}
		anonymous.Body.Close()
		if anonymous.StatusCode != http.StatusForbidden {
			t.Errorf("%s sem assinatura = %d", acl, anonymous.StatusCode)
		}
	}
	bucket, err := client.GetBucketAcl(ctx, &s3.GetBucketAclInput{Bucket: aws.String(bucketName)})
	if err != nil {
		t.Fatal(err)
	}
	wantPrivate(t, bucket.Owner, bucket.Grants)
	_, err = client.GetObjectAcl(ctx, &s3.GetObjectAclInput{Bucket: aws.String(bucketName), Key: aws.String("nada")})
	wantCode(t, err, "NoSuchKey")

	location, err := client.GetBucketLocation(ctx, &s3.GetBucketLocationInput{Bucket: aws.String(bucketName)})
	if err != nil || location.LocationConstraint != "" {
		t.Errorf("GetBucketLocation = %+v, %v", location, err)
	}
	_, err = client.GetBucketLocation(ctx, &s3.GetBucketLocationInput{Bucket: aws.String("nada")})
	wantCode(t, err, "NoSuchBucket")
}

func wantPrivate(t *testing.T, owner *types.Owner, grants []types.Grant) {
	t.Helper()
	isPrivate := owner != nil && len(grants) == 1 && grants[0].Permission == types.PermissionFullControl &&
		grants[0].Grantee != nil && grants[0].Grantee.Type == types.TypeCanonicalUser && aws.ToString(grants[0].Grantee.ID) == aws.ToString(owner.ID)
	if !isPrivate {
		t.Errorf("ACL = %+v %+v", owner, grants)
	}
}

func TestObjetoForaDaV1(t *testing.T) {
	ctx := context.Background()
	server := StartServer(t, ServerOptions{})
	client := server.Client()
	createBucket(t, client)
	putObject(t, client, "k", []byte("fica"))
	bucket, key := aws.String(bucketName), aws.String("k")

	calls := map[string]func() error{
		"PutBucketLifecycleConfiguration": func() error {
			_, err := client.PutBucketLifecycleConfiguration(ctx, &s3.PutBucketLifecycleConfigurationInput{Bucket: bucket, LifecycleConfiguration: &types.BucketLifecycleConfiguration{
				Rules: []types.LifecycleRule{{Status: types.ExpirationStatusEnabled, Expiration: &types.LifecycleExpiration{Days: aws.Int32(1)}, Filter: &types.LifecycleRuleFilter{Prefix: aws.String("")}}},
			}})
			return err
		},
		"GetBucketPolicy": func() error {
			_, err := client.GetBucketPolicy(ctx, &s3.GetBucketPolicyInput{Bucket: bucket})
			return err
		},
		"GetBucketCors": func() error { _, err := client.GetBucketCors(ctx, &s3.GetBucketCorsInput{Bucket: bucket}); return err },
		"GetBucketEncryption": func() error {
			_, err := client.GetBucketEncryption(ctx, &s3.GetBucketEncryptionInput{Bucket: bucket})
			return err
		},
		"PutObjectTagging": func() error {
			_, err := client.PutObjectTagging(ctx, &s3.PutObjectTaggingInput{Bucket: bucket, Key: key, Tagging: &types.Tagging{TagSet: []types.Tag{{Key: aws.String("a"), Value: aws.String("b")}}}})
			return err
		},
		"PutObjectAcl": func() error {
			_, err := client.PutObjectAcl(ctx, &s3.PutObjectAclInput{Bucket: bucket, Key: key, ACL: types.ObjectCannedACLPublicRead})
			return err
		},
		"GetObjectLockConfiguration": func() error {
			_, err := client.GetObjectLockConfiguration(ctx, &s3.GetObjectLockConfigurationInput{Bucket: bucket})
			return err
		},
		"DeleteObject com If-Match": func() error {
			_, err := client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: bucket, Key: key, IfMatch: aws.String(`"outro"`)})
			return err
		},
		"DeleteObjects com ETag": func() error {
			answer, err := client.DeleteObjects(ctx, &s3.DeleteObjectsInput{Bucket: bucket, Delete: &types.Delete{Objects: []types.ObjectIdentifier{{Key: key, ETag: aws.String(`"outro"`)}}}})
			if err == nil && len(answer.Errors) == 1 && aws.ToString(answer.Errors[0].Code) == "NotImplemented" {
				return errRefusedKey
			}
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			if err := call(); !errors.Is(err, errRefusedKey) {
				wantCode(t, err, "NotImplemented")
			}
		})
	}
	wantObject(t, client, "k", []byte("fica"))
}

var errRefusedKey = errors.New("chave recusada dentro do XML")
