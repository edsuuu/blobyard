// Package console serve o console web e a API JSON dele. Só a chave raiz entra.
package console

import (
	"cmp"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"syscall"
	"time"

	"github.com/edsuuu/blobyard/internal/auth"
	"github.com/edsuuu/blobyard/internal/blob"
	"github.com/edsuuu/blobyard/internal/core"
	"github.com/edsuuu/blobyard/internal/sigv4"
	"github.com/edsuuu/blobyard/internal/store"
)

const (
	pageSize      = 200
	maxUploadSize = 5 << 30
	maxBodySize   = 64 << 10
	// defaultChecksum é o que a AWS calcula quando o cliente não escolhe.
	defaultChecksum = "crc64nvme"
)

// Settings é o que o console precisa saber sobre como o blobyard subiu.
type Settings struct {
	AccessKey  string
	Secret     string
	Region     string
	APIPort    string
	DataFolder string
}

type Server struct {
	store    *store.Store
	auth     *auth.Auth
	settings Settings
	sessions *sessions
	routes   *http.ServeMux
}

type handler func(w http.ResponseWriter, r *http.Request) error

// New monta o console. As chaves de objeto vão sempre na query: no caminho, o ServeMux juntaria
// "a//b" e "a/../b".
func New(objects *store.Store, keys *auth.Auth, settings Settings) *Server {
	s := &Server{store: objects, auth: keys, settings: settings, sessions: newSessions(), routes: http.NewServeMux()}

	s.routes.Handle("GET /", staticFiles())
	s.open("GET /healthz", s.healthz)
	s.open("POST /api/session", s.login)

	s.guarded("GET /api/session", s.currentSession)
	s.guarded("DELETE /api/session", s.logout)
	s.guarded("GET /api/buckets", s.listBuckets)
	s.guarded("POST /api/buckets", s.createBucket)
	s.guarded("DELETE /api/buckets/{bucket}", s.deleteBucket)
	s.guarded("PUT /api/buckets/{bucket}/versioning", s.setVersioning)
	s.guarded("GET /api/buckets/{bucket}/objects", s.listObjects)
	s.guarded("GET /api/buckets/{bucket}/object", s.showObject)
	s.guarded("PUT /api/buckets/{bucket}/object", s.upload)
	s.guarded("DELETE /api/buckets/{bucket}/object", s.deleteObject)
	s.guarded("GET /api/buckets/{bucket}/download", s.download)
	s.guarded("POST /api/buckets/{bucket}/restore", s.restore)
	s.guarded("POST /api/buckets/{bucket}/link", s.signLink)
	s.guarded("DELETE /api/buckets/{bucket}/uploads", s.abortUpload)
	s.guarded("GET /api/keys", s.listKeys)
	s.guarded("POST /api/keys", s.createKey)
	s.guarded("DELETE /api/keys/{key}", s.revokeKey)
	s.guarded("GET /api/health", s.health)
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	secure(w.Header())
	s.routes.ServeHTTP(w, r)
}

func (s *Server) open(pattern string, handle handler) {
	s.routes.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		if err := handle(w, r); err != nil {
			refuse(w, r, err)
		}
	})
}

// guarded exige sessão e, em tudo o que não é leitura, o token anti-CSRF dela.
func (s *Server) guarded(pattern string, handle handler) {
	s.open(pattern, func(w http.ResponseWriter, r *http.Request) error {
		_, found, isValid := s.sessions.find(r)
		if !isValid {
			return errNoSession
		}
		if r.Method != http.MethodGet && !isSame(r.Header.Get(csrfHeader), found.csrf) {
			return errForbidden
		}
		return handle(w, r)
	})
}

type failure struct {
	status  int
	message string
}

func (f *failure) Error() string {
	return f.message
}

var (
	errNoSession = &failure{status: http.StatusUnauthorized, message: "Sessão encerrada. Entre de novo."}
	errForbidden = &failure{status: http.StatusForbidden, message: "Requisição sem o token anti-CSRF. Recarregue a página."}
)

var causes = []struct {
	cause  error
	answer failure
}{
	{cause: auth.ErrUnknownKey, answer: failure{http.StatusNotFound, "A chave de acesso não existe."}},
	{cause: core.ErrInvalidBucketName, answer: failure{http.StatusBadRequest, "Nome de bucket inválido: de 3 a 63 caracteres entre letras minúsculas, números, ponto e hífen, começando e terminando em letra ou número."}},
	{cause: core.ErrKeyTooLong, answer: failure{http.StatusBadRequest, "O nome do objeto passa de 1024 bytes."}},
	{cause: core.ErrInvalidKey, answer: failure{http.StatusBadRequest, "Informe o nome do objeto."}},
	{cause: store.ErrNoSuchBucket, answer: failure{http.StatusNotFound, "O bucket não existe."}},
	{cause: store.ErrNoSuchKey, answer: failure{http.StatusNotFound, "O objeto não existe."}},
	{cause: store.ErrNoSuchVersion, answer: failure{http.StatusNotFound, "A versão não existe."}},
	{cause: store.ErrNoSuchUpload, answer: failure{http.StatusNotFound, "O envio já foi concluído ou abortado."}},
	{cause: store.ErrBucketExists, answer: failure{http.StatusConflict, "Já existe um bucket com esse nome."}},
	{cause: store.ErrBucketNotEmpty, answer: failure{http.StatusConflict, "O bucket não está vazio. Apague os objetos, as versões e os envios pendentes."}},
	{cause: store.ErrChanged, answer: failure{http.StatusConflict, "O objeto mudou durante a leitura. Tente de novo."}},
	{cause: store.ErrNoSpace, answer: failure{http.StatusInsufficientStorage, "Não há espaço em disco para este envio."}},
	{cause: store.ErrSuspended, answer: failure{http.StatusServiceUnavailable, "A escrita está suspensa por erro no índice. Reinicie o blobyard."}},
	{cause: store.ErrUncertain, answer: failure{http.StatusServiceUnavailable, "O índice não confirmou a gravação. A escrita fica suspensa até reiniciar o blobyard."}},
	{cause: store.ErrCorrupt, answer: failure{http.StatusInternalServerError, "O conteúdo no disco está danificado e não foi entregue. Restaure o segmento do backup."}},
}

func refuse(w http.ResponseWriter, r *http.Request, err error) {
	answer, isFailure := errors.AsType[*failure](err)
	if !isFailure {
		answer = &failure{status: http.StatusInternalServerError, message: "Erro interno. O log do servidor tem o detalhe."}
		for _, known := range causes {
			if errors.Is(err, known.cause) {
				answer = &known.answer
				break
			}
		}
	}
	if answer.status >= http.StatusInternalServerError {
		slog.Error("requisição do console falhou", "método", r.Method, "caminho", r.URL.Path, "erro", err)
	}
	writeJSON(w, answer.status, map[string]string{"error": answer.message})
}

func badRequest(message string) *failure {
	return &failure{status: http.StatusBadRequest, message: message}
}

func readJSON(w http.ResponseWriter, r *http.Request, into any) error {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodySize)).Decode(into); err != nil {
		return badRequest("O pedido não é um JSON válido.")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, content any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(content); err != nil {
		slog.Debug("resposta do console não entregue", "erro", err)
	}
}

func done(w http.ResponseWriter, status int) error {
	w.WriteHeader(status)
	return nil
}

type bucketRow struct {
	Name       string    `json:"name"`
	Created    time.Time `json:"created"`
	Versioning string    `json:"versioning"`
	Versions   int64     `json:"versions"`
	Bytes      int64     `json:"bytes"`
}

func (s *Server) listBuckets(w http.ResponseWriter, _ *http.Request) error {
	buckets, err := s.store.Buckets()
	if err != nil {
		return err
	}
	rows := []bucketRow{}
	for _, bucket := range buckets {
		rows = append(rows, bucketRow{Name: bucket.Name, Created: bucket.Created, Versioning: bucket.Versioning, Versions: bucket.Objects, Bytes: bucket.Bytes})
	}
	writeJSON(w, http.StatusOK, rows)
	return nil
}

func (s *Server) createBucket(w http.ResponseWriter, r *http.Request) error {
	var wanted struct{ Name string }
	if err := readJSON(w, r, &wanted); err != nil {
		return err
	}
	if err := core.ValidateBucketName(wanted.Name); err != nil {
		return err
	}
	if err := s.store.CreateBucket(wanted.Name); err != nil {
		return err
	}
	return done(w, http.StatusCreated)
}

func (s *Server) deleteBucket(w http.ResponseWriter, r *http.Request) error {
	if err := s.store.DeleteBucket(r.PathValue("bucket")); err != nil {
		return err
	}
	return done(w, http.StatusNoContent)
}

func (s *Server) setVersioning(w http.ResponseWriter, r *http.Request) error {
	var wanted struct{ Enabled bool }
	if err := readJSON(w, r, &wanted); err != nil {
		return err
	}
	versioning := core.VersioningSuspended
	if wanted.Enabled {
		versioning = core.VersioningEnabled
	}
	if err := s.store.SetVersioning(r.PathValue("bucket"), versioning); err != nil {
		return err
	}
	return done(w, http.StatusNoContent)
}

type entryRow struct {
	Key       string    `json:"key"`
	VersionID string    `json:"versionId"`
	Size      int64     `json:"size"`
	Modified  time.Time `json:"modified"`
	IsLatest  bool      `json:"isLatest"`
	Marker    bool      `json:"marker"`
	Corrupt   bool      `json:"corrupt"`
}

type nextPage struct {
	Key       string `json:"key"`
	VersionID string `json:"versionId"`
}

type page struct {
	Versioning string     `json:"versioning"`
	Prefixes   []string   `json:"prefixes"`
	Entries    []entryRow `json:"entries"`
	Next       *nextPage  `json:"next"`
}

func rowOf(key string, version store.Version, isLatest bool) entryRow {
	return entryRow{Key: key, VersionID: version.ID, Size: version.Size, Modified: version.Modified, IsLatest: isLatest, Marker: version.Marker, Corrupt: version.Corrupt}
}

// listObjects devolve uma pasta: os subprefixos e os objetos, ou todas as versões com versions=1.
func (s *Server) listObjects(w http.ResponseWriter, r *http.Request) error {
	bucket, err := s.store.Bucket(r.PathValue("bucket"))
	if err != nil {
		return err
	}
	asked := r.URL.Query()
	query := core.Query{Prefix: asked.Get("prefix"), Delimiter: "/", After: asked.Get("after"), Limit: pageSize}
	found := page{Versioning: bucket.Versioning, Entries: []entryRow{}}

	if asked.Get("versions") == "" {
		listed, err := s.store.List(bucket.Name, query)
		if err != nil {
			return err
		}
		found.Prefixes = listed.Prefixes
		for _, entry := range listed.Entries {
			found.Entries = append(found.Entries, rowOf(entry.Key, entry.Value, true))
		}
		if listed.IsTruncated {
			found.Next = &nextPage{Key: listed.Last}
		}
		writeJSON(w, http.StatusOK, found)
		return nil
	}

	listed, err := s.store.ListVersions(bucket.Name, query, asked.Get("afterVersion"))
	if err != nil {
		return err
	}
	found.Prefixes = listed.Prefixes
	for _, entry := range listed.Entries {
		found.Entries = append(found.Entries, rowOf(entry.Key, entry.Value.Version, entry.Value.IsLatest))
	}
	if listed.IsTruncated {
		found.Next = &nextPage{Key: listed.Last}
		last := len(listed.Entries) - 1
		if last >= 0 && listed.Entries[last].Key == listed.Last {
			found.Next.VersionID = listed.Entries[last].Value.Position()
		}
	}
	writeJSON(w, http.StatusOK, found)
	return nil
}

// target é o objeto que a requisição aponta.
func target(r *http.Request) (bucket, key, versionID string, err error) {
	bucket, key, versionID = r.PathValue("bucket"), r.URL.Query().Get("key"), r.URL.Query().Get("versionId")
	return bucket, key, versionID, core.ValidateKey(key)
}

func (s *Server) showObject(w http.ResponseWriter, r *http.Request) error {
	bucket, key, versionID, err := target(r)
	if err != nil {
		return err
	}
	version, err := s.store.Head(bucket, key, versionID)
	if err != nil {
		return err
	}
	var blocks int64
	for _, segment := range version.Segments {
		blocks += (segment.Size + blob.BlockSize - 1) / blob.BlockSize
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"key":       key,
		"versionId": version.ID,
		"marker":    version.Marker,
		"size":      version.Size,
		"etag":      version.ETag,
		"modified":  version.Modified,
		"headers":   version.Headers,
		"metadata":  version.Metadata,
		"checksums": version.Checksums,
		"corrupt":   version.Corrupt,
		"segments":  len(version.Segments),
		"blocks":    blocks,
	})
	return nil
}

// put grava pelo motor calculando ETag e checksum do que passa; size tem de ser o tamanho exato.
func (s *Server) put(bucket, key string, described store.Version, body io.Reader, algorithm string) error {
	etag := md5.New()
	checksum := core.NewChecksum(algorithm)
	if checksum == nil {
		algorithm, checksum = defaultChecksum, core.NewChecksum(defaultChecksum)
	}
	counted := &counter{}
	body = io.TeeReader(body, io.MultiWriter(etag, checksum, counted))
	_, err := s.store.Put(bucket, key, described, body, func() (store.Digest, error) {
		if counted.total != described.Size {
			return store.Digest{}, badRequest("O arquivo chegou incompleto. Envie de novo.")
		}
		return store.Digest{ETag: hex.EncodeToString(etag.Sum(nil)), Checksums: encoded(algorithm, checksum)}, nil
	})
	return err
}

func encoded(algorithm string, checksum hash.Hash) map[string]string {
	return map[string]string{algorithm: base64.StdEncoding.EncodeToString(checksum.Sum(nil))}
}

type counter struct{ total int64 }

func (c *counter) Write(content []byte) (int, error) {
	c.total += int64(len(content))
	return len(content), nil
}

// upload aceita um arquivo inteiro no corpo.
// ponytail: sem envio em partes, o teto é o do PUT simples; acima disso, AWS CLI ou SDK.
func (s *Server) upload(w http.ResponseWriter, r *http.Request) error {
	bucket, key, _, err := target(r)
	if err != nil {
		return err
	}
	if r.ContentLength < 0 {
		return &failure{status: http.StatusLengthRequired, message: "Informe o tamanho do arquivo."}
	}
	if r.ContentLength > maxUploadSize {
		return &failure{status: http.StatusRequestEntityTooLarge, message: "O console envia até 5 GiB. Para mais, use o AWS CLI."}
	}
	headers := map[string]string{"Content-Type": cmp.Or(r.Header.Get("Content-Type"), "binary/octet-stream")}
	if err := s.put(bucket, key, store.Version{Headers: headers, Size: r.ContentLength}, r.Body, defaultChecksum); err != nil {
		return err
	}
	return done(w, http.StatusCreated)
}

// restore regrava o conteúdo de uma versão antiga como a mais nova; a antiga fica onde está.
func (s *Server) restore(w http.ResponseWriter, r *http.Request) error {
	bucket, key, versionID, err := target(r)
	if err != nil {
		return err
	}
	version, reader, err := s.store.Get(bucket, key, versionID)
	if err != nil {
		return err
	}
	defer reader.Close()
	if version.Marker {
		return badRequest("Um marcador de exclusão não tem conteúdo. Apague o marcador para o objeto voltar.")
	}
	algorithm := ""
	for name := range version.Checksums {
		algorithm = name
	}
	described := store.Version{Headers: version.Headers, Metadata: version.Metadata, Size: version.Size}
	if err := s.put(bucket, key, described, reader, algorithm); err != nil {
		return err
	}
	return done(w, http.StatusCreated)
}

func (s *Server) deleteObject(w http.ResponseWriter, r *http.Request) error {
	bucket, key, versionID, err := target(r)
	if err != nil {
		return err
	}
	if _, err := s.store.Delete(bucket, key, versionID); err != nil {
		return err
	}
	return done(w, http.StatusNoContent)
}

// download entrega sempre como anexo: o conteúdo é de quem enviou e não pode rodar na origem que
// tem o cookie.
func (s *Server) download(w http.ResponseWriter, r *http.Request) error {
	bucket, key, versionID, err := target(r)
	if err != nil {
		return err
	}
	version, reader, err := s.store.Get(bucket, key, versionID)
	if err != nil {
		return err
	}
	defer reader.Close()
	if version.Marker {
		return store.ErrNoSuchKey
	}
	block, err := reader.Next()
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}

	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(key)})
	w.Header().Set("Content-Disposition", cmp.Or(disposition, "attachment"))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(version.Size, 10))
	for err == nil {
		if _, writeErr := w.Write(block); writeErr != nil {
			return nil
		}
		block, err = reader.Next()
	}
	if !errors.Is(err, io.EOF) {
		slog.Error("download cortado no meio", "bucket", bucket, "chave", key, "erro", err)
		panic(http.ErrAbortHandler)
	}
	return nil
}

func (s *Server) signLink(w http.ResponseWriter, r *http.Request) error {
	var wanted struct {
		Key       string
		VersionID string
		Expires   int64
		Endpoint  string
	}
	if err := readJSON(w, r, &wanted); err != nil {
		return err
	}
	if err := core.ValidateKey(wanted.Key); err != nil {
		return err
	}
	endpoint, err := url.Parse(wanted.Endpoint)
	if err != nil || endpoint.Scheme != "http" && endpoint.Scheme != "https" || endpoint.Host == "" ||
		endpoint.Path != "" && endpoint.Path != "/" || endpoint.RawQuery != "" || endpoint.User != nil {
		return badRequest("O endereço da API tem de ser como http://servidor:9000, sem caminho.")
	}
	bucket := r.PathValue("bucket")
	if _, err := s.store.Head(bucket, wanted.Key, wanted.VersionID); err != nil {
		return err
	}

	address := url.URL{Scheme: endpoint.Scheme, Host: endpoint.Host, Path: "/" + bucket + "/" + wanted.Key}
	if wanted.VersionID != "" {
		address.RawQuery = "versionId=" + sigv4.Encode(wanted.VersionID, false)
	}
	credential := sigv4.Credential{AccessKey: s.settings.AccessKey, Secret: s.settings.Secret, Region: s.settings.Region}
	signed, err := sigv4.Presign(http.MethodGet, address, credential, time.Duration(wanted.Expires)*time.Second, time.Now())
	if errors.Is(err, sigv4.ErrMalformed) {
		return badRequest("A validade tem de ficar entre 1 segundo e 7 dias.")
	}
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]string{"url": signed})
	return nil
}

type keyRow struct {
	AccessKey string    `json:"accessKey"`
	Secret    string    `json:"secret,omitempty"`
	Buckets   []string  `json:"buckets"`
	ReadOnly  bool      `json:"readOnly"`
	Created   time.Time `json:"created"`
}

func (s *Server) listKeys(w http.ResponseWriter, _ *http.Request) error {
	keys, err := s.auth.List()
	if err != nil {
		return err
	}
	rows := []keyRow{}
	for _, key := range keys {
		rows = append(rows, keyRow{AccessKey: key.AccessKey, Buckets: key.Buckets, ReadOnly: key.ReadOnly, Created: key.Created})
	}
	writeJSON(w, http.StatusOK, rows)
	return nil
}

// createKey é a única resposta que leva o segredo.
func (s *Server) createKey(w http.ResponseWriter, r *http.Request) error {
	var wanted struct {
		Buckets  []string
		ReadOnly bool
	}
	if err := readJSON(w, r, &wanted); err != nil {
		return err
	}
	if len(wanted.Buckets) == 0 {
		return badRequest("Escolha ao menos um bucket para a chave.")
	}
	mode := auth.Write
	if wanted.ReadOnly {
		mode = auth.Read
	}
	key, err := s.auth.Create(wanted.Buckets, mode)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, keyRow{AccessKey: key.AccessKey, Secret: key.Secret, Buckets: key.Buckets, ReadOnly: key.ReadOnly, Created: key.Created})
	return nil
}

func (s *Server) revokeKey(w http.ResponseWriter, r *http.Request) error {
	if err := s.auth.Revoke(r.PathValue("key")); err != nil {
		return err
	}
	return done(w, http.StatusNoContent)
}

type corruptedRow struct {
	Bucket    string `json:"bucket"`
	Key       string `json:"key"`
	VersionID string `json:"versionId"`
	Size      int64  `json:"size"`
}

type uploadRow struct {
	Bucket  string    `json:"bucket"`
	Key     string    `json:"key"`
	ID      string    `json:"id"`
	Created time.Time `json:"created"`
	Parts   int       `json:"parts"`
	Bytes   int64     `json:"bytes"`
}

type healthReport struct {
	Free            uint64         `json:"free"`
	Total           uint64         `json:"total"`
	Reserve         uint64         `json:"reserve"`
	Used            uint64         `json:"used"`
	WritesSuspended bool           `json:"writesSuspended"`
	LastScrub       *store.Scrub   `json:"lastScrub"`
	Corrupted       []corruptedRow `json:"corrupted"`
	Uploads         []uploadRow    `json:"uploads"`
	// MoreUploads avisa que a tela não mostra todos os envios pendentes.
	MoreUploads bool `json:"moreUploads"`
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) error {
	var disk syscall.Statfs_t
	if err := syscall.Statfs(s.settings.DataFolder, &disk); err != nil {
		return err
	}
	report := healthReport{
		Free:            uint64(disk.Bavail) * uint64(disk.Bsize),
		Total:           uint64(disk.Blocks) * uint64(disk.Bsize),
		Reserve:         s.store.Reserve,
		WritesSuspended: s.store.WritesSuspended(),
		Corrupted:       []corruptedRow{},
		Uploads:         []uploadRow{},
	}

	last, err := s.store.LastScrub()
	if err != nil {
		return err
	}
	if !last.Finished.IsZero() {
		report.LastScrub = &last
	}
	marked, err := s.store.Corrupted()
	if err != nil {
		return err
	}
	for _, object := range marked {
		report.Corrupted = append(report.Corrupted, corruptedRow{Bucket: object.Bucket, Key: object.Key, VersionID: object.Version.ID, Size: object.Version.Size})
	}

	buckets, err := s.store.Buckets()
	if err != nil {
		return err
	}
	for _, bucket := range buckets {
		report.Used += uint64(bucket.Bytes)
		if err := s.addUploads(&report, bucket.Name); err != nil {
			return err
		}
	}
	writeJSON(w, http.StatusOK, report)
	return nil
}

// addUploads mostra até pageSize envios por bucket.
func (s *Server) addUploads(report *healthReport, bucket string) error {
	listed, err := s.store.ListUploads(bucket, core.Query{Limit: pageSize}, "")
	if err != nil {
		return err
	}
	report.MoreUploads = report.MoreUploads || listed.IsTruncated
	for _, entry := range listed.Entries {
		upload := entry.Value
		_, parts, err := s.store.Parts(bucket, upload.Key, upload.ID)
		if errors.Is(err, store.ErrNoSuchUpload) {
			continue
		}
		if err != nil {
			return err
		}
		row := uploadRow{Bucket: bucket, Key: upload.Key, ID: upload.ID, Created: upload.Created, Parts: len(parts)}
		for _, part := range parts {
			row.Bytes += part.Size
		}
		report.Uploads = append(report.Uploads, row)
	}
	return nil
}

func (s *Server) abortUpload(w http.ResponseWriter, r *http.Request) error {
	bucket, key, _, err := target(r)
	if err != nil {
		return err
	}
	if err := s.store.AbortUpload(bucket, key, r.URL.Query().Get("uploadId")); err != nil {
		return err
	}
	return done(w, http.StatusNoContent)
}

// healthz responde sem sessão, para um monitor: 503 quando o blobyard parou de aceitar escrita.
func (s *Server) healthz(w http.ResponseWriter, _ *http.Request) error {
	if s.store.WritesSuspended() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "escrita suspensa"})
		return nil
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	return nil
}
