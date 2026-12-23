package compat

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	pathStyle    = "caminho"
	virtualStyle = "host virtual"

	passed       = "passou"
	failed       = "falhou"
	notRun       = "não executado"
	versionEntry = "versão"
)

// matrix acumula as linhas que o gerador de compat/matriz lê.
type matrix struct {
	mutex sync.Mutex
	lines []string
}

func (m *matrix) add(client, protocol, style, operation, status, detail string) {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	detail = strings.Join(strings.Fields(detail), " ")
	m.lines = append(m.lines, strings.Join([]string{client, protocol, style, operation, status, detail}, "\t"))
}

// run é uma passada de um cliente por um protocolo e um estilo de endereço, contra um servidor novo.
type run struct {
	matrix   *matrix
	client   string
	protocol string
	style    string
	server   *Server
	endpoint string
}

func (r *run) record(operation, status, detail string) {
	r.matrix.add(r.client, r.protocol, r.style, operation, status, detail)
}

// TestMatriz é lento e exige os SDKs instalados: roda por make matriz, que aponta em BLOBYARD_MATRIZ o
// arquivo de resultados. BLOBYARD_CLIENTES limita os clientes, para depurar um só.
func TestMatriz(t *testing.T) {
	output := os.Getenv("BLOBYARD_MATRIZ")
	if output == "" {
		t.Skip("rode make matriz")
	}
	results := &matrix{}
	t.Cleanup(func() {
		if err := os.WriteFile(output, []byte(strings.Join(results.lines, "\n")+"\n"), 0o644); err != nil {
			t.Error(err)
		}
	})

	clients := []struct {
		name string
		run  func(t *testing.T, r *run)
	}{
		{"go", runGoClient},
		{"cli", external("bash", "cli/completo.sh")},
		{"js", external("node", "js/teste.mjs")},
		{"php", external("php", "php/teste.php")},
	}
	wanted := strings.Fields(os.Getenv("BLOBYARD_CLIENTES"))
	_, unresolved := net.LookupHost("blobyard-matriz.localhost")

	for _, client := range clients {
		if len(wanted) > 0 && !slices.Contains(wanted, client.name) {
			continue
		}
		for _, protocol := range []string{"HTTP", "HTTPS"} {
			for _, style := range []string{pathStyle, virtualStyle} {
				t.Run(client.name+"/"+protocol+"/"+style, func(t *testing.T) {
					r := &run{matrix: results, client: client.name, protocol: protocol, style: style}
					if style == virtualStyle && unresolved != nil {
						r.record("*", notRun, "<bucket>.localhost não resolve")
						t.Skip(unresolved)
					}
					options := ServerOptions{TLS: protocol == "HTTPS"}
					if style == virtualStyle {
						options.Domain = "localhost"
					}
					r.server = StartServer(t, options)
					r.endpoint = r.server.Endpoint
					if style == virtualStyle {
						r.endpoint = strings.Replace(r.endpoint, "127.0.0.1", "localhost", 1)
					}
					client.run(t, r)
				})
			}
		}
	}
}

// external roda o script de um cliente de fora do Go e recolhe as linhas
// "resultado<TAB>operação<TAB>situação<TAB>detalhe" da saída.
func external(program, script string) func(t *testing.T, r *run) {
	return func(t *testing.T, r *run) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		command := exec.CommandContext(ctx, program, filepath.Join("..", script))
		style := "path"
		if r.style == virtualStyle {
			style = "virtual"
		}
		command.Env = append(os.Environ(),
			"BLOBYARD_BIN="+binary,
			"BLOBYARD_ENDPOINT="+r.endpoint,
			"BLOBYARD_STYLE="+style,
			"BLOBYARD_PORT="+strconv.Itoa(r.server.Port),
			"BLOBYARD_CA="+r.server.CA,
			"NODE_EXTRA_CA_CERTS="+r.server.CA,
			"AWS_ACCESS_KEY_ID="+accessKey,
			"AWS_SECRET_ACCESS_KEY="+secretKey,
			"AWS_SESSION_TOKEN=",
		)
		var diagnostics bytes.Buffer
		command.Stderr = &diagnostics
		output, runErr := command.Output()

		scanner := bufio.NewScanner(bytes.NewReader(output))
		for scanner.Scan() {
			fields := strings.SplitN(scanner.Text(), "\t", 4)
			if len(fields) != 4 || fields[0] != "resultado" {
				continue
			}
			r.record(fields[1], fields[2], fields[3])
			if fields[2] == failed {
				t.Errorf("%s: %s", fields[1], fields[3])
			}
		}
		if runErr != nil || t.Failed() {
			t.Errorf("%s: %v\n%s", script, runErr, diagnostics.String())
		}
	}
}

// check roda uma operação da matriz e anota o resultado.
func (r *run) check(t *testing.T, operation string, test func() error) {
	t.Helper()
	if err := test(); err != nil {
		r.record(operation, failed, err.Error())
		t.Errorf("%s: %v", operation, err)
		return
	}
	r.record(operation, passed, "")
}

func expect(isTrue bool, format string, values ...any) error {
	if isTrue {
		return nil
	}
	return fmt.Errorf(format, values...)
}
