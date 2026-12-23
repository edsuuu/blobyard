// Comando matriz lê os resultados de compat/go/matriz_test.go e escreve docs/compatibilidade.md. Sai com
// erro quando alguma operação da v1 falhou ou não rodou em algum cliente.
//
//	go run ./matriz resultados.tsv ../docs/compatibilidade.md
package main

import (
	"cmp"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
)

var homeFolder = regexp.MustCompile(`/(Users|home)/[^/\s]+`)

const (
	passed       = "passou"
	failed       = "falhou"
	notRun       = "não executado"
	normalized   = "normalizada pelo cliente"
	versionEntry = "versão"
)

var clients = []struct{ id, name string }{
	{"go", "SDK Go"},
	{"cli", "AWS CLI"},
	{"js", "SDK JavaScript"},
	{"php", "SDK PHP"},
}

var combinations = []struct{ protocol, style string }{
	{"HTTP", "caminho"},
	{"HTTP", "host virtual"},
	{"HTTPS", "caminho"},
	{"HTTPS", "host virtual"},
}

// sections é a lista do que a v1 oferece. Os nomes são os que os scripts de cada cliente anotam.
var sections = []struct {
	title      string
	operations []string
}{
	{"Assinatura e endereço", []string{"estilo de endereço conferido nas requisições", "segredo errado é recusado", "chave desconhecida é recusada"}},
	{"Buckets", []string{"CreateBucket", "HeadBucket", "ListBuckets", "GetBucketLocation", "GetBucketAcl", "PutBucketVersioning", "GetBucketVersioning", "DeleteBucket"}},
	{"Objetos", []string{
		"PutObject", "HeadObject", "GetObject", "metadados e cabeçalhos preservados", "x-amz-acl aceito no PUT e GetObjectAcl privada",
		"Range", "If-Match e If-None-Match no GET", "If-None-Match: * no PUT", "CopyObject", "DeleteObject", "DeleteObjects",
		"ciclo de versões e marcador de exclusão", "operação fora da v1 responde NotImplemented",
	}},
	{"Chaves", []string{"chave com espaço, acento, + e %", "chave de 1024 bytes", "chave a//b", "chave a/./b", "chave a/../b"}},
	{"Listagem", []string{"ListObjectsV2", "ListObjects", "ListObjectVersions"}},
	{"Multipart", []string{
		"CreateMultipartUpload", "UploadPart", "UploadPartCopy", "ListParts", "ListMultipartUploads", "CompleteMultipartUpload",
		"AbortMultipartUpload", "envio de 64 MiB em partes pela ferramenta do cliente",
	}},
	{"Integridade", []string{"checksum crc32", "checksum crc32c", "checksum crc64nvme", "checksum sha1", "checksum sha256", "checksum errado é recusado"}},
	{"URL assinada", []string{"URL assinada de GET", "URL assinada de PUT", "URL assinada com //, /./ e /../"}},
}

// notApplicable é o que um cliente não expõe. Só o que está aqui pode deixar de rodar.
var notApplicable = map[string]map[string]string{
	"cli": {"URL assinada de PUT": "o AWS CLI não assina URL de PUT"},
}

// unofficial é o que roda por um cliente que não é da AWS: aparece à parte, mas falha também reprova.
var unofficial = map[string][]string{
	"php": {"Flysystem (Laravel): gravar, ler, listar, copiar, mover e apagar"},
}

func requiredBy(client string) []string {
	operations := []string{}
	for _, section := range sections {
		for _, operation := range section.operations {
			if notApplicable[client][operation] == "" {
				operations = append(operations, operation)
			}
		}
	}
	return append(operations, unofficial[client]...)
}

type cellKey struct{ client, protocol, style, operation string }

type result struct{ status, detail string }

type report struct {
	cells    map[cellKey]result
	versions map[string]string
	problems []string
	notes    []string
}

// severity escolhe o que fica quando a mesma célula é anotada duas vezes.
var severity = map[string]int{passed: 0, normalized: 1, notRun: 2, failed: 3}

func read(lines []string) *report {
	r := &report{cells: map[cellKey]result{}, versions: map[string]string{}}
	for _, line := range lines {
		if line == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) != 6 {
			r.problems = append(r.problems, "linha inválida: "+line)
			continue
		}
		client, operation, status, detail := fields[0], fields[3], fields[4], fields[5]
		if operation == versionEntry {
			r.versions[client] = detail
			continue
		}
		if _, isKnown := severity[status]; !isKnown {
			r.problems = append(r.problems, fmt.Sprintf("situação desconhecida %q em %s", status, operation))
			status = failed
		}
		if operation != "*" && !slices.Contains(requiredBy(client), operation) {
			r.problems = append(r.problems, "operação desconhecida: "+client+" "+operation)
			continue
		}
		key := cellKey{client, fields[1], fields[2], operation}
		previous, isRepeated := r.cells[key]
		if isRepeated && severity[previous.status] >= severity[status] {
			continue
		}
		r.cells[key] = result{status, detail}
	}
	return r
}

// cell resume as quatro passadas de uma operação e anota o que reprova.
func (r *report) cell(client, operation string) string {
	if reason := notApplicable[client][operation]; reason != "" {
		return "não se aplica" + r.note(reason)
	}
	count, references := 0, ""
	exceptions := map[string][]string{}
	for _, combination := range combinations {
		where := combination.protocol + " " + combination.style
		found, hasRun := r.cells[cellKey{client, combination.protocol, combination.style, operation}]
		if !hasRun {
			excuse, isExcused := r.cells[cellKey{client, combination.protocol, combination.style, "*"}]
			if !isExcused {
				r.problems = append(r.problems, fmt.Sprintf("não rodou: %s, %s, %s", client, operation, where))
			}
			found = result{notRun, excuse.detail}
		}
		if found.status == failed {
			r.problems = append(r.problems, fmt.Sprintf("falhou: %s, %s, %s: %s", client, operation, where, found.detail))
		}
		if found.detail != "" {
			references = appendUnique(references, r.note(found.detail))
		}
		if found.status == passed {
			count++
			continue
		}
		exceptions[found.status] = append(exceptions[found.status], where)
	}

	if count == len(combinations) {
		return fmt.Sprintf("passou %d/%d", count, len(combinations)) + references
	}
	parts := []string{}
	if count > 0 {
		parts = append(parts, fmt.Sprintf("passou %d/%d", count, len(combinations)))
	}
	for _, status := range []string{failed, notRun, normalized} {
		wheres := exceptions[status]
		if len(wheres) == len(combinations) {
			parts = append(parts, status)
			continue
		}
		if len(wheres) > 0 {
			parts = append(parts, status+" ("+strings.Join(wheres, ", ")+")")
		}
	}
	return strings.Join(parts, "; ") + references
}

func appendUnique(references, reference string) string {
	if strings.Contains(references, reference) {
		return references
	}
	return references + reference
}

// note devolve a referência da nota, criando-a na primeira vez.
func (r *report) note(text string) string {
	text = strings.ReplaceAll(text, "|", "/")
	position := slices.Index(r.notes, text)
	if position < 0 {
		r.notes = append(r.notes, text)
		position = len(r.notes) - 1
	}
	return fmt.Sprintf(" [%d]", position+1)
}

func (r *report) table(document *strings.Builder, title string, operations []string) {
	fmt.Fprintf(document, "\n## %s\n\n| Operação |", title)
	for _, client := range clients {
		fmt.Fprintf(document, " %s |", client.name)
	}
	fmt.Fprintf(document, "\n|---|%s\n", strings.Repeat("---|", len(clients)))
	for _, operation := range operations {
		fmt.Fprintf(document, "| %s |", operation)
		for _, client := range clients {
			fmt.Fprintf(document, " %s |", r.cell(client.id, operation))
		}
		document.WriteString("\n")
	}
}

// render monta o documento e devolve o que reprova a matriz.
func render(lines []string, date string) (string, []string) {
	r := read(lines)
	document := &strings.Builder{}
	fmt.Fprintf(document, `# Compatibilidade do blobyard

Gerado por `+"`make matriz`"+` em %s. Não edite à mão.

Cada célula resume quatro passadas, cada uma contra um servidor novo em `+"`127.0.0.1`"+`: HTTP e HTTPS, em estilo de caminho e de host virtual (`+"`--domain localhost`"+`). "passou 4/4" quer dizer que passou nas quatro; o que foge disso diz em qual. Os números entre colchetes são as notas do fim.

## Clientes

| Cliente | Versão executada |
|---|---|
`, date)
	for _, client := range clients {
		fmt.Fprintf(document, "| %s | %s |\n", client.name, cmp.Or(r.versions[client.id], notRun))
	}
	for _, section := range sections {
		r.table(document, section.title, section.operations)
	}

	document.WriteString("\n## Fora dos clientes oficiais\n\n| O que | Resultado |\n|---|---|\n")
	for _, client := range clients {
		for _, operation := range unofficial[client.id] {
			fmt.Fprintf(document, "| %s | %s |\n", operation, r.cell(client.id, operation))
		}
	}

	document.WriteString(`
## O que nenhum cliente oficial daqui exercitou

| O que | Situação |
|---|---|
| Corpo em ` + "`STREAMING-AWS4-HMAC-SHA256-PAYLOAD`" + ` | vetor da AWS, sem cliente oficial |
| Corpo em ` + "`STREAMING-AWS4-HMAC-SHA256-PAYLOAD-TRAILER`" + ` | vetor da AWS, sem cliente oficial |
`)
	if !strings.HasPrefix(r.versions["cli"], "aws-cli/2") {
		document.WriteString("| AWS CLI v2 | não executado nesta máquina |\n")
	}
	if len(r.notes) > 0 {
		document.WriteString("\n## Notas\n\n")
		for position, note := range r.notes {
			fmt.Fprintf(document, "%d. %s\n", position+1, note)
		}
	}
	// A mensagem de uma falha pode trazer o caminho de quem rodou, e o documento é publicado.
	return homeFolder.ReplaceAllString(document.String(), "~"), r.problems
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "uso: matriz resultados.tsv compatibilidade.md")
		os.Exit(2)
	}
	content, err := os.ReadFile(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	document, problems := render(strings.Split(string(content), "\n"), time.Now().Format(time.DateOnly))
	if err := os.WriteFile(os.Args[2], []byte(document), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for _, problem := range problems {
		fmt.Fprintln(os.Stderr, problem)
	}
	if len(problems) > 0 {
		os.Exit(1)
	}
}
