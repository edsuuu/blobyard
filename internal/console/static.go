package console

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed web
var embedded embed.FS

func staticFiles() http.Handler {
	files, err := fs.Sub(embedded, "web")
	if err != nil {
		panic(err)
	}
	return http.FileServerFS(files)
}

// secure vale para toda resposta, inclusive as de erro.
func secure(headers http.Header) {
	headers.Set("Content-Security-Policy", "default-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
	headers.Set("X-Content-Type-Options", "nosniff")
	headers.Set("Referrer-Policy", "no-referrer")
	headers.Set("Cache-Control", "no-store")
}
