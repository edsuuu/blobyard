package store

import (
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// Roda o script de docs/formato.md como está no documento: é o socorro de quem não tem mais o blobyard.
func TestFormatoScript(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("sem python3")
	}
	document, err := os.ReadFile(filepath.Join("..", "..", "docs", "formato.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, after, _ := strings.Cut(string(document), "```python\n")
	script, _, found := strings.Cut(after, "```")
	if !found {
		t.Fatal("docs/formato.md sem o bloco python")
	}

	folder := t.TempDir()
	store := openStore(t, folder)
	put := func(bucket, key, content string) {
		t.Helper()
		if _, err := store.Put(bucket, key, Version{Size: int64(len(content))}, strings.NewReader(content), noChecks); err != nil {
			t.Fatal(err)
		}
	}
	for _, bucket := range []string{"um", "dois"} {
		if err := store.CreateBucket(bucket); err != nil {
			t.Fatal(err)
		}
		if err := store.SetVersioning(bucket, "Enabled"); err != nil {
			t.Fatal(err)
		}
	}
	put("um", "foto.jpg", "primeira")
	put("um", "foto.jpg", "segunda")
	put("um", "vazio", "")
	put("um", "album/foto.jpg", "outra chave que termina igual")
	put("dois", "foto.jpg", "do outro bucket")
	for bucket, key := range map[string]string{"um": "foto.jpg", "dois": "foto.jpg"} {
		if _, err := store.Delete(bucket, key, ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.Delete("um", "vazio", ""); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	extract := func(key string) []string {
		t.Helper()
		command := exec.Command(python, "-I", "-c", script, folder, key)
		command.Dir = t.TempDir()
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", key, err, output)
		}
		names, err := filepath.Glob(filepath.Join(command.Dir, "extraido-*"))
		if err != nil {
			t.Fatal(err)
		}
		contents := []string{}
		for _, name := range names {
			content, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			contents = append(contents, string(content))
		}
		sort.Strings(contents)
		return contents
	}

	if got, want := strings.Join(extract("foto.jpg"), "|"), "do outro bucket|primeira|segunda"; got != want {
		t.Errorf("foto.jpg = %q, queria %q", got, want)
	}
	if got := extract("vazio"); len(got) != 1 || got[0] != "" {
		t.Errorf("vazio = %q, queria um arquivo vazio", got)
	}
}
