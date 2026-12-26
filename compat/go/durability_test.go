package compat

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"
)

// withoutRetry também cala o aviso de resposta sem checksum, que sairia uma vez por leitura.
func withoutRetry(options *s3.Options) {
	options.RetryMaxAttempts = 1
	options.DisableLogOutputChecksumValidationSkipped = true
}

// get devolve erro também quando o corpo acaba antes do Content-Length.
func get(client *s3.Client, key, byteRange string) ([]byte, error) {
	input := &s3.GetObjectInput{Bucket: aws.String(bucketName), Key: aws.String(key)}
	if byteRange != "" {
		input.Range = aws.String(byteRange)
	}
	answer, err := client.GetObject(context.Background(), input)
	if err != nil {
		return nil, err
	}
	defer answer.Body.Close()
	return io.ReadAll(answer.Body)
}

// statusOf devolve zero quando a falha não é uma resposta HTTP, como a conexão cortada no corpo.
func statusOf(err error) int {
	if failure, isAnswer := errors.AsType[*smithyhttp.ResponseError](err); isAnswer {
		return failure.HTTPStatusCode()
	}
	return 0
}

func eachKey(t *testing.T, client *s3.Client, visit func(key string)) {
	t.Helper()
	pages := s3.NewListObjectsV2Paginator(client, &s3.ListObjectsV2Input{Bucket: aws.String(bucketName)})
	for pages.HasMorePages() {
		page, err := pages.NextPage(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		for _, object := range page.Contents {
			visit(*object.Key)
		}
	}
}

func filesIn(t *testing.T, folder string) []string {
	t.Helper()
	paths := []string{}
	err := filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			paths = append(paths, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return paths
}

type written struct {
	key       string
	hash      [sha256.Size]byte
	confirmed bool
}

// writeUntilDeath alterna chaves novas com sobrescritas da mesma chave até o servidor morrer. A
// última escrita volta com confirmed falso: ela pode valer ou não.
func writeUntilDeath(client *s3.Client, prefix string, random *rand.Rand) (history []written) {
	for number := 0; ; number++ {
		key := prefix + "repetida"
		if number%2 == 0 {
			key = prefix + strconv.Itoa(number)
		}
		size := random.IntN(96 << 10)
		if number%8 == 3 {
			size = 1<<20 + random.IntN(1<<20)
		}
		content := make([]byte, size)
		for position := range content {
			content[position] = byte(random.Uint32())
		}
		_, err := client.PutObject(context.Background(), &s3.PutObjectInput{Bucket: aws.String(bucketName), Key: aws.String(key), Body: bytes.NewReader(content)})
		history = append(history, written{key: key, hash: sha256.Sum256(content), confirmed: err == nil})
		if err != nil {
			return history
		}
	}
}

func TestKill9(t *testing.T) {
	const rounds, writers = 20, 8
	server := StartServer(t, ServerOptions{})
	createBucket(t, server.Client())
	// allowed traz, por chave, os conteúdos que ela pode ter: o último confirmado e o que ficou no ar.
	allowed := map[string][][sha256.Size]byte{}
	mustExist := map[string]bool{}
	confirmed := 0

	check := func(client *s3.Client, prefix string) {
		t.Helper()
		listed := map[string]bool{}
		eachKey(t, client, func(key string) {
			listed[key] = true
			if !strings.HasPrefix(key, prefix) {
				return
			}
			content, err := get(client, key, "")
			if err != nil {
				t.Errorf("%s está na listagem e não é legível: %v", key, err)
				return
			}
			isExpected := false
			for _, hash := range allowed[key] {
				isExpected = isExpected || hash == sha256.Sum256(content)
			}
			if !isExpected {
				t.Errorf("%s voltou com conteúdo que não foi o confirmado", key)
			}
		})
		for key := range mustExist {
			if !listed[key] {
				t.Errorf("%s foi confirmada e sumiu", key)
			}
		}
	}

	for round := range rounds {
		client := server.Client(withoutRetry)
		histories := make([][]written, writers)
		var writing sync.WaitGroup
		for writer := range writers {
			writing.Go(func() {
				random := rand.New(rand.NewPCG(uint64(round), uint64(writer)))
				histories[writer] = writeUntilDeath(client, fmt.Sprintf("%02d/%d/", round, writer), random)
			})
		}
		time.Sleep(time.Duration(150+rand.IntN(350)) * time.Millisecond)
		server.Kill()
		writing.Wait()

		for _, history := range histories {
			for _, write := range history {
				if !write.confirmed {
					allowed[write.key] = append(allowed[write.key], write.hash)
					continue
				}
				confirmed++
				mustExist[write.key] = true
				allowed[write.key] = [][sha256.Size]byte{write.hash}
			}
		}
		server.Restart()
		check(server.Client(withoutRetry), fmt.Sprintf("%02d/", round))
		if left := filesIn(t, filepath.Join(server.Data, "tmp")); len(left) != 0 {
			t.Errorf("volta %d: %d arquivos em tmp depois de reiniciar", round, len(left))
		}
	}
	check(server.Client(withoutRetry), "")
	if confirmed < rounds*writers {
		t.Errorf("só %d escritas confirmadas em %d voltas: o teste não exercitou nada", confirmed, rounds)
	}
	t.Logf("%d escritas confirmadas em %d voltas de kill -9, %d chaves", confirmed, rounds, len(mustExist))
}

const (
	markedLog   = `"msg":"versão marcada como corrompida"`
	clearedLog  = `"msg":"versão voltou a conferir; marca retirada"`
	finishedLog = `"msg":"verificação concluída"`
)

// verifyNow reinicia: a verificação roda ao iniciar quando a última já venceu.
func verifyNow(t *testing.T, server *Server) (log string) {
	t.Helper()
	server.Stop()
	server.Restart()
	deadline := time.Now().Add(startTimeout)
	for !strings.Contains(server.Log(), finishedLog) {
		if time.Now().After(deadline) {
			t.Fatalf("a verificação não terminou:\n%s", server.Log())
		}
		time.Sleep(20 * time.Millisecond)
	}
	return server.Log()
}

func TestCorrupcao(t *testing.T) {
	const block = 1 << 20
	server := StartServer(t, ServerOptions{Flags: []string{"--scrub-interval", "1ms"}})
	createBucket(t, server.Client())
	content := randomContent(t, 4*block+17)
	putObject(t, server.Client(), "k", content)
	segments := filesIn(t, filepath.Join(server.Data, "seg"))
	if len(segments) != 1 {
		t.Fatalf("segmentos = %q", segments)
	}
	path := segments[0]
	putObject(t, server.Client(), "vizinho", []byte("intacto"))
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	header := len(good) - len(content) - 5*sha256.Size
	damage := func(number int) {
		t.Helper()
		raw := bytes.Clone(good)
		raw[header+number*(block+sha256.Size)+100] ^= 1
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	rangeOf := func(first, last int) string { return fmt.Sprintf("bytes=%d-%d", first, last) }
	wantRange := func(first, last int) {
		t.Helper()
		received, err := get(server.Client(withoutRetry), "k", rangeOf(first, last))
		if err != nil || !bytes.Equal(received, content[first:last+1]) {
			t.Errorf("Range %d-%d: %d bytes, %v", first, last, len(received), err)
		}
	}
	wantStatus500 := func(byteRange string) {
		t.Helper()
		received, err := get(server.Client(withoutRetry), "k", byteRange)
		if statusOf(err) != http.StatusInternalServerError {
			t.Errorf("GET %q: %d bytes, %v; esperado 500", byteRange, len(received), err)
		}
	}

	damage(0)
	wantStatus500("")

	damage(2)
	received, err := get(server.Client(withoutRetry), "k", "")
	if !errors.Is(err, io.ErrUnexpectedEOF) || !bytes.Equal(received, content[:2*block]) {
		t.Errorf("dano no terceiro bloco: %d bytes, %v; esperado corte depois de %d", len(received), err, 2*block)
	}
	wantStatus500(rangeOf(2*block+100, 2*block+100))
	wantStatus500(rangeOf(2*block, 3*block-1))
	if received, err := get(server.Client(withoutRetry), "k", rangeOf(block, 3*block)); err == nil {
		t.Errorf("Range que passa pelo dano completou com %d bytes", len(received))
	}
	wantRange(0, 2*block-1)
	wantRange(3*block, len(content)-1)
	if !strings.Contains(server.Log(), markedLog) {
		t.Error("o GET não marcou a versão")
	}

	log := verifyNow(t, server)
	if !strings.Contains(log, `"corrompidas":1`) || !strings.Contains(log, `"versões":2`) {
		t.Errorf("a verificação não contou a versão estragada:\n%s", log)
	}
	wantRange(0, 2*block-1)
	wantRange(3*block, len(content)-1)
	wantObject(t, server.Client(), "vizinho", []byte("intacto"))

	if err := os.WriteFile(path, good, 0o600); err != nil {
		t.Fatal(err)
	}
	wantObject(t, server.Client(), "k", content)
	if strings.Contains(server.Log(), clearedLog) {
		t.Error("a marca saiu sem verificação")
	}
	log = verifyNow(t, server)
	if !strings.Contains(log, clearedLog) || !strings.Contains(log, `"corrompidas":0`) {
		t.Errorf("a verificação não limpou a marca:\n%s", log)
	}

	// Desta vez ninguém lê antes: quem encontra o dano é a verificação.
	damage(3)
	log = verifyNow(t, server)
	if !strings.Contains(log, markedLog) || !strings.Contains(log, `"corrompidas":1`) {
		t.Errorf("a verificação não marcou o dano:\n%s", log)
	}

	if err := errors.Join(os.WriteFile(path, good, 0o600), os.Rename(path, path+".fora")); err != nil {
		t.Fatal(err)
	}
	wantStatus500("")
	wantStatus500(rangeOf(0, 0))
	if err := os.Rename(path+".fora", path); err != nil {
		t.Fatal(err)
	}
	wantObject(t, server.Client(), "k", content)

	// Um byte a menos corta só o hash do último bloco, que tem 17 bytes.
	if err := os.Truncate(path, int64(len(good)-1)); err != nil {
		t.Fatal(err)
	}
	wantRange(0, 1000)
	wantRange(0, 4*block-1)
	wantStatus500(rangeOf(4*block, len(content)-1))
	received, err = get(server.Client(withoutRetry), "k", "")
	if !errors.Is(err, io.ErrUnexpectedEOF) || !bytes.Equal(received, content[:4*block]) {
		t.Errorf("arquivo cortado: %d bytes, %v; esperado corte depois de %d", len(received), err, 4*block)
	}

	// Cortado no primeiro bloco, nada sobra inteiro.
	if err := os.Truncate(path, int64(header+block)); err != nil {
		t.Fatal(err)
	}
	wantStatus500("")
	wantStatus500(rangeOf(0, 0))
	wantObject(t, server.Client(), "vizinho", []byte("intacto"))
}

func TestLeituraConcorrente(t *testing.T) {
	server := StartServer(t, ServerOptions{})
	client := server.Client(withoutRetry)
	createBucket(t, client)
	const contents = 6
	known := map[[sha256.Size]byte]bool{}
	bodies := make([][]byte, contents)
	for number := range bodies {
		bodies[number] = randomContent(t, 1+number*700_000)
		known[sha256.Sum256(bodies[number])] = true
	}
	const key = "disputada"
	putObject(t, client, key, bodies[0])

	var reads, missing, busy atomic.Int64
	deadline := time.Now().Add(5 * time.Second)
	repeat := func(work func(turn int)) func() {
		return func() {
			for turn := 0; time.Now().Before(deadline); turn++ {
				work(turn)
			}
		}
	}
	write := func(number int) {
		_, err := client.PutObject(context.Background(), &s3.PutObjectInput{Bucket: aws.String(bucketName), Key: aws.String(key), Body: bytes.NewReader(bodies[number])})
		if err != nil {
			t.Errorf("PUT: %v", err)
		}
	}
	read := func(int) {
		content, err := get(client, key, "")
		var failure smithy.APIError
		if errors.As(err, &failure) && failure.ErrorCode() == "NoSuchKey" {
			missing.Add(1)
			return
		}
		if errors.As(err, &failure) && failure.ErrorCode() == "SlowDown" {
			busy.Add(1)
			return
		}
		if err != nil {
			t.Errorf("GET: %v", err)
			return
		}
		if !known[sha256.Sum256(content)] {
			t.Errorf("GET completou com %d bytes que ninguém escreveu", len(content))
		}
		reads.Add(1)
	}

	var working sync.WaitGroup
	for range 4 {
		working.Go(repeat(read))
	}
	for writer := range 2 {
		working.Go(repeat(func(turn int) { write((turn + writer) % contents) }))
	}
	working.Go(repeat(func(turn int) {
		if turn%2 == 1 {
			write(turn % contents)
			return
		}
		if _, err := client.DeleteObject(context.Background(), &s3.DeleteObjectInput{Bucket: aws.String(bucketName), Key: aws.String(key)}); err != nil {
			t.Errorf("DELETE: %v", err)
		}
	}))
	working.Wait()

	log := server.Log()
	if strings.Contains(log, markedLog) || strings.Contains(log, "InternalError") {
		t.Error("houve marca de corrupção ou erro 500 sem dano nenhum")
	}
	if reads.Load() == 0 || missing.Load() == 0 {
		t.Errorf("%d leituras inteiras e %d com 404: a disputa não aconteceu", reads.Load(), missing.Load())
	}
	// Cada tentativa perde a corrida em cerca de 0,05% das vezes; oito seguidas não acontecem.
	if busy.Load() > 0 {
		t.Errorf("%d leituras desistiram com SlowDown: o GET não está recomeçando", busy.Load())
	}
	t.Logf("%d leituras inteiras, %d com 404, %d com SlowDown", reads.Load(), missing.Load(), busy.Load())
}

func freeSpace(t *testing.T, folder string) uint64 {
	t.Helper()
	var stat syscall.Statfs_t
	if err := syscall.Statfs(folder, &stat); err != nil {
		t.Fatal(err)
	}
	return uint64(stat.Bavail) * uint64(stat.Bsize)
}

func TestReserva(t *testing.T) {
	data := t.TempDir()
	server := StartServer(t, ServerOptions{Data: data})
	createBucket(t, server.Client())
	putObject(t, server.Client(), "velho", []byte("velho"))
	server.Stop()

	full := StartServer(t, ServerOptions{Data: data, Flags: []string{"--reserve", "1000TiB"}})
	client := full.Client(withoutRetry)
	_, err := client.PutObject(context.Background(), &s3.PutObjectInput{Bucket: aws.String(bucketName), Key: aws.String("novo"), Body: strings.NewReader("novo")})
	wantCode(t, err, "InsufficientStorage")
	if statusOf(err) != http.StatusInsufficientStorage {
		t.Errorf("status = %d, esperado 507", statusOf(err))
	}
	if left := filesIn(t, filepath.Join(data, "tmp")); len(left) != 0 {
		t.Errorf("tmp = %q", left)
	}
	wantObject(t, client, "velho", []byte("velho"))
	if _, err := client.DeleteObject(context.Background(), &s3.DeleteObjectInput{Bucket: aws.String(bucketName), Key: aws.String("velho")}); err != nil {
		t.Errorf("DELETE com o disco na reserva: %v", err)
	}
	if left := filesIn(t, filepath.Join(data, "seg")); len(left) != 0 {
		t.Errorf("seg = %q", left)
	}
	full.Stop()
}

// countingBody é um corpo de zeros que conta quanto o cliente chegou a enviar.
type countingBody struct {
	left int64
	sent atomic.Int64
}

func (c *countingBody) Read(buffer []byte) (int, error) {
	count := min(int64(len(buffer)), c.left)
	if count == 0 {
		return 0, io.EOF
	}
	clear(buffer[:count])
	c.left -= count
	c.sent.Add(count)
	return int(count), nil
}

func TestReservaPeloTamanhoDeclarado(t *testing.T) {
	const gibibyte = 1 << 30
	data := t.TempDir()
	free := freeSpace(t, data)
	if free < 4*gibibyte {
		t.Skipf("não executado: só %d bytes livres, e o teste precisa de 4 GiB", free)
	}
	server := StartServer(t, ServerOptions{Data: data, Flags: []string{"--reserve", strconv.FormatUint(free-2*gibibyte, 10)}})
	createBucket(t, server.Client())
	putObject(t, server.Client(), "cabe", randomContent(t, 1<<20))

	// O corpo só sai depois do 100 Continue, como fazem os SDKs em envio grande.
	body := &countingBody{left: 4 * gibibyte}
	request, err := http.NewRequest(http.MethodPut, server.Endpoint+"/"+bucketName+"/enorme", body)
	if err != nil {
		t.Fatal(err)
	}
	request.ContentLength = body.left
	request.Header.Set("Expect", "100-continue")
	request.Header.Set("X-Amz-Content-Sha256", "UNSIGNED-PAYLOAD")
	credential := aws.Credentials{AccessKeyID: accessKey, SecretAccessKey: secretKey}
	if err := v4.NewSigner().SignHTTP(context.Background(), credential, request, "UNSIGNED-PAYLOAD", "s3", region, time.Now()); err != nil {
		t.Fatal(err)
	}
	httpClient := server.HTTPClient()
	httpClient.Transport.(*http.Transport).ExpectContinueTimeout = time.Minute
	answer, err := httpClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer answer.Body.Close()
	message, err := io.ReadAll(answer.Body)
	if err != nil || answer.StatusCode != http.StatusInsufficientStorage || !bytes.Contains(message, []byte("InsufficientStorage")) {
		t.Errorf("status %d, %q, %v; esperado 507", answer.StatusCode, message, err)
	}
	if sent := body.sent.Load(); sent != 0 {
		t.Errorf("o cliente enviou %d bytes antes da recusa", sent)
	}
	if left := filesIn(t, filepath.Join(data, "tmp")); len(left) != 0 {
		t.Errorf("tmp = %q", left)
	}
}
