// Comando blobyard: servidor S3 de um nó só.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/edsuuu/blobyard/internal/auth"
	"github.com/edsuuu/blobyard/internal/console"
	"github.com/edsuuu/blobyard/internal/s3api"
	"github.com/edsuuu/blobyard/internal/scrub"
	"github.com/edsuuu/blobyard/internal/store"
)

const (
	version         = "0.1.0-dev"
	shutdownTimeout = 30 * time.Second

	usage = `Uso:
  blobyard serve --data PASTA [opções]   sobe o servidor
  blobyard version                       mostra a versão

blobyard serve precisa de BLOBYARD_ROOT_ACCESS_KEY e BLOBYARD_ROOT_SECRET_KEY no ambiente.
Veja as opções com: blobyard serve --help
`
)

type options struct {
	data          string
	listen        string
	console       string
	region        string
	domain        string
	tlsCert       string
	tlsKey        string
	scrubInterval time.Duration
	uploadExpiry  time.Duration
	reserve       uint64
}

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	err := run(os.Args[1:])
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "blobyard:", err)
		os.Exit(1)
	}
}

func run(arguments []string) error {
	if len(arguments) == 0 {
		fmt.Fprint(os.Stderr, usage)
		return errors.New("falta o comando")
	}
	switch arguments[0] {
	case "serve":
		parsed, err := parseOptions(arguments[1:])
		if err != nil {
			return err
		}
		return serve(parsed)
	case "version":
		fmt.Println("blobyard", version)
		return nil
	case "help", "-h", "--help":
		fmt.Print(usage)
		return nil
	}
	fmt.Fprint(os.Stderr, usage)
	return fmt.Errorf("comando desconhecido: %q", arguments[0])
}

func parseOptions(arguments []string) (options, error) {
	parsed := options{reserve: 1 << 30}
	flags := flag.NewFlagSet("blobyard serve", flag.ContinueOnError)
	flags.StringVar(&parsed.data, "data", "", "pasta de dados, nova ou já criada pelo blobyard (obrigatória)")
	flags.StringVar(&parsed.listen, "listen", ":9000", "endereço da API S3")
	flags.StringVar(&parsed.console, "console", "127.0.0.1:9001", "endereço do console web; vazio desliga")
	flags.StringVar(&parsed.region, "region", "us-east-1", "região aceita na assinatura")
	flags.StringVar(&parsed.domain, "domain", "", "liga o estilo de host virtual: bucket.DOMÍNIO")
	flags.StringVar(&parsed.tlsCert, "tls-cert", "", "certificado para HTTPS")
	flags.StringVar(&parsed.tlsKey, "tls-key", "", "chave privada do certificado")
	flags.DurationVar(&parsed.scrubInterval, "scrub-interval", 7*24*time.Hour, "intervalo da verificação dos dados; 0 desliga")
	flags.DurationVar(&parsed.uploadExpiry, "upload-expiry", 7*24*time.Hour, "idade para abortar envio em partes parado, conferida a cada verificação dos dados; 0 desliga")
	flags.Func("reserve", "espaço livre que tem de sobrar depois de cada envio, em bytes ou com KiB, MiB, GiB ou TiB (padrão 1GiB)", func(text string) (err error) {
		parsed.reserve, err = parseSize(text)
		return err
	})
	if err := flags.Parse(arguments); err != nil {
		return options{}, err
	}
	if flags.NArg() > 0 {
		return options{}, fmt.Errorf("argumento sem uso: %q", flags.Arg(0))
	}
	if parsed.data == "" {
		return options{}, errors.New("informe a pasta de dados com --data")
	}
	if (parsed.tlsCert == "") != (parsed.tlsKey == "") {
		return options{}, errors.New("--tls-cert e --tls-key só funcionam juntos")
	}
	if parsed.scrubInterval < 0 {
		return options{}, errors.New("--scrub-interval não pode ser negativo; 0 desliga a verificação")
	}
	if parsed.uploadExpiry < 0 {
		return options{}, errors.New("--upload-expiry não pode ser negativo; 0 desliga a expiração")
	}
	return parsed, nil
}

// parseSize só aceita unidade binária por extenso: em "1G" não dá para saber se são 1000 ou 1024.
func parseSize(text string) (uint64, error) {
	number, shift := text, 0
	for unit, unitShift := range map[string]int{"KiB": 10, "MiB": 20, "GiB": 30, "TiB": 40} {
		if value, found := strings.CutSuffix(text, unit); found {
			number, shift = value, unitShift
		}
	}
	size, err := strconv.ParseUint(number, 10, 63-shift)
	if err != nil {
		return 0, fmt.Errorf("%q não é um tamanho; use bytes ou KiB, MiB, GiB ou TiB, como 512MiB", text)
	}
	return size << shift, nil
}

// serve confere tudo o que dá antes de abrir a pasta de dados. A pasta vem antes da porta para o
// segundo processo receber "pasta de dados em uso", e não "porta em uso".
func serve(wanted options) (err error) {
	root, err := auth.NewRoot(os.Getenv("BLOBYARD_ROOT_ACCESS_KEY"), os.Getenv("BLOBYARD_ROOT_SECRET_KEY"))
	if err != nil {
		return err
	}
	encryption, err := loadTLS(wanted)
	if err != nil {
		return err
	}

	objects, err := store.Open(wanted.data)
	if err != nil {
		return fmt.Errorf("%s: %w", wanted.data, err)
	}
	defer func() { err = errors.Join(err, objects.Close()) }()
	objects.Reserve = wanted.reserve

	keys := auth.New(root, objects.Index())
	api, err := listen("api s3", wanted.listen, encryption, s3api.New(objects, keys, wanted.region, wanted.domain))
	if err != nil {
		return err
	}
	endpoints := []endpoint{api}
	if wanted.console != "" {
		_, port, err := net.SplitHostPort(api.listener.Addr().String())
		if err != nil {
			return errors.Join(err, api.listener.Close())
		}
		web, err := listen("console", wanted.console, encryption, console.New(objects, keys, console.Settings{
			AccessKey:  os.Getenv("BLOBYARD_ROOT_ACCESS_KEY"),
			Secret:     os.Getenv("BLOBYARD_ROOT_SECRET_KEY"),
			Region:     wanted.region,
			APIPort:    port,
			DataFolder: wanted.data,
		}))
		if err != nil {
			return errors.Join(err, api.listener.Close())
		}
		// O console entra primeiro para o aviso dele sair antes do da API, que diz que o blobyard está pronto.
		endpoints = []endpoint{web, api}
	}
	if wanted.scrubInterval > 0 {
		ctx, stop := context.WithCancel(context.Background())
		var scrubbing sync.WaitGroup
		scrubbing.Go(func() { scrub.Run(ctx, objects, wanted.scrubInterval, wanted.uploadExpiry) })
		defer func() {
			stop()
			scrubbing.Wait()
		}()
	}
	return serveUntilSignal(endpoints)
}

type endpoint struct {
	name     string
	server   *http.Server
	listener net.Listener
}

func listen(name, address string, encryption *tls.Config, handler http.Handler) (endpoint, error) {
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return endpoint{}, fmt.Errorf("abrir a porta (%s): %w", name, err)
	}
	if encryption != nil {
		listener = tls.NewListener(listener, encryption)
	}
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          slog.NewLogLogger(slog.Default().Handler(), slog.LevelWarn),
	}
	return endpoint{name: name, server: server, listener: listener}, nil
}

func loadTLS(wanted options) (*tls.Config, error) {
	if wanted.tlsCert == "" {
		return nil, nil
	}
	certificate, err := tls.LoadX509KeyPair(wanted.tlsCert, wanted.tlsKey)
	if err != nil {
		return nil, fmt.Errorf("abrir o certificado: %w", err)
	}
	return &tls.Config{Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS12}, nil
}

func serveUntilSignal(endpoints []endpoint) error {
	stopping, release := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer release()

	failed := make(chan error, len(endpoints))
	for _, served := range endpoints {
		go func() { failed <- fmt.Errorf("atender (%s): %w", served.name, served.server.Serve(served.listener)) }()
		slog.Info(served.name+" no ar", "endereço", served.listener.Addr().String(), "versão", version)
	}

	select {
	case err := <-failed:
		return err
	case <-stopping.Done():
	}
	release()
	slog.Info("encerrando; Ctrl-C de novo corta na hora")
	timeout, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	var failures []error
	for _, served := range endpoints {
		if err := served.server.Shutdown(timeout); err != nil {
			failures = append(failures, fmt.Errorf("requisições cortadas no encerramento (%s): %w", served.name, err), served.server.Close())
		}
	}
	return errors.Join(failures...)
}
