// Package compat exercita o binário do blobyard como os clientes o veem.
package compat

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

const (
	accessKey = "BLOBYARDTESTE"
	secretKey = "blobyard-teste-segredo"
	region    = "us-east-1"

	firstPort = 4160
	lastPort  = 4168

	startTimeout = time.Minute
	stopTimeout  = 40 * time.Second
)

var binary string

// TestMain compila o binário de agora, para nenhum teste passar com um antigo. BLOBYARD_BIN troca
// por um pronto. A configuração AWS de quem roda nunca é lida.
func TestMain(m *testing.M) {
	for name, value := range map[string]string{
		"AWS_CONFIG_FILE":             "/dev/null",
		"AWS_SHARED_CREDENTIALS_FILE": "/dev/null",
		"AWS_EC2_METADATA_DISABLED":   "true",
	} {
		if err := os.Setenv(name, value); err != nil {
			log.Fatal(err)
		}
	}
	if err := os.Unsetenv("AWS_PROFILE"); err != nil {
		log.Fatal(err)
	}
	os.Exit(runTests(m))
}

func runTests(m *testing.M) int {
	binary = os.Getenv("BLOBYARD_BIN")
	if binary != "" {
		return m.Run()
	}
	base := "/private/tmp"
	if _, err := os.Stat(base); err != nil {
		base = os.TempDir()
	}
	folder, err := os.MkdirTemp(base, "blobyard-")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(folder)
	binary = filepath.Join(folder, "blobyard")
	build := exec.Command("go", "build", "-o", binary, "./cmd/blobyard")
	build.Dir = "../.."
	if output, err := build.CombinedOutput(); err != nil {
		log.Printf("compilar o blobyard: %v\n%s", err, output)
		return 1
	}
	return m.Run()
}

// ServerOptions vazio sobe em HTTP, sem console, em pasta nova.
type ServerOptions struct {
	Data    string
	TLS     bool
	Domain  string
	Console bool
	Flags   []string
}

type Server struct {
	Endpoint string
	Port     int
	// ConsoleAddress só é preenchido com ServerOptions.Console.
	ConsoleAddress string
	Data           string
	// CA é o caminho do certificado em PEM, para clientes de fora do Go. Vazio em HTTP.
	CA string

	t       *testing.T
	options ServerOptions
	pool    *x509.CertPool
	key     string
	process *exec.Cmd
	exited  chan struct{}
	log     *logBuffer
}

func StartServer(t *testing.T, options ServerOptions) *Server {
	t.Helper()
	if options.Data == "" {
		options.Data = t.TempDir()
	}
	server := &Server{t: t, options: options, Data: options.Data}
	if options.TLS {
		server.CA, server.key, server.pool = newCertificate(t)
	}
	server.start(firstPort)
	t.Cleanup(func() {
		server.Kill()
		if t.Failed() {
			t.Logf("log do servidor:\n%s", server.log)
		}
	})
	return server
}

var errPortInUse = errors.New("porta em uso")

// start tenta as portas da faixa em ordem, a partir de first: outros testes podem estar usando
// algumas delas agora.
func (s *Server) start(first int) {
	s.t.Helper()
	count := lastPort - firstPort + 1
	deadline := time.Now().Add(startTimeout)
	for attempt := 0; time.Now().Before(deadline); attempt++ {
		port := firstPort + (first-firstPort+attempt)%count
		consolePort := firstPort + (port-firstPort+1)%count
		err := s.launch(port, consolePort)
		if err == nil {
			return
		}
		if !errors.Is(err, errPortInUse) {
			s.t.Fatal(err)
		}
		if attempt%count == count-1 {
			time.Sleep(500 * time.Millisecond)
		}
	}
	s.t.Fatalf("nenhuma porta livre de %d a %d", firstPort, lastPort)
}

func (s *Server) launch(port, consolePort int) error {
	s.Port = port
	scheme := "http"
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	s.ConsoleAddress = ""
	if s.options.Console {
		s.ConsoleAddress = net.JoinHostPort("127.0.0.1", strconv.Itoa(consolePort))
	}
	arguments := []string{"serve", "--data", s.Data, "--listen", address, "--console", s.ConsoleAddress}
	if s.options.Domain != "" {
		arguments = append(arguments, "--domain", s.options.Domain)
	}
	if s.options.TLS {
		scheme = "https"
		arguments = append(arguments, "--tls-cert", s.CA, "--tls-key", s.key)
	}
	s.Endpoint = scheme + "://" + address

	s.log = newLogBuffer()
	s.process = exec.Command(binary, append(arguments, s.options.Flags...)...)
	s.process.Env = serverEnvironment()
	s.process.Stderr = s.log
	if err := s.process.Start(); err != nil {
		return fmt.Errorf("iniciar o blobyard: %w", err)
	}
	s.exited = make(chan struct{})
	go func(process *exec.Cmd, exited chan struct{}) {
		process.Wait()
		close(exited)
	}(s.process, s.exited)

	select {
	case <-s.log.ready:
		return nil
	case <-s.exited:
		if strings.Contains(s.log.String(), "address already in use") {
			return errPortInUse
		}
		return fmt.Errorf("o blobyard saiu antes de atender:\n%s", s.log)
	case <-time.After(startTimeout):
		s.Kill()
		return fmt.Errorf("o blobyard não atendeu em %v:\n%s", startTimeout, s.log)
	}
}

// Stop encerra com SIGTERM e espera sair.
func (s *Server) Stop() {
	s.t.Helper()
	if err := s.process.Process.Signal(syscall.SIGTERM); err != nil && !errors.Is(err, os.ErrProcessDone) {
		s.t.Fatal(err)
	}
	select {
	case <-s.exited:
	case <-time.After(stopTimeout):
		s.t.Fatalf("o blobyard não encerrou em %v", stopTimeout)
	}
	if code := s.process.ProcessState.ExitCode(); code != 0 {
		s.t.Fatalf("o blobyard saiu com %d:\n%s", code, s.log)
	}
}

// Kill derruba com SIGKILL, como uma queda de processo.
func (s *Server) Kill() {
	s.t.Helper()
	if err := s.process.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		s.t.Fatal(err)
	}
	<-s.exited
}

// Restart sobe de novo na mesma pasta, depois de Stop ou Kill. A porta pode mudar: peça outro
// Client depois dele.
func (s *Server) Restart() {
	s.t.Helper()
	s.start(s.Port)
}

func (s *Server) Log() string {
	return s.log.String()
}

// HTTPClient disca sempre para o servidor de teste, qualquer que seja o nome no endereço: os
// testes de host virtual não dependem de DNS.
func (s *Server) HTTPClient() *http.Client {
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(s.Port))
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	return &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: s.pool, MinVersion: tls.VersionTLS12},
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, network, address)
			},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// Client monta o SDK como um usuário faria, por config.LoadDefaultConfig.
func (s *Server) Client(change ...func(*s3.Options)) *s3.Client {
	s.t.Helper()
	loaded, err := config.LoadDefaultConfig(
		context.Background(),
		config.WithRegion(region),
		config.WithHTTPClient(s.HTTPClient()),
		config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(accessKey, secretKey, "")),
	)
	if err != nil {
		s.t.Fatal(err)
	}
	defaults := func(options *s3.Options) {
		options.BaseEndpoint = aws.String(s.Endpoint)
		options.UsePathStyle = true
	}
	return s3.NewFromConfig(loaded, slices.Insert(change, 0, defaults)...)
}

func serverEnvironment() []string {
	return append(os.Environ(), "BLOBYARD_ROOT_ACCESS_KEY="+accessKey, "BLOBYARD_ROOT_SECRET_KEY="+secretKey)
}

// runBlobyard serve aos casos em que o processo tem de sair sozinho.
func runBlobyard(t *testing.T, environment []string, arguments ...string) (output string, err error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, binary, arguments...)
	command.Env = environment
	raw, err := command.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("o blobyard não saiu sozinho:\n%s", raw)
	}
	return string(raw), err
}

// logBuffer guarda a saída do servidor e avisa em ready quando ele começa a atender.
type logBuffer struct {
	mutex   sync.Mutex
	content bytes.Buffer
	isReady bool
	ready   chan struct{}
}

func newLogBuffer() *logBuffer {
	return &logBuffer{ready: make(chan struct{})}
}

func (l *logBuffer) Write(raw []byte) (int, error) {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	l.content.Write(raw)
	if !l.isReady && bytes.Contains(l.content.Bytes(), []byte(`"msg":"api s3 no ar"`)) {
		l.isReady = true
		close(l.ready)
	}
	return len(raw), nil
}

func (l *logBuffer) String() string {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	return l.content.String()
}

// newCertificate cria uma autoridade que assina a si mesma e serve de certificado do servidor.
func newCertificate(t *testing.T) (certificatePath, keyPath string, pool *x509.CertPool) {
	t.Helper()
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "blobyard teste"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:           []net.IP{net.IPv4(127, 0, 0, 1)},
		// O curl não aceita curinga de um rótulo só (*.localhost): os buckets da matriz vão pelo nome.
		DNSNames: []string{"localhost", "*.localhost", "matriz-origem.localhost", "matriz-destino.localhost", "matriz-lista.localhost", "matriz-versoes.localhost"},
	}
	certificate, err := x509.CreateCertificate(rand.Reader, template, template, &private.PublicKey, private)
	if err != nil {
		t.Fatal(err)
	}
	encodedKey, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}

	folder := t.TempDir()
	certificatePath, keyPath = filepath.Join(folder, "ca.pem"), filepath.Join(folder, "key.pem")
	certificatePEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: encodedKey})
	if err := errors.Join(os.WriteFile(certificatePath, certificatePEM, 0o600), os.WriteFile(keyPath, keyPEM, 0o600)); err != nil {
		t.Fatal(err)
	}
	pool = x509.NewCertPool()
	pool.AppendCertsFromPEM(certificatePEM)
	return certificatePath, keyPath, pool
}

func randomContent(t *testing.T, size int) []byte {
	t.Helper()
	content := make([]byte, size)
	if _, err := io.ReadFull(rand.Reader, content); err != nil {
		t.Fatal(err)
	}
	return content
}
