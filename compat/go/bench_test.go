package compat

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

const (
	smallObject  = 64 << 10
	smallObjects = 1000
	largeRounds  = 3
)

// TestMedicoes é lento: roda por make medir, que aponta em BLOBYARD_MEDIR o documento a escrever. Só
// registra os números; a única exigência é o teto de memória.
func TestMedicoes(t *testing.T) {
	output := os.Getenv("BLOBYARD_MEDIR")
	if output == "" {
		t.Skip("rode make medir")
	}
	loadBefore := system("sysctl", "-n", "vm.loadavg")
	peaks := measureMemory(t)
	rates := []string{
		smallPutRate(t, 1),
		smallPutRate(t, 8),
	}
	rates = append(rates, largeRates(t)...)
	if t.Failed() {
		return
	}

	document := &strings.Builder{}
	fmt.Fprintf(document, `# Medições

Geradas por `+"`make medir`"+` em %s. Não edite à mão. São números de uma máquina de desenvolvimento dividida com outros processos: servem de referência, não de promessa nem de comparação.

## Máquina

| | |
|---|---|
| Processador | %s, %d núcleos |
| Memória | %s GiB |
| Sistema | macOS %s, %s/%s |
| Go | %s, servidor e cliente com GOMAXPROCS=%d |
| Carga média (1, 5 e 15 min) | antes %s, depois %s |

## Memória do servidor

Pico de memória residente do processo ao enviar e baixar um objeto de 1 GiB. O limite do critério é %d MiB.

| Envio | Pico |
|---|---|
`, time.Now().Format(time.DateOnly),
		system("sysctl", "-n", "machdep.cpu.brand_string"), runtime.NumCPU(), memoryInGiB(),
		system("sw_vers", "-productVersion"), runtime.GOOS, runtime.GOARCH, runtime.Version(), runtime.GOMAXPROCS(0),
		loadBefore, system("sysctl", "-n", "vm.loadavg"), memoryLimit>>20)
	for _, name := range slices.Sorted(maps.Keys(peaks)) {
		fmt.Fprintf(document, "| %s | %.0f MiB |\n", name, float64(peaks[name])/(1<<20))
	}
	fmt.Fprintf(document, `
## Vazão

SDK Go em HTTP, cliente e servidor na mesma máquina, por `+"`127.0.0.1`"+`. O cliente não calcula SHA-256 nem checksum do corpo, para o número ser o do servidor, que calcula o MD5 e o hash por bloco, faz `+"`fsync`"+` antes de responder e confere cada bloco na leitura. O GET vem logo depois do PUT, então o arquivo está no cache do sistema: não é velocidade de disco. 1 MB = 1.000.000 de bytes.

| Operação | Resultado |
|---|---|
%s
`, strings.Join(rates, "\n"))

	if err := os.WriteFile(output, []byte(document.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

func system(program string, arguments ...string) string {
	output, err := exec.Command(program, arguments...).Output()
	if err != nil {
		return "não medido"
	}
	return strings.Trim(string(output), "{} \n")
}

func memoryInGiB() string {
	bytes := system("sysctl", "-n", "hw.memsize")
	var total int64
	if _, err := fmt.Sscan(bytes, &total); err != nil {
		return bytes
	}
	return fmt.Sprint(total >> 30)
}

// plain tira do cliente o trabalho de resumir o corpo, que não é o que se mede.
func plain(options *s3.Options) {
	options.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
	options.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenRequired
	options.APIOptions = append(options.APIOptions, v4.SwapComputePayloadSHA256ForUnsignedPayloadMiddleware)
}

func smallPutRate(t *testing.T, writers int) string {
	ctx := context.Background()
	server := StartServer(t, ServerOptions{})
	client := server.Client(plain)
	createBucket(t, client)
	content := largeBody(repeating(randomContent(t, smallObject)), smallObject)

	var next atomic.Int64
	var group sync.WaitGroup
	start := time.Now()
	for range writers {
		group.Go(func() {
			for number := next.Add(1); number <= smallObjects; number = next.Add(1) {
				_, err := client.PutObject(ctx, &s3.PutObjectInput{
					Bucket: aws.String(bucketName), Key: aws.String(fmt.Sprintf("pequeno/%d", number)),
					Body: io.NewSectionReader(content, 0, smallObject),
				})
				if err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	group.Wait()
	elapsed := time.Since(start).Seconds()
	server.Stop()
	return fmt.Sprintf("| PUT de 64 KiB, %d cliente(s), %d objetos | %.0f por segundo |", writers, smallObjects, smallObjects/elapsed)
}

func largeRates(t *testing.T) []string {
	ctx := context.Background()
	server := StartServer(t, ServerOptions{})
	client := server.Client(plain)
	createBucket(t, client)
	block := repeating(randomContent(t, 1<<20+7))
	bucket, key := aws.String(bucketName), aws.String("um-giga")

	puts, gets := []float64{}, []float64{}
	rate := func(start time.Time) float64 {
		return gigabyteObject / 1e6 / time.Since(start).Seconds()
	}
	for range largeRounds {
		start := time.Now()
		if _, err := client.PutObject(ctx, &s3.PutObjectInput{Bucket: bucket, Key: key, Body: largeBody(block, gigabyteObject)}); err != nil {
			t.Fatal(err)
		}
		puts = append(puts, rate(start))

		start = time.Now()
		answer, err := client.GetObject(ctx, &s3.GetObjectInput{Bucket: bucket, Key: key})
		if err != nil {
			t.Fatal(err)
		}
		received, err := io.Copy(io.Discard, answer.Body)
		answer.Body.Close()
		if err != nil || received != gigabyteObject {
			t.Fatalf("GET devolveu %d bytes: %v", received, err)
		}
		gets = append(gets, rate(start))
	}
	server.Stop()

	summary := func(operation string, measured []float64) string {
		slices.Sort(measured)
		return fmt.Sprintf("| %s de 1 GiB, mediana de %d (menor e maior) | %.0f MB/s (%.0f a %.0f) |",
			operation, len(measured), measured[len(measured)/2], measured[0], measured[len(measured)-1])
	}
	return []string{summary("PUT", puts), summary("GET", gets)}
}
