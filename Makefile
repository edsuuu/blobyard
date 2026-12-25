export GOMAXPROCS := 2
export GOFLAGS := -p=2

# completo.sh é a passada lenta da matriz: roda por make matriz.
CLI_SCRIPTS := $(filter-out compat/cli/env.sh compat/cli/completo.sh,$(wildcard compat/cli/*.sh))

.PHONY: build test ci site-check screens sdks compat compat-cli fio matriz medir

build:
	go build -o bin/blobyard ./cmd/blobyard

test:
	go vet ./...
	go test -race ./...

# Tudo o que o CI roda em um sistema.
ci: test sdks compat compat-cli

site-check:
	node qa/site.mjs

# Telas do console, a página e o design system no Chromium, no Firefox e no WebKit.
screens:
	cd qa && npm ci --no-audit --no-fund --loglevel=error && npx playwright install $(if $(CI),--with-deps) && npx playwright test

# SDKs JavaScript e PHP nas versões dos arquivos de trava.
sdks:
	cd compat/js && npm ci --no-audit --no-fund --loglevel=error
	cd compat/php && composer install --no-interaction --no-progress --quiet

compat:
	cd compat && go vet ./... && go test -count=1 ./go/

compat-cli: build
	@set -e; for script in $(CLI_SCRIPTS); do echo "$$script"; $$script; done

fio: test build
	cd compat && go vet ./... && go test -count=1 -run TestFio ./go/
	compat/cli/fio.sh

# Os resultados crus ficam para conferência; a rodada seguinte os sobrescreve.
MATRIX_RESULTS := $(CURDIR)/compat/matriz/resultados.tsv

# Lento: cada passada do AWS CLI abre um processo por operação. O prazo longo evita que o go test
# mate a suíte no meio e deixe servidor para trás.
matriz: sdks
	cd compat && go test -count=1 ./matriz/
	: >$(MATRIX_RESULTS)
	@status=0; \
	(cd compat && BLOBYARD_MATRIZ=$(MATRIX_RESULTS) go test -count=1 -timeout 90m -run 'TestMatriz$$' ./go/) || status=1; \
	(cd compat && go run ./matriz $(MATRIX_RESULTS) ../docs/compatibilidade.md) || status=1; \
	exit $$status

medir:
	cd compat && BLOBYARD_MEDIR=$(CURDIR)/docs/medicoes.md go test -count=1 -timeout 30m -run 'TestMedicoes$$' -v ./go/
