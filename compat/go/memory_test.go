package compat

import (
	"context"
	"crypto/sha256"
	"io"
	"runtime"
	"syscall"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/s3/manager"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

const (
	gigabyteObject = 1 << 30
	memoryLimit    = 200 << 20
)

// repeating é um conteúdo de qualquer tamanho feito de um bloco repetido: o cliente envia 1 GiB sem
// guardá-lo na memória e pode voltar ao começo para assinar.
type repeating []byte

func (r repeating) ReadAt(buffer []byte, offset int64) (int, error) {
	read := 0
	for read < len(buffer) {
		read += copy(buffer[read:], r[(offset+int64(read))%int64(len(r)):])
	}
	return read, nil
}

func largeBody(block repeating, size int64) *io.SectionReader {
	return io.NewSectionReader(block, 0, size)
}

func digestOf(t *testing.T, body io.Reader) string {
	t.Helper()
	digest := sha256.New()
	if _, err := io.Copy(digest, body); err != nil {
		t.Fatal(err)
	}
	return string(digest.Sum(nil))
}

// peakMemory encerra o servidor e devolve o pico de memória residente que o kernel registrou para o
// processo dele, em bytes. Amostrar com ps perderia um pico curto entre duas leituras.
func peakMemory(server *Server) int64 {
	server.t.Helper()
	server.Stop()
	peak := int64(server.process.ProcessState.SysUsage().(*syscall.Rusage).Maxrss)
	// O Linux conta em KiB e o macOS em bytes.
	if runtime.GOOS == "linux" {
		return peak << 10
	}
	return peak
}

// measureMemory envia e baixa um objeto de 1 GiB de cada jeito que um cliente envia e devolve o pico
// do servidor em cada um.
func measureMemory(t *testing.T) map[string]int64 {
	ctx := context.Background()
	block := repeating(randomContent(t, 1<<20+7))
	want := digestOf(t, largeBody(block, gigabyteObject))

	uploads := map[string]func(client *s3.Client, input *s3.PutObjectInput) error{
		"um PUT": func(client *s3.Client, input *s3.PutObjectInput) error {
			_, err := client.PutObject(ctx, input)
			return err
		},
		"multipart pelo gerenciador do SDK Go": func(client *s3.Client, input *s3.PutObjectInput) error {
			_, err := manager.NewUploader(client).Upload(ctx, input)
			return err
		},
	}
	peaks := map[string]int64{}
	for name, upload := range uploads {
		t.Run(name, func(t *testing.T) {
			server := StartServer(t, ServerOptions{})
			client := server.Client()
			createBucket(t, client)
			input := &s3.PutObjectInput{Bucket: aws.String(bucketName), Key: aws.String("um-giga"), Body: largeBody(block, gigabyteObject)}
			if err := upload(client, input); err != nil {
				t.Fatal(err)
			}
			answer, err := client.GetObject(ctx, &s3.GetObjectInput{Bucket: input.Bucket, Key: input.Key})
			if err != nil {
				t.Fatal(err)
			}
			defer answer.Body.Close()
			if digestOf(t, answer.Body) != want {
				t.Error("o objeto de 1 GiB voltou diferente")
			}

			peaks[name] = peakMemory(server)
			if peaks[name] > memoryLimit {
				t.Errorf("o servidor chegou a %d MiB; o limite é %d MiB", peaks[name]>>20, memoryLimit>>20)
			}
		})
	}
	return peaks
}
