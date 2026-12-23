package main

import (
	"slices"
	"strings"
	"testing"
)

// complete devolve uma linha "passou" para tudo o que a matriz exige.
func complete() []string {
	lines := []string{}
	for _, client := range clients {
		lines = append(lines, client.id+"\tHTTP\tcaminho\tversão\tpassou\tversão-de-"+client.id)
		for _, combination := range combinations {
			for _, operation := range requiredBy(client.id) {
				lines = append(lines, strings.Join([]string{client.id, combination.protocol, combination.style, operation, passed, ""}, "\t"))
			}
		}
	}
	return lines
}

func line(client, operation, status, detail string) string {
	return strings.Join([]string{client, "HTTPS", "host virtual", operation, status, detail}, "\t")
}

func replace(lines []string, client, operation, with string) []string {
	prefix := line(client, operation, "", "")
	prefix = prefix[:len(prefix)-1]
	position := slices.IndexFunc(lines, func(candidate string) bool { return strings.HasPrefix(candidate, prefix) })
	if with == "" {
		return slices.Delete(lines, position, position+1)
	}
	lines[position] = with
	return lines
}

func TestRender(t *testing.T) {
	tests := []struct {
		name     string
		lines    []string
		problems int
		wanted   []string
	}{
		{"tudo passou", complete(), 0, []string{"versão-de-php", "2026-01-02", "passou 4/4", "não se aplica"}},
		{"nada rodou", nil, len(complete()) - len(clients), []string{"não executado"}},
		{"uma falha reprova", replace(complete(), "js", "Range", line("js", "Range", failed, "veio tudo")), 1, []string{"falhou (HTTPS host virtual)", "veio tudo"}},
		{"célula que não rodou reprova", replace(complete(), "cli", "Range", ""), 1, []string{"não executado (HTTPS host virtual)"}},
		{"operação desconhecida reprova", append(complete(), line("go", "Rnge", passed, "")), 1, nil},
		{"situação desconhecida reprova", replace(complete(), "go", "Range", line("go", "Range", "talvez", "")), 2, nil},
		{"falha não é coberta por passou repetido", append(replace(complete(), "go", "Range", line("go", "Range", failed, "x")), line("go", "Range", passed, "")), 1, []string{"falhou (HTTPS host virtual)"}},
		{"nome que não resolve não reprova", append(withoutCombination(complete(), "php"), line("php", "*", notRun, "<bucket>.localhost não resolve")), 0, []string{"não executado (HTTPS host virtual)", "localhost não resolve"}},
		{"chave normalizada pelo cliente não reprova", replace(complete(), "php", "chave a/../b", line("php", "chave a/../b", normalized, "libcurl")), 0, []string{"normalizada pelo cliente", "libcurl"}},
		{"caminho do dono não vai para o documento", replace(complete(), "go", "Range", line("go", "Range", failed, "em /Us"+"ers/fulano/projeto/x.go")), 1, []string{"~/projeto/x.go"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			document, problems := render(tt.lines, "2026-01-02")
			if len(problems) != tt.problems {
				t.Errorf("%d problemas, esperados %d: %v", len(problems), tt.problems, problems[:min(len(problems), 5)])
			}
			for _, wanted := range tt.wanted {
				if !strings.Contains(document, wanted) {
					t.Errorf("o documento não traz %q", wanted)
				}
			}
			if strings.Contains(document, "/Users/") {
				t.Error("o documento traz um caminho da máquina")
			}
		})
	}
}

func withoutCombination(lines []string, client string) []string {
	prefix := client + "\tHTTPS\thost virtual\t"
	return slices.DeleteFunc(lines, func(candidate string) bool { return strings.HasPrefix(candidate, prefix) })
}
