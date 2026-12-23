package compat

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// putMany grava com vários escritores: o índice junta os fsync e 2500 objetos levam segundos.
func putMany(t *testing.T, client *s3.Client, keys []string) {
	t.Helper()
	pending := make(chan string)
	var group sync.WaitGroup
	for range 16 {
		group.Go(func() {
			for key := range pending {
				_, err := client.PutObject(context.Background(), &s3.PutObjectInput{Bucket: aws.String(bucketName), Key: aws.String(key), Body: strings.NewReader("x")})
				if err != nil {
					t.Error(err)
				}
			}
		})
	}
	for _, key := range keys {
		pending <- key
	}
	close(pending)
	group.Wait()
	if t.Failed() {
		t.FailNow()
	}
}

// page é o que as duas versões de ListObjects devolvem em comum.
type page struct {
	keys     []string
	prefixes []string
	next     string
}

type lister func(t *testing.T, prefix, delimiter, next string, limit int32) page

func listerV2(client *s3.Client) lister {
	return func(t *testing.T, prefix, delimiter, next string, limit int32) page {
		t.Helper()
		input := &s3.ListObjectsV2Input{Bucket: aws.String(bucketName), Prefix: aws.String(prefix), Delimiter: aws.String(delimiter), MaxKeys: aws.Int32(limit)}
		if next != "" {
			input.ContinuationToken = aws.String(next)
		}
		answer, err := client.ListObjectsV2(context.Background(), input)
		if err != nil {
			t.Fatal(err)
		}
		if got := int(aws.ToInt32(answer.KeyCount)); got != len(answer.Contents)+len(answer.CommonPrefixes) {
			t.Errorf("KeyCount = %d com %d chaves e %d prefixos", got, len(answer.Contents), len(answer.CommonPrefixes))
		}
		if aws.ToBool(answer.IsTruncated) != (answer.NextContinuationToken != nil) {
			t.Errorf("IsTruncated = %v, token %v", aws.ToBool(answer.IsTruncated), answer.NextContinuationToken)
		}
		return toPage(answer.Contents, answer.CommonPrefixes, aws.ToString(answer.NextContinuationToken))
	}
}

func listerV1(client *s3.Client) lister {
	return func(t *testing.T, prefix, delimiter, next string, limit int32) page {
		t.Helper()
		input := &s3.ListObjectsInput{Bucket: aws.String(bucketName), Prefix: aws.String(prefix), Delimiter: aws.String(delimiter), MaxKeys: aws.Int32(limit)}
		if next != "" {
			input.Marker = aws.String(next)
		}
		answer, err := client.ListObjects(context.Background(), input)
		if err != nil {
			t.Fatal(err)
		}
		result := toPage(answer.Contents, answer.CommonPrefixes, aws.ToString(answer.NextMarker))
		if aws.ToBool(answer.IsTruncated) && result.next == "" {
			if delimiter != "" {
				t.Error("página cortada com delimitador e sem NextMarker")
			}
			result.next = result.keys[len(result.keys)-1]
		}
		return result
	}
}

func toPage(contents []types.Object, prefixes []types.CommonPrefix, next string) page {
	result := page{next: next}
	for _, object := range contents {
		result.keys = append(result.keys, *object.Key)
	}
	for _, common := range prefixes {
		result.prefixes = append(result.prefixes, *common.Prefix)
	}
	return result
}

// walk junta todas as páginas.
func walk(t *testing.T, list lister, prefix, delimiter string, limit int32) (keys, prefixes []string, pages int) {
	t.Helper()
	next := ""
	for {
		got := list(t, prefix, delimiter, next, limit)
		if len(got.keys)+len(got.prefixes) > int(limit) {
			t.Fatalf("página com %d itens, limite %d", len(got.keys)+len(got.prefixes), limit)
		}
		keys, prefixes, pages = append(keys, got.keys...), append(prefixes, got.prefixes...), pages+1
		if got.next == "" {
			return keys, prefixes, pages
		}
		if pages > 10000 {
			t.Fatal("a paginação não termina")
		}
		next = got.next
	}
}

func TestListaPaginas(t *testing.T) {
	ctx := context.Background()
	server := StartServer(t, ServerOptions{})
	client := server.Client()
	createBucket(t, client)

	keys := []string{"a//b", "a/./b", "a/../b", "a", "com espaço + é", "z"}
	for folder := range 20 {
		keys = append(keys, fmt.Sprintf("pasta%02d/x", folder), fmt.Sprintf("pasta%02d/y", folder))
	}
	for number := len(keys); number < 2500; number++ {
		keys = append(keys, fmt.Sprintf("solto-%04d", number))
	}
	putMany(t, client, keys)
	slices.Sort(keys)
	loose, folders := []string{}, []string{}
	for _, key := range keys {
		folder, _, nested := strings.Cut(key, "/")
		if !nested {
			loose = append(loose, key)
			continue
		}
		if !slices.Contains(folders, folder+"/") {
			folders = append(folders, folder+"/")
		}
	}

	for name, list := range map[string]lister{"v2": listerV2(client), "v1": listerV1(client)} {
		t.Run(name, func(t *testing.T) {
			got, prefixes, pages := walk(t, list, "", "", 1000)
			if !slices.Equal(got, keys) || len(prefixes) != 0 || pages != 3 {
				t.Errorf("sem delimitador: %d chaves em %d páginas, esperadas %d em 3", len(got), pages, len(keys))
			}
			got, prefixes, _ = walk(t, list, "", "/", 1000)
			if !slices.Equal(got, loose) || !slices.Equal(prefixes, folders) {
				t.Errorf("com delimitador: %d chaves e %q", len(got), prefixes)
			}
			// Página de um item cai dentro de cada prefixo, que não pode se repetir.
			got, prefixes, _ = walk(t, list, "a", "/", 1)
			if !slices.Equal(got, []string{"a"}) || !slices.Equal(prefixes, []string{"a/"}) {
				t.Errorf("prefixo a, um por página: %q %q", got, prefixes)
			}
			got, _, _ = walk(t, list, "a/", "", 1)
			if !slices.Equal(got, []string{"a/../b", "a/./b", "a//b"}) {
				t.Errorf("chaves literais: %q", got)
			}
			_, prefixes, _ = walk(t, list, "pasta", "/", 7)
			if !slices.Equal(prefixes, folders[1:]) {
				t.Errorf("prefixos de 7 em 7: %q", prefixes)
			}
		})
	}

	first, err := client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(bucketName)})
	if err != nil || aws.ToInt32(first.MaxKeys) != 1000 || len(first.Contents) != 1000 {
		t.Fatalf("sem max-keys: %d, %v", len(first.Contents), err)
	}
	if token := aws.ToString(first.NextContinuationToken); strings.Contains(token, keys[999]) {
		t.Errorf("o token mostra a chave: %q", token)
	}
	if _, err := client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(bucketName), Key: first.Contents[999].Key}); err != nil {
		t.Fatal(err)
	}
	second, err := client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(bucketName), ContinuationToken: first.NextContinuationToken})
	if err != nil || len(second.Contents) != 1000 || *second.Contents[0].Key != keys[1000] {
		t.Errorf("depois de apagar a última chave devolvida: %v", err)
	}

	after, err := client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(bucketName), StartAfter: aws.String(keys[len(keys)-3]), FetchOwner: aws.Bool(true)})
	if err != nil || len(after.Contents) != 2 || *after.Contents[0].Key != keys[len(keys)-2] || after.Contents[0].Owner == nil {
		t.Errorf("start-after = %+v, %v", after.Contents, err)
	}
	none, err := client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(bucketName), MaxKeys: aws.Int32(0)})
	if err != nil || len(none.Contents) != 0 || aws.ToBool(none.IsTruncated) {
		t.Errorf("max-keys=0: %+v, %v", none, err)
	}
	_, err = client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(bucketName), ContinuationToken: aws.String("não é token")})
	wantCode(t, err, "InvalidArgument")
	_, err = client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(bucketName), MaxKeys: aws.Int32(-1)})
	wantCode(t, err, "InvalidArgument")

	encoded, err := client.ListObjects(ctx, &s3.ListObjectsInput{Bucket: aws.String(bucketName), Prefix: aws.String("com "), EncodingType: types.EncodingTypeUrl})
	if err != nil || len(encoded.Contents) != 1 || *encoded.Contents[0].Key != "com%20espa%C3%A7o%20%2B%20%C3%A9" {
		t.Errorf("encoding-type=url: %+v, %v", encoded, err)
	}
}
