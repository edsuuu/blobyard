package compat

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

func setVersioning(t *testing.T, client *s3.Client, status types.BucketVersioningStatus) {
	t.Helper()
	_, err := client.PutBucketVersioning(context.Background(), &s3.PutBucketVersioningInput{
		Bucket: aws.String(bucketName), VersioningConfiguration: &types.VersioningConfiguration{Status: status},
	})
	if err != nil {
		t.Fatal(err)
	}
	answer, err := client.GetBucketVersioning(context.Background(), &s3.GetBucketVersioningInput{Bucket: aws.String(bucketName)})
	if err != nil || answer.Status != status {
		t.Fatalf("GetBucketVersioning = %+v, %v; esperado %s", answer, err, status)
	}
}

func putVersion(t *testing.T, client *s3.Client, key, content string) string {
	t.Helper()
	answer, err := client.PutObject(context.Background(), &s3.PutObjectInput{Bucket: aws.String(bucketName), Key: aws.String(key), Body: strings.NewReader(content)})
	if err != nil {
		t.Fatal(err)
	}
	return aws.ToString(answer.VersionId)
}

func wantVersion(t *testing.T, client *s3.Client, key, id, content string) {
	t.Helper()
	answer, err := client.GetObject(context.Background(), &s3.GetObjectInput{Bucket: aws.String(bucketName), Key: aws.String(key), VersionId: aws.String(id)})
	if err != nil {
		t.Fatalf("%s versão %s: %v", key, id, err)
	}
	defer answer.Body.Close()
	received, err := io.ReadAll(answer.Body)
	if err != nil || string(received) != content || aws.ToString(answer.VersionId) != id {
		t.Errorf("%s versão %s = %q (%s), %v; esperado %q", key, id, received, aws.ToString(answer.VersionId), err, content)
	}
}

func deleteVersion(t *testing.T, client *s3.Client, key, id string) *s3.DeleteObjectOutput {
	t.Helper()
	input := &s3.DeleteObjectInput{Bucket: aws.String(bucketName), Key: aws.String(key)}
	if id != "" {
		input.VersionId = aws.String(id)
	}
	answer, err := client.DeleteObject(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	return answer
}

// entry é uma linha de ListObjectVersions: chave, versão e se é a atual.
type entry struct {
	key, id          string
	isLatest, marker bool
}

// versions junta as páginas. O SDK separa versões e marcadores em duas listas, cada uma em ordem.
func versions(t *testing.T, client *s3.Client, limit int32) (objects, markers []entry, pages int) {
	t.Helper()
	input := &s3.ListObjectVersionsInput{Bucket: aws.String(bucketName), MaxKeys: aws.Int32(limit)}
	for {
		answer, err := client.ListObjectVersions(context.Background(), input)
		if err != nil {
			t.Fatal(err)
		}
		pages++
		if got := len(answer.Versions) + len(answer.DeleteMarkers); got > int(limit) || pages > 1000 {
			t.Fatalf("página %d com %d itens, limite %d", pages, got, limit)
		}
		for _, version := range answer.Versions {
			objects = append(objects, entry{key: *version.Key, id: *version.VersionId, isLatest: *version.IsLatest})
		}
		for _, marker := range answer.DeleteMarkers {
			markers = append(markers, entry{key: *marker.Key, id: *marker.VersionId, isLatest: *marker.IsLatest, marker: true})
		}
		if !aws.ToBool(answer.IsTruncated) {
			return objects, markers, pages
		}
		input.KeyMarker, input.VersionIdMarker = answer.NextKeyMarker, answer.NextVersionIdMarker
	}
}

func TestVersaoCiclo(t *testing.T) {
	ctx := context.Background()
	server := StartServer(t, ServerOptions{})
	client := server.Client()
	createBucket(t, client)

	never, err := client.GetBucketVersioning(ctx, &s3.GetBucketVersioningInput{Bucket: aws.String(bucketName)})
	if err != nil || never.Status != "" {
		t.Fatalf("bucket novo: %+v, %v", never, err)
	}
	if id := putVersion(t, client, "k", "antes"); id != "" {
		t.Errorf("sem versionamento o PUT devolveu %q", id)
	}
	setVersioning(t, client, types.BucketVersioningStatusEnabled)
	contents := []string{"um", "dois", "três"}
	ids := []string{}
	for _, content := range contents {
		ids = append(ids, putVersion(t, client, "k", content))
	}
	if slices.Contains(ids, "") || slices.Contains(ids, "null") || ids[0] == ids[1] || ids[1] == ids[2] {
		t.Fatalf("versões = %q", ids)
	}
	for number, id := range ids {
		wantVersion(t, client, "k", id, contents[number])
	}
	wantVersion(t, client, "k", "null", "antes")
	wantObject(t, client, "k", []byte("três"))

	marker := deleteVersion(t, client, "k", "")
	if !aws.ToBool(marker.DeleteMarker) || aws.ToString(marker.VersionId) == "" {
		t.Fatalf("DELETE = %+v", marker)
	}
	markerID := *marker.VersionId
	_, err = client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(bucketName), Key: aws.String("k")})
	wantCode(t, err, "NoSuchKey")
	if status, header := responseOf(err); status != 404 || header.Get("x-amz-delete-marker") != "true" || header.Get("x-amz-version-id") != markerID {
		t.Errorf("GET do apagado: %d %v", status, header)
	}
	_, err = client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(bucketName), Key: aws.String("k")})
	if status, header := responseOf(err); status != 404 || header.Get("x-amz-delete-marker") != "true" {
		t.Errorf("HEAD do apagado: %d %v", status, header)
	}
	_, err = client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(bucketName), Key: aws.String("k"), VersionId: aws.String(markerID)})
	wantCode(t, err, "MethodNotAllowed")
	if _, header := responseOf(err); header.Get("x-amz-delete-marker") != "true" {
		t.Errorf("GET do marcador: %v", header)
	}
	if got := listKeys(t, client); len(got) != 0 {
		t.Errorf("a listagem mostra o apagado: %q", got)
	}
	folders, err := client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(bucketName), Delimiter: aws.String("k")})
	if err != nil || len(folders.CommonPrefixes) != 0 {
		t.Errorf("prefixo só de apagados: %+v, %v", folders.CommonPrefixes, err)
	}
	wantVersion(t, client, "k", ids[2], "três")

	removed := deleteVersion(t, client, "k", markerID)
	if !aws.ToBool(removed.DeleteMarker) || aws.ToString(removed.VersionId) != markerID {
		t.Errorf("apagar o marcador = %+v", removed)
	}
	wantObject(t, client, "k", []byte("três"))

	before := segmentCount(t, server)
	if got := deleteVersion(t, client, "k", ids[1]); aws.ToBool(got.DeleteMarker) || aws.ToString(got.VersionId) != ids[1] {
		t.Errorf("apagar versão = %+v", got)
	}
	if got := segmentCount(t, server); got != before-1 {
		t.Errorf("%d segmentos, esperados %d", got, before-1)
	}
	_, err = client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(bucketName), Key: aws.String("k"), VersionId: aws.String(ids[1])})
	wantCode(t, err, "NoSuchVersion")
	_, err = client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(bucketName), Key: aws.String("k"), VersionId: aws.String("qualquer")})
	wantCode(t, err, "NoSuchVersion")
	deleteVersion(t, client, "k", ids[1])

	// Sobram só versões antigas e um marcador: o bucket não está vazio.
	deleteVersion(t, client, "k", "")
	_, err = client.DeleteBucket(ctx, &s3.DeleteBucketInput{Bucket: aws.String(bucketName)})
	wantCode(t, err, "BucketNotEmpty")

	answer, err := client.DeleteObjects(ctx, &s3.DeleteObjectsInput{Bucket: aws.String(bucketName), Delete: &types.Delete{
		Objects: []types.ObjectIdentifier{{Key: aws.String("k")}, {Key: aws.String("k"), VersionId: aws.String(ids[0])}},
	}})
	if err != nil || len(answer.Deleted) != 2 {
		t.Fatalf("DeleteObjects = %+v, %v", answer, err)
	}
	if first := answer.Deleted[0]; !aws.ToBool(first.DeleteMarker) || aws.ToString(first.DeleteMarkerVersionId) == "" {
		t.Errorf("sem versão: %+v", first)
	}
	if second := answer.Deleted[1]; aws.ToString(second.VersionId) != ids[0] || aws.ToBool(second.DeleteMarker) {
		t.Errorf("com versão: %+v", second)
	}
	objects, markers, _ := versions(t, client, 1000)
	for _, left := range append(objects, markers...) {
		deleteVersion(t, client, left.key, left.id)
	}
	if segmentCount(t, server) != 0 {
		t.Errorf("sobraram %d segmentos", segmentCount(t, server))
	}
	if _, err := client.DeleteBucket(ctx, &s3.DeleteBucketInput{Bucket: aws.String(bucketName)}); err != nil {
		t.Fatal(err)
	}
}

func TestVersaoSuspensa(t *testing.T) {
	server := StartServer(t, ServerOptions{})
	client := server.Client()
	createBucket(t, client)

	putVersion(t, client, "nunca", "um")
	putVersion(t, client, "nunca", "dois")
	if got := segmentCount(t, server); got != 1 {
		t.Errorf("bucket nunca versionado: %d segmentos depois de sobrescrever", got)
	}
	if got := deleteVersion(t, client, "nunca", ""); got.DeleteMarker != nil || got.VersionId != nil || segmentCount(t, server) != 0 {
		t.Errorf("DELETE sem versionamento = %+v", got)
	}

	putVersion(t, client, "k", "anterior")
	setVersioning(t, client, types.BucketVersioningStatusEnabled)
	kept := putVersion(t, client, "k", "guardada")
	setVersioning(t, client, types.BucketVersioningStatusSuspended)
	putVersion(t, client, "k", "suspensa um")
	putVersion(t, client, "k", "suspensa dois")
	wantVersion(t, client, "k", "null", "suspensa dois")
	wantVersion(t, client, "k", kept, "guardada")
	objects, markers, _ := versions(t, client, 1000)
	want := []entry{{key: "k", id: "null", isLatest: true}, {key: "k", id: kept}}
	if !slices.Equal(objects, want) || len(markers) != 0 || segmentCount(t, server) != 2 {
		t.Errorf("versões = %+v %+v, %d segmentos", objects, markers, segmentCount(t, server))
	}

	marker := deleteVersion(t, client, "k", "")
	if !aws.ToBool(marker.DeleteMarker) || aws.ToString(marker.VersionId) != "null" {
		t.Errorf("DELETE suspenso = %+v", marker)
	}
	objects, markers, _ = versions(t, client, 1000)
	if !slices.Equal(objects, []entry{{key: "k", id: kept}}) || !slices.Equal(markers, []entry{{key: "k", id: "null", isLatest: true, marker: true}}) {
		t.Errorf("versões = %+v %+v", objects, markers)
	}
	if segmentCount(t, server) != 1 {
		t.Errorf("%d segmentos", segmentCount(t, server))
	}
}

func TestVersaoLista(t *testing.T) {
	ctx := context.Background()
	server := StartServer(t, ServerOptions{})
	client := server.Client()
	createBucket(t, client)
	setVersioning(t, client, types.BucketVersioningStatusEnabled)

	keys := []string{"a/../b", "a//b", "b"}
	newestFirst := map[string][]string{}
	for number := range 4 {
		for _, key := range keys {
			id := putVersion(t, client, key, fmt.Sprint(number))
			newestFirst[key] = append([]string{id}, newestFirst[key]...)
		}
	}
	want := []entry{}
	for _, key := range keys {
		for number, id := range newestFirst[key] {
			want = append(want, entry{key: key, id: id, isLatest: number == 0})
		}
	}
	for _, limit := range []int32{1, 4, 5, 1000} {
		objects, markers, pages := versions(t, client, limit)
		if !slices.Equal(objects, want) || len(markers) != 0 || pages != (len(want)+int(limit)-1)/int(limit) {
			t.Errorf("de %d em %d: %d páginas, %+v", limit, limit, pages, objects)
		}
	}

	grouped, err := client.ListObjectVersions(ctx, &s3.ListObjectVersionsInput{Bucket: aws.String(bucketName), Delimiter: aws.String("/"), MaxKeys: aws.Int32(1)})
	if err != nil || len(grouped.CommonPrefixes) != 1 || *grouped.CommonPrefixes[0].Prefix != "a/" || aws.ToString(grouped.NextKeyMarker) != "a/" {
		t.Fatalf("com delimitador = %+v, %v", grouped, err)
	}
	rest, err := client.ListObjectVersions(ctx, &s3.ListObjectVersionsInput{Bucket: aws.String(bucketName), Delimiter: aws.String("/"), KeyMarker: grouped.NextKeyMarker})
	if err != nil || len(rest.CommonPrefixes) != 0 || len(rest.Versions) != 4 || *rest.Versions[0].Key != "b" {
		t.Errorf("depois do prefixo = %+v, %v", rest, err)
	}

	// Apagar o que a página devolveu não pode fazer a seguinte pular versões.
	input := &s3.ListObjectVersionsInput{Bucket: aws.String(bucketName), MaxKeys: aws.Int32(5)}
	for pages := 0; ; pages++ {
		answer, err := client.ListObjectVersions(ctx, input)
		if err != nil || pages > 10 {
			t.Fatalf("página %d: %v", pages, err)
		}
		for _, version := range answer.Versions {
			deleteVersion(t, client, *version.Key, *version.VersionId)
		}
		if !aws.ToBool(answer.IsTruncated) {
			break
		}
		input.KeyMarker, input.VersionIdMarker = answer.NextKeyMarker, answer.NextVersionIdMarker
	}
	if objects, _, _ := versions(t, client, 1000); len(objects) != 0 || segmentCount(t, server) != 0 {
		t.Errorf("sobraram %+v e %d segmentos", objects, segmentCount(t, server))
	}
	_, err = client.ListObjectVersions(ctx, &s3.ListObjectVersionsInput{Bucket: aws.String(bucketName), VersionIdMarker: aws.String("null")})
	wantCode(t, err, "InvalidArgument")
}
