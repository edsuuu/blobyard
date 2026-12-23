package compat

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc64"
	"io"
	"net/http"
	"regexp"
	"slices"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/s3/manager"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

const partSize = 5 << 20

func createUpload(t *testing.T, client *s3.Client, key string, change func(input *s3.CreateMultipartUploadInput)) string {
	t.Helper()
	input := &s3.CreateMultipartUploadInput{Bucket: aws.String(bucketName), Key: aws.String(key)}
	if change != nil {
		change(input)
	}
	created, err := client.CreateMultipartUpload(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	return *created.UploadId
}

func uploadPart(t *testing.T, client *s3.Client, key, uploadID string, number int32, content []byte) types.CompletedPart {
	t.Helper()
	sent, err := client.UploadPart(context.Background(), &s3.UploadPartInput{
		Bucket: aws.String(bucketName), Key: aws.String(key), UploadId: aws.String(uploadID), PartNumber: aws.Int32(number), Body: bytes.NewReader(content),
	})
	if err != nil {
		t.Fatal(err)
	}
	return types.CompletedPart{PartNumber: aws.Int32(number), ETag: sent.ETag, ChecksumCRC32: sent.ChecksumCRC32, ChecksumCRC64NVME: sent.ChecksumCRC64NVME}
}

func completeUpload(client *s3.Client, key, uploadID string, parts ...types.CompletedPart) (*s3.CompleteMultipartUploadOutput, error) {
	return client.CompleteMultipartUpload(context.Background(), &s3.CompleteMultipartUploadInput{
		Bucket: aws.String(bucketName), Key: aws.String(key), UploadId: aws.String(uploadID), MultipartUpload: &types.CompletedMultipartUpload{Parts: parts},
	})
}

func TestMultipartGerenciador(t *testing.T) {
	content := randomContent(t, 64<<20)
	for name, isTLS := range map[string]bool{"http": false, "https": true} {
		t.Run(name, func(t *testing.T) {
			server := StartServer(t, ServerOptions{TLS: isTLS})
			client := server.Client()
			createBucket(t, client)
			uploaded, err := manager.NewUploader(client).Upload(context.Background(), &s3.PutObjectInput{
				Bucket: aws.String(bucketName), Key: aws.String("grande"), Body: bytes.NewReader(content), ContentType: aws.String("video/mp4"), Metadata: map[string]string{"dono": "x"},
			})
			if err != nil {
				t.Fatal(err)
			}
			sums := []byte{}
			for part := range slices.Chunk(content, partSize) {
				sum := md5.Sum(part)
				sums = append(sums, sum[:]...)
			}
			total := md5.Sum(sums)
			if want := fmt.Sprintf("\"%s-13\"", hex.EncodeToString(total[:])); aws.ToString(uploaded.ETag) != want {
				t.Errorf("ETag = %s, esperado %s", aws.ToString(uploaded.ETag), want)
			}

			head, err := client.HeadObject(context.Background(), &s3.HeadObjectInput{Bucket: aws.String(bucketName), Key: aws.String("grande"), ChecksumMode: types.ChecksumModeEnabled})
			if err != nil {
				t.Fatal(err)
			}
			if *head.ContentLength != int64(len(content)) || *head.ContentType != "video/mp4" || head.Metadata["dono"] != "x" {
				t.Errorf("HEAD = %d bytes, %s, %v", *head.ContentLength, *head.ContentType, head.Metadata)
			}
			if head.ChecksumType != types.ChecksumTypeComposite || !regexp.MustCompile(`^.{8}-13$`).MatchString(aws.ToString(head.ChecksumCRC32)) {
				t.Errorf("checksum = %s %s", head.ChecksumType, aws.ToString(head.ChecksumCRC32))
			}
			wantObject(t, client, "grande", content)
			received := manager.NewWriteAtBuffer(nil)
			if _, err := manager.NewDownloader(client).Download(context.Background(), received, &s3.GetObjectInput{Bucket: aws.String(bucketName), Key: aws.String("grande")}); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(received.Bytes(), content) {
				t.Error("o gerenciador de download recebeu outro conteúdo")
			}
			if got := segmentCount(t, server); got != 13 {
				t.Errorf("%d segmentos no disco, esperado um por parte", got)
			}
			// A sobrescrita apaga os segmentos de todas as partes.
			putObject(t, client, "grande", []byte("x"))
			if got := segmentCount(t, server); got != 1 {
				t.Errorf("%d segmentos depois da sobrescrita", got)
			}
		})
	}
}

func TestMultipartRecusas(t *testing.T) {
	server := StartServer(t, ServerOptions{})
	client := server.Client()
	createBucket(t, client)
	putObject(t, client, "k", []byte("antigo"))
	before := segmentCount(t, server)
	uploadID := createUpload(t, client, "k", nil)
	big := randomContent(t, partSize)
	one := uploadPart(t, client, "k", uploadID, 1, big)
	old := uploadPart(t, client, "k", uploadID, 2, []byte("trocada"))
	two := uploadPart(t, client, "k", uploadID, 2, []byte("pequena"))
	three := uploadPart(t, client, "k", uploadID, 3, []byte("fim"))
	if got := segmentCount(t, server); got != before+3 {
		t.Errorf("%d segmentos, esperado %d: a parte regravada não liberou o antigo", got, before+3)
	}

	_, err := completeUpload(client, "k", uploadID, two, one)
	wantCode(t, err, "InvalidPartOrder")
	_, err = completeUpload(client, "k", uploadID, one, old)
	wantCode(t, err, "InvalidPart")
	_, err = completeUpload(client, "k", uploadID, one, types.CompletedPart{PartNumber: aws.Int32(9), ETag: one.ETag})
	wantCode(t, err, "InvalidPart")
	_, err = completeUpload(client, "k", uploadID, one, two, three)
	wantCode(t, err, "EntityTooSmall")
	_, err = completeUpload(client, "k", uploadID)
	wantCode(t, err, "MalformedXML")
	wantObject(t, client, "k", []byte("antigo"))
	_, err = client.DeleteBucket(context.Background(), &s3.DeleteBucketInput{Bucket: aws.String(bucketName)})
	wantCode(t, err, "BucketNotEmpty")

	if _, err := completeUpload(client, "k", uploadID, one, three); err != nil {
		t.Fatal(err)
	}
	wantObject(t, client, "k", slices.Concat(big, []byte("fim")))
	_, err = completeUpload(client, "k", uploadID, one, three)
	wantCode(t, err, "NoSuchUpload")
	if got := segmentCount(t, server); got != 2 {
		t.Errorf("%d segmentos depois de concluir, esperado 2", got)
	}
}

func TestMultipartAbortar(t *testing.T) {
	server := StartServer(t, ServerOptions{})
	client := server.Client()
	createBucket(t, client)
	putObject(t, client, "k", []byte("x"))
	before := segmentCount(t, server)
	uploadID := createUpload(t, client, "k", nil)
	for number := range int32(3) {
		uploadPart(t, client, "k", uploadID, number+1, randomContent(t, 1<<20))
	}
	if got := segmentCount(t, server); got != before+3 {
		t.Errorf("%d segmentos com o envio aberto", got)
	}
	abort := &s3.AbortMultipartUploadInput{Bucket: aws.String(bucketName), Key: aws.String("k"), UploadId: aws.String(uploadID)}
	if _, err := client.AbortMultipartUpload(context.Background(), abort); err != nil {
		t.Fatal(err)
	}
	if got := segmentCount(t, server); got != before {
		t.Errorf("%d segmentos depois de abortar, esperado %d", got, before)
	}
	_, err := client.AbortMultipartUpload(context.Background(), abort)
	wantCode(t, err, "NoSuchUpload")
	wantObject(t, client, "k", []byte("x"))
}

func TestMultipartChecksumInteiro(t *testing.T) {
	server := StartServer(t, ServerOptions{})
	client := server.Client()
	createBucket(t, client)
	first, last := randomContent(t, partSize+7), randomContent(t, 1<<20+1)
	whole := slices.Concat(first, last)
	sum := crc64.New(crc64.MakeTable(0x9a6c9329ac4bc9b5))
	sum.Write(whole)
	right := base64.StdEncoding.EncodeToString(sum.Sum(nil))

	uploadID := createUpload(t, client, "k", func(input *s3.CreateMultipartUploadInput) {
		input.ChecksumAlgorithm, input.ChecksumType = types.ChecksumAlgorithmCrc64nvme, types.ChecksumTypeFullObject
	})
	parts := []types.CompletedPart{}
	for position, content := range [][]byte{first, last} {
		sent, err := client.UploadPart(context.Background(), &s3.UploadPartInput{
			Bucket: aws.String(bucketName), Key: aws.String("k"), UploadId: aws.String(uploadID), PartNumber: aws.Int32(int32(position + 1)),
			Body: bytes.NewReader(content), ChecksumAlgorithm: types.ChecksumAlgorithmCrc64nvme,
		})
		if err != nil {
			t.Fatal(err)
		}
		if sent.ChecksumCRC64NVME == nil {
			t.Error("UploadPart não devolveu o checksum da parte")
		}
		parts = append(parts, types.CompletedPart{PartNumber: aws.Int32(int32(position + 1)), ETag: sent.ETag, ChecksumCRC64NVME: sent.ChecksumCRC64NVME})
	}
	finish := func(checksum string) (*s3.CompleteMultipartUploadOutput, error) {
		return client.CompleteMultipartUpload(context.Background(), &s3.CompleteMultipartUploadInput{
			Bucket: aws.String(bucketName), Key: aws.String("k"), UploadId: aws.String(uploadID), ChecksumType: types.ChecksumTypeFullObject,
			ChecksumCRC64NVME: aws.String(checksum), MpuObjectSize: aws.Int64(int64(len(whole))), MultipartUpload: &types.CompletedMultipartUpload{Parts: parts},
		})
	}
	_, err := finish("AAAAAAAAAAA=")
	wantCode(t, err, "BadDigest")
	done, err := finish(right)
	if err != nil {
		t.Fatal(err)
	}
	if aws.ToString(done.ChecksumCRC64NVME) != right || done.ChecksumType != types.ChecksumTypeFullObject {
		t.Errorf("Complete devolveu %s %s", done.ChecksumType, aws.ToString(done.ChecksumCRC64NVME))
	}

	// Com o checksum do objeto inteiro, o próprio SDK confere o corpo.
	answer, err := client.GetObject(context.Background(), &s3.GetObjectInput{Bucket: aws.String(bucketName), Key: aws.String("k"), ChecksumMode: types.ChecksumModeEnabled})
	if err != nil {
		t.Fatal(err)
	}
	defer answer.Body.Close()
	received, err := io.ReadAll(answer.Body)
	if err != nil || !bytes.Equal(received, whole) || aws.ToString(answer.ChecksumCRC64NVME) != right {
		t.Errorf("GET = %d bytes, %v, %s", len(received), err, aws.ToString(answer.ChecksumCRC64NVME))
	}
}

func TestMultipartListas(t *testing.T) {
	ctx := context.Background()
	server := StartServer(t, ServerOptions{})
	client := server.Client()
	createBucket(t, client)
	want := []string{}
	for _, key := range []string{"a", "a", "pasta/x é", "pasta/y", "z"} {
		want = append(want, createUpload(t, client, key, func(input *s3.CreateMultipartUploadInput) {
			input.ChecksumAlgorithm = types.ChecksumAlgorithmCrc32
		}))
	}
	found := []string{}
	pages := s3.NewListMultipartUploadsPaginator(client, &s3.ListMultipartUploadsInput{Bucket: aws.String(bucketName), MaxUploads: aws.Int32(2)})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, upload := range page.Uploads {
			found = append(found, *upload.UploadId)
		}
	}
	if !slices.Equal(found, want) {
		t.Errorf("envios = %q, esperado %q", found, want)
	}

	for number := range int32(5) {
		uploadPart(t, client, "z", want[4], number+1, []byte{byte(number)})
	}
	numbers := []int32{}
	parts := s3.NewListPartsPaginator(client, &s3.ListPartsInput{Bucket: aws.String(bucketName), Key: aws.String("z"), UploadId: aws.String(want[4]), MaxParts: aws.Int32(2)})
	for parts.HasMorePages() {
		page, err := parts.NextPage(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if page.ChecksumAlgorithm != types.ChecksumAlgorithmCrc32 || page.ChecksumType != types.ChecksumTypeComposite {
			t.Errorf("checksum do envio = %s %s", page.ChecksumAlgorithm, page.ChecksumType)
		}
		for _, part := range page.Parts {
			numbers = append(numbers, *part.PartNumber)
			if part.ChecksumCRC32 == nil || *part.Size != 1 {
				t.Errorf("parte %d = %+v", *part.PartNumber, part)
			}
		}
	}
	if !slices.Equal(numbers, []int32{1, 2, 3, 4, 5}) {
		t.Errorf("partes = %v", numbers)
	}
}

func TestMultipartSoSeNaoExistir(t *testing.T) {
	server := StartServer(t, ServerOptions{})
	client := server.Client()
	createBucket(t, client)
	putObject(t, client, "k", []byte("antigo"))
	uploadID := createUpload(t, client, "k", nil)
	part := uploadPart(t, client, "k", uploadID, 1, []byte("novo"))
	_, err := client.CompleteMultipartUpload(context.Background(), &s3.CompleteMultipartUploadInput{
		Bucket: aws.String(bucketName), Key: aws.String("k"), UploadId: aws.String(uploadID), IfNoneMatch: aws.String("*"), MultipartUpload: &types.CompletedMultipartUpload{Parts: []types.CompletedPart{part}},
	})
	wantStatus(t, err, http.StatusPreconditionFailed)
	wantObject(t, client, "k", []byte("antigo"))
}

// TestMultipartExpira encurta os prazos só ao reiniciar: antes disso, a verificação do primeiro início
// poderia abortar o envio no meio do teste.
func TestMultipartExpira(t *testing.T) {
	server := StartServer(t, ServerOptions{})
	client := server.Client()
	createBucket(t, client)
	putObject(t, client, "k", []byte("x"))
	uploadID := createUpload(t, client, "k", nil)
	part := uploadPart(t, client, "k", uploadID, 1, []byte("parada"))
	server.options.Flags = []string{"--scrub-interval", "1ms", "--upload-expiry", "1ms"}
	verifyNow(t, server)
	client = server.Client()
	if got := segmentCount(t, server); got != 1 {
		t.Errorf("%d segmentos depois da expiração, esperado 1", got)
	}
	_, err := completeUpload(client, "k", uploadID, part)
	wantCode(t, err, "NoSuchUpload")
	wantObject(t, client, "k", []byte("x"))
}

// TestMultipartKill derruba o servidor com o envio aberto e o conclui depois de reiniciar.
func TestMultipartKill(t *testing.T) {
	server := StartServer(t, ServerOptions{})
	client := server.Client()
	createBucket(t, client)
	uploadID := createUpload(t, client, "k", nil)
	content := randomContent(t, partSize)
	one := uploadPart(t, client, "k", uploadID, 1, content)
	server.Kill()
	server.Restart()
	client = server.Client()
	two := uploadPart(t, client, "k", uploadID, 2, []byte("fim"))
	if _, err := completeUpload(client, "k", uploadID, one, two); err != nil {
		t.Fatal(err)
	}
	server.Kill()
	server.Restart()
	wantObject(t, server.Client(), "k", slices.Concat(content, []byte("fim")))
}

// abortedBody falha no meio do envio, como um cliente que some.
type abortedBody struct{ *bytes.Reader }

func (a abortedBody) Read(buffer []byte) (int, error) {
	if a.Len() < partSize/2 {
		return 0, errors.New("cliente sumiu")
	}
	return a.Reader.Read(buffer)
}

func TestMultipartParteCortada(t *testing.T) {
	server := StartServer(t, ServerOptions{TLS: true})
	client := server.Client(withoutRetry)
	createBucket(t, client)
	uploadID := createUpload(t, client, "k", nil)
	_, err := client.UploadPart(context.Background(), &s3.UploadPartInput{
		Bucket: aws.String(bucketName), Key: aws.String("k"), UploadId: aws.String(uploadID), PartNumber: aws.Int32(1), Body: abortedBody{Reader: bytes.NewReader(randomContent(t, partSize))},
	})
	if err == nil {
		t.Fatal("a parte cortada foi aceita")
	}
	server.Stop()
	if got := segmentCount(t, server); got != 0 {
		t.Errorf("%d segmentos", got)
	}
}
