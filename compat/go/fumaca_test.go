package compat

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// smoke roda o script de outro SDK em HTTP e em HTTPS: cada protocolo usa um modo de corpo.
func smoke(t *testing.T, installed, hint, program, script string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join("..", installed)); err != nil {
		t.Fatalf("falta instalar o SDK: %s", hint)
	}
	for name, encrypted := range map[string]bool{"HTTP": false, "HTTPS": true} {
		t.Run(name, func(t *testing.T) {
			server := StartServer(t, ServerOptions{TLS: encrypted})
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			command := exec.CommandContext(ctx, program, filepath.Join("..", script))
			command.Env = append(os.Environ(),
				"BLOBYARD_ENDPOINT="+server.Endpoint,
				"BLOBYARD_CA="+server.CA,
				"NODE_EXTRA_CA_CERTS="+server.CA,
				"AWS_ACCESS_KEY_ID="+accessKey,
				"AWS_SECRET_ACCESS_KEY="+secretKey,
				"AWS_SESSION_TOKEN=",
			)
			output, err := command.CombinedOutput()
			t.Logf("%s", output)
			if err != nil {
				t.Error(err)
			}
		})
	}
}

func TestFumacaJS(t *testing.T) {
	smoke(t, "js/node_modules", "cd compat/js && npm ci", "node", "js/fumaca.mjs")
}

func TestFumacaPHP(t *testing.T) {
	smoke(t, "php/vendor", "cd compat/php && composer install", "php", "php/fumaca.php")
}
