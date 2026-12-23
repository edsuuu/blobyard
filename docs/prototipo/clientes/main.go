// Protótipo descartável: o que os clientes oficiais da AWS mandam hoje e
// se a biblioteca padrão do Go basta para verificar SigV4 e aws-chunked.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"hash"
	"hash/crc32"
	"hash/crc64"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/feature/s3/manager"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

const (
	accessKey = "BLOBYARDPROTOKEY"
	secretKey = "blobyard-proto-secret-nao-e-segredo"
	region    = "us-east-1"
)

var (
	mu      sync.Mutex
	objects = map[string][]byte{}
	seen    = map[string]int{}
	crc64nv = crc64.MakeTable(0x9a6c9329ac4bc9b5)
)

func note(r *http.Request, mode, result string) {
	ua := r.UserAgent()
	if i := strings.IndexByte(ua, ' '); i > 0 {
		ua = ua[:i]
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	mu.Lock()
	seen[fmt.Sprintf("%-5s %-28s %-6s %-48s %s", scheme, ua, r.Method, mode, result)]++
	mu.Unlock()
}

func hmacSum(key []byte, s string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(s))
	return h.Sum(nil)
}

func signingKey(date string) []byte {
	return hmacSum(hmacSum(hmacSum(hmacSum([]byte("AWS4"+secretKey), date), region), "s3"), "aws4_request")
}

func hexSHA(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func awsEncode(s string, keepSlash bool) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '-', c == '.', c == '_', c == '~':
			b.WriteByte(c)
		case c == '/' && keepSlash:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func canonicalQuery(raw string, skipSig bool) string {
	var parts []string
	for _, kv := range strings.Split(raw, "&") {
		if kv == "" {
			continue
		}
		k, v, _ := strings.Cut(kv, "=")
		k, _ = url.QueryUnescape(k)
		v, _ = url.QueryUnescape(v)
		if skipSig && k == "X-Amz-Signature" {
			continue
		}
		parts = append(parts, awsEncode(k, false)+"="+awsEncode(v, false))
	}
	sort.Strings(parts)
	return strings.Join(parts, "&")
}

type authInfo struct {
	mode, date, scope, seedSig string
	key                        []byte
}

func verify(r *http.Request) (*authInfo, error) {
	var cred, signedHeaders, sig, amzDate, payload string
	presigned := r.URL.Query().Get("X-Amz-Algorithm") != ""
	if presigned {
		q := r.URL.Query()
		cred, signedHeaders, sig, amzDate = q.Get("X-Amz-Credential"), q.Get("X-Amz-SignedHeaders"), q.Get("X-Amz-Signature"), q.Get("X-Amz-Date")
		payload = "UNSIGNED-PAYLOAD"
		exp, _ := strconv.Atoi(q.Get("X-Amz-Expires"))
		t, err := time.Parse("20060102T150405Z", amzDate)
		if err != nil || time.Now().After(t.Add(time.Duration(exp)*time.Second)) {
			return nil, errors.New("presign expirado ou data inválida")
		}
	} else {
		h := r.Header.Get("Authorization")
		if !strings.HasPrefix(h, "AWS4-HMAC-SHA256 ") {
			return nil, errors.New("sem Authorization SigV4")
		}
		for _, f := range strings.Split(strings.TrimPrefix(h, "AWS4-HMAC-SHA256 "), ",") {
			k, v, _ := strings.Cut(strings.TrimSpace(f), "=")
			switch k {
			case "Credential":
				cred = v
			case "SignedHeaders":
				signedHeaders = v
			case "Signature":
				sig = v
			}
		}
		amzDate = r.Header.Get("X-Amz-Date")
		payload = r.Header.Get("X-Amz-Content-Sha256")
	}
	c := strings.Split(cred, "/")
	if len(c) != 5 || c[0] != accessKey {
		return nil, fmt.Errorf("credencial desconhecida %q", cred)
	}
	scope := strings.Join(c[1:], "/")
	var ch strings.Builder
	for _, name := range strings.Split(signedHeaders, ";") {
		var v string
		switch name {
		case "host":
			v = r.Host
		case "content-length":
			v = r.Header.Get("Content-Length")
			if v == "" {
				v = strconv.FormatInt(r.ContentLength, 10)
			}
		case "transfer-encoding":
			v = strings.Join(r.TransferEncoding, ",")
		default:
			v = strings.Join(r.Header.Values(name), ",")
		}
		ch.WriteString(name + ":" + strings.Join(strings.Fields(v), " ") + "\n")
	}
	canon := strings.Join([]string{r.Method, awsEncode(r.URL.Path, true), canonicalQuery(r.URL.RawQuery, presigned), ch.String(), signedHeaders, payload}, "\n")
	sts := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + hexSHA([]byte(canon))
	key := signingKey(c[1])
	want := hex.EncodeToString(hmacSum(key, sts))
	if subtle.ConstantTimeCompare([]byte(want), []byte(sig)) != 1 {
		return nil, fmt.Errorf("assinatura não confere\ncanonical:\n%s", canon)
	}
	mode := payload
	if len(payload) == 64 {
		mode = "sha256-literal"
	}
	if presigned {
		mode = "presigned(" + payload + ")"
	}
	return &authInfo{mode: mode, date: amzDate, scope: scope, seedSig: sig, key: key}, nil
}

// decodeChunked lê aws-chunked, confere assinatura de cada pedaço quando houver
// e devolve os dados e os trailers.
func decodeChunked(body io.Reader, a *authInfo, signed bool) ([]byte, map[string]string, error) {
	br := bufio.NewReader(body)
	var out bytes.Buffer
	prev := a.seedSig
	emptyHash := hexSHA(nil)
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return nil, nil, fmt.Errorf("cabeçalho de pedaço: %w", err)
		}
		line = strings.TrimRight(line, "\r\n")
		sizeHex, ext, _ := strings.Cut(line, ";")
		size, err := strconv.ParseInt(sizeHex, 16, 64)
		if err != nil {
			return nil, nil, fmt.Errorf("tamanho de pedaço %q", line)
		}
		chunk := make([]byte, size)
		if _, err := io.ReadFull(br, chunk); err != nil {
			return nil, nil, err
		}
		if signed {
			got := strings.TrimPrefix(ext, "chunk-signature=")
			sts := "AWS4-HMAC-SHA256-PAYLOAD\n" + a.date + "\n" + a.scope + "\n" + prev + "\n" + emptyHash + "\n" + hexSHA(chunk)
			want := hex.EncodeToString(hmacSum(a.key, sts))
			if want != got {
				return nil, nil, fmt.Errorf("assinatura do pedaço não confere (tamanho %d)", size)
			}
			prev = want
		}
		if size == 0 {
			break
		}
		out.Write(chunk)
		if _, err := br.Discard(2); err != nil {
			return nil, nil, err
		}
	}
	trailers := map[string]string{}
	var raw strings.Builder
	for {
		line, err := br.ReadString('\n')
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		k, v, _ := strings.Cut(line, ":")
		k = strings.ToLower(strings.TrimSpace(k))
		if k == "x-amz-trailer-signature" {
			sts := "AWS4-HMAC-SHA256-TRAILER\n" + a.date + "\n" + a.scope + "\n" + prev + "\n" + hexSHA([]byte(raw.String()))
			if hex.EncodeToString(hmacSum(a.key, sts)) != strings.TrimSpace(v) {
				return nil, nil, errors.New("assinatura do trailer não confere")
			}
			trailers[k] = "ok"
		} else {
			trailers[k] = strings.TrimSpace(v)
			raw.WriteString(k + ":" + strings.TrimSpace(v) + "\n")
		}
		if err != nil {
			break
		}
	}
	return out.Bytes(), trailers, nil
}

func checksumOf(name string, data []byte) (string, bool) {
	var h hash.Hash
	switch name {
	case "x-amz-checksum-crc32":
		h = crc32.NewIEEE()
	case "x-amz-checksum-crc32c":
		h = crc32.New(crc32.MakeTable(crc32.Castagnoli))
	case "x-amz-checksum-crc64nvme":
		h = crc64.New(crc64nv)
	case "x-amz-checksum-sha256":
		h = sha256.New()
	default:
		return "", false
	}
	h.Write(data)
	return base64.StdEncoding.EncodeToString(h.Sum(nil)), true
}

func fail(w http.ResponseWriter, r *http.Request, mode string, code int, s3code string, err error) {
	note(r, mode, "FALHOU "+s3code)
	fmt.Fprintf(os.Stderr, "FALHA %s %s: %v\n", r.Method, r.URL.Path, err)
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(code)
	fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?><Error><Code>%s</Code><Message>%s</Message></Error>`, s3code, "proto")
}

func handler(w http.ResponseWriter, r *http.Request) {
	a, err := verify(r)
	if err != nil {
		fail(w, r, "?", 403, "SignatureDoesNotMatch", err)
		return
	}
	path := r.URL.Path
	q := r.URL.Query()
	amz := func() string {
		var hs []string
		for k, v := range r.Header {
			lk := strings.ToLower(k)
			if strings.HasPrefix(lk, "x-amz-checksum") || strings.HasPrefix(lk, "x-amz-sdk-checksum") || lk == "x-amz-trailer" {
				hs = append(hs, lk+"="+v[0])
			}
		}
		sort.Strings(hs)
		return strings.Join(hs, " ")
	}
	switch {
	case r.Method == "POST" && q.Has("uploads"):
		note(r, "MPU-CREATE "+amz(), "ok")
		w.Header().Set("Content-Type", "application/xml")
		fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?><InitiateMultipartUploadResult><Bucket>b</Bucket><Key>%s</Key><UploadId>up1</UploadId></InitiateMultipartUploadResult>`, strings.TrimPrefix(path, "/b/"))
	case r.Method == "POST" && q.Has("uploadId"):
		body, _ := io.ReadAll(r.Body)
		one := string(body)
		if i := strings.Index(one, "</Part>"); i > 0 {
			one = one[:i+7] + "..."
		}
		note(r, "MPU-COMPLETE "+amz()+" body="+one, "ok")
		w.Header().Set("Content-Type", "application/xml")
		fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?><CompleteMultipartUploadResult><Bucket>b</Bucket><Key>k</Key><ETag>"d41d8cd98f00b204e9800998ecf8427e-3"</ETag></CompleteMultipartUploadResult>`)
	case r.Method == "PUT" && strings.Count(path, "/") == 1:
		note(r, a.mode, "ok")
	case r.Method == "PUT":
		var data []byte
		trailers := map[string]string{}
		switch a.mode {
		case "STREAMING-AWS4-HMAC-SHA256-PAYLOAD", "STREAMING-AWS4-HMAC-SHA256-PAYLOAD-TRAILER":
			data, trailers, err = decodeChunked(r.Body, a, true)
		case "STREAMING-UNSIGNED-PAYLOAD-TRAILER":
			data, trailers, err = decodeChunked(r.Body, a, false)
		default:
			data, err = io.ReadAll(r.Body)
			if err == nil && a.mode == "sha256-literal" && hexSHA(data) != r.Header.Get("X-Amz-Content-Sha256") {
				err = errors.New("sha256 do corpo não confere")
			}
		}
		if err != nil {
			fail(w, r, a.mode, 400, "BadDigest", err)
			return
		}
		if dl := r.Header.Get("X-Amz-Decoded-Content-Length"); dl != "" && dl != strconv.Itoa(len(data)) {
			fail(w, r, a.mode, 400, "IncompleteBody", fmt.Errorf("decoded %s != %d", dl, len(data)))
			return
		}
		extra := ""
		for name, vals := range r.Header {
			name = strings.ToLower(name)
			if want, ok := checksumOf(name, data); ok {
				if want != vals[0] {
					fail(w, r, a.mode, 400, "BadDigest", fmt.Errorf("%s cabeçalho", name))
					return
				}
				extra += " +hdr:" + strings.TrimPrefix(name, "x-amz-checksum-")
			}
		}
		for name, v := range trailers {
			if want, ok := checksumOf(name, data); ok {
				if want != v {
					fail(w, r, a.mode, 400, "BadDigest", fmt.Errorf("%s trailer %s != %s", name, v, want))
					return
				}
				extra += " +trailer:" + strings.TrimPrefix(name, "x-amz-checksum-")
				w.Header().Set(name, v)
			}
		}
		if r.Header.Get("Content-MD5") != "" {
			extra += " +md5"
		}
		if len(r.TransferEncoding) > 0 {
			extra += " +te:" + strings.Join(r.TransferEncoding, ",")
		}
		mu.Lock()
		objects[path] = data
		mu.Unlock()
		sum := md5.Sum(data)
		w.Header().Set("ETag", `"`+hex.EncodeToString(sum[:])+`"`)
		if q.Has("partNumber") {
			extra += " PART"
			if q.Get("partNumber") != "1" {
				extra += "(n)"
			}
		}
		note(r, a.mode+extra, "ok")
	case r.Method == "GET" && path == "/":
		w.Header().Set("Content-Type", "application/xml")
		io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><ListAllMyBucketsResult><Owner><ID>p</ID></Owner><Buckets><Bucket><Name>b</Name><CreationDate>2026-12-22T00:00:00.000Z</CreationDate></Bucket></Buckets></ListAllMyBucketsResult>`)
		note(r, a.mode, "ok")
	case r.Method == "GET" || r.Method == "HEAD":
		mu.Lock()
		data, ok := objects[path]
		mu.Unlock()
		if !ok {
			fail(w, r, a.mode, 404, "NoSuchKey", errors.New(path))
			return
		}
		sum := md5.Sum(data)
		w.Header().Set("ETag", `"`+hex.EncodeToString(sum[:])+`"`)
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.Header().Set("Last-Modified", time.Now().UTC().Format(http.TimeFormat))
		if r.Method == "GET" {
			w.Write(data)
		}
		note(r, a.mode, "ok")
	default:
		fail(w, r, a.mode, 501, "NotImplemented", errors.New(r.Method+" "+path))
	}
}

func selfSigned(dir string) (tls.Certificate, string) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "blobyard-proto"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, DNSNames: []string{"localhost"}}
	der, _ := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	kb, _ := x509.MarshalECPrivateKey(key)
	cert, _ := tls.X509KeyPair(certPEM, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}))
	ca := filepath.Join(dir, "ca.pem")
	os.WriteFile(ca, certPEM, 0o600)
	return cert, ca
}

type notSeekable struct{ r io.Reader }

func (n notSeekable) Read(p []byte) (int, error) { return n.r.Read(p) }

func goSDK(endpoint, ca string) {
	pool := x509.NewCertPool()
	pemBytes, _ := os.ReadFile(ca)
	pool.AppendCertsFromPEM(pemBytes)
	hc := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}
	cfg, cerr := config.LoadDefaultConfig(context.Background(), config.WithRegion(region), config.WithHTTPClient(hc),
		config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(accessKey, secretKey, "")))
	if cerr != nil {
		panic(cerr)
	}
	cl := s3.NewFromConfig(cfg, func(o *s3.Options) { o.BaseEndpoint = aws.String(endpoint); o.UsePathStyle = true })
	ctx := context.Background()
	check := func(what string, err error) {
		st := "ok"
		if err != nil {
			st = "ERRO: " + err.Error()
		}
		fmt.Printf("  go-sdk %-34s %s\n", what, st)
	}
	data := bytes.Repeat([]byte("blobyard é um pátio. "), 9000) // ~170 KiB
	_, err := cl.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String("b")})
	check("CreateBucket", err)
	_, err = cl.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String("b"), Key: aws.String("go/seek ável+é.txt"), Body: bytes.NewReader(data)})
	check("PutObject seekable", err)
	_, err = cl.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String("b"), Key: aws.String("go/stream"), Body: notSeekable{bytes.NewReader(data)}, ContentLength: aws.Int64(int64(len(data)))})
	check("PutObject não seekable", err)
	_, err = cl.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String("b"), Key: aws.String("go/c64"), Body: bytes.NewReader(data), ChecksumAlgorithm: types.ChecksumAlgorithmCrc64nvme})
	check("PutObject CRC64NVME", err)
	out, err := cl.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String("b"), Key: aws.String("go/seek ável+é.txt")})
	if err == nil {
		got, _ := io.ReadAll(out.Body)
		if !bytes.Equal(got, data) {
			err = errors.New("conteúdo diferente")
		}
	}
	check("GetObject e compara", err)
	big := make([]byte, 12<<20)
	rand.Read(big)
	_, err = manager.NewUploader(cl).Upload(ctx, &s3.PutObjectInput{Bucket: aws.String("b"), Key: aws.String("go/mpu"), Body: bytes.NewReader(big)})
	check("manager.Upload 12 MiB (multipart)", err)
	ps := s3.NewPresignClient(cl)
	pu, err := ps.PresignPutObject(ctx, &s3.PutObjectInput{Bucket: aws.String("b"), Key: aws.String("go/presigned")}, s3.WithPresignExpires(time.Minute))
	if err == nil {
		req, _ := http.NewRequest("PUT", pu.URL, bytes.NewReader(data))
		var resp *http.Response
		if resp, err = hc.Do(req); err == nil && resp.StatusCode != 200 {
			err = fmt.Errorf("status %d", resp.StatusCode)
		}
	}
	check("presigned PUT via net/http", err)
	pg, err := ps.PresignGetObject(ctx, &s3.GetObjectInput{Bucket: aws.String("b"), Key: aws.String("go/presigned")}, s3.WithPresignExpires(time.Minute))
	if err == nil {
		var resp *http.Response
		if resp, err = hc.Get(pg.URL); err == nil {
			got, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != 200 || !bytes.Equal(got, data) {
				err = fmt.Errorf("status %d, iguais=%v", resp.StatusCode, bytes.Equal(got, data))
			}
		}
	}
	check("presigned GET via net/http", err)
	// Assinatura adulterada tem de ser recusada.
	bad := strings.Replace(pg.URL, "X-Amz-Signature=", "X-Amz-Signature=0", 1)
	if resp, err := hc.Get(bad); err == nil && resp.StatusCode == 403 {
		check("presigned adulterado dá 403", nil)
	} else {
		check("presigned adulterado dá 403", fmt.Errorf("resp=%v err=%v", resp, err))
	}
}

func awsCLI(bin, endpoint, ca, dir string) {
	env := append(os.Environ(), "AWS_ACCESS_KEY_ID="+accessKey, "AWS_SECRET_ACCESS_KEY="+secretKey, "AWS_DEFAULT_REGION="+region,
		"AWS_CONFIG_FILE="+filepath.Join(dir, "awsconfig"), "AWS_SHARED_CREDENTIALS_FILE=/dev/null", "AWS_CA_BUNDLE="+ca, "AWS_EC2_METADATA_DISABLED=true")
	src := filepath.Join(dir, "src.bin")
	data := make([]byte, 3<<20)
	rand.Read(data)
	os.WriteFile(src, data, 0o600)
	run := func(what string, args ...string) string {
		cmd := exec.Command(bin, append([]string{"--endpoint-url", endpoint}, args...)...)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		st := "ok"
		if err != nil {
			st = "ERRO: " + strings.TrimSpace(string(out))
		}
		fmt.Printf("  aws-cli %-33s %s\n", what, st)
		return strings.TrimSpace(string(out))
	}
	run("s3 mb", "s3", "mb", "s3://b")
	run("s3 cp upload", "s3", "cp", src, "s3://b/cli/cp.bin", "--only-show-errors")
	run("s3api put-object", "s3api", "put-object", "--bucket", "b", "--key", "cli/api.bin", "--body", src)
	run("s3api put-object sha256", "s3api", "put-object", "--bucket", "b", "--key", "cli/sha.bin", "--body", src, "--checksum-algorithm", "SHA256")
	run("s3api put-object crc64nvme", "s3api", "put-object", "--bucket", "b", "--key", "cli/c64.bin", "--body", src, "--checksum-algorithm", "CRC64NVME")
	bigf := filepath.Join(dir, "big.bin")
	bigd := make([]byte, 20<<20)
	rand.Read(bigd)
	os.WriteFile(bigf, bigd, 0o600)
	run("s3 cp 20 MiB (multipart)", "s3", "cp", bigf, "s3://b/cli/big.bin", "--only-show-errors")
	dst := filepath.Join(dir, "dst.bin")
	run("s3 cp download", "s3", "cp", "s3://b/cli/cp.bin", dst, "--only-show-errors")
	got, _ := os.ReadFile(dst)
	fmt.Printf("  aws-cli %-33s %v\n", "download igual ao original", bytes.Equal(got, data))
	u0 := run("s3 presign (padrão)", "s3", "presign", "s3://b/cli/cp.bin", "--expires-in", "60")
	fmt.Printf("  aws-cli presign padrão usa SigV4? %v\n", strings.Contains(u0, "X-Amz-Algorithm"))
	os.WriteFile(filepath.Join(dir, "awsconfig"), []byte("[default]\ns3 =\n    signature_version = s3v4\n"), 0o600)
	u := run("s3 presign s3v4", "s3", "presign", "s3://b/cli/cp.bin", "--expires-in", "60")
	out, err := exec.Command("curl", "-s", "--cacert", ca, "-o", dst+".2", "-w", "%{http_code}", u).CombinedOutput()
	got, _ = os.ReadFile(dst + ".2")
	fmt.Printf("  aws-cli %-33s http=%s err=%v iguais=%v\n", "presign + curl", out, err, bytes.Equal(got, data))
}

func main() {
	dir := os.Args[1]
	os.Setenv("AWS_CONFIG_FILE", "/dev/null")
	os.Setenv("AWS_SHARED_CREDENTIALS_FILE", "/dev/null")
	os.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	os.Remove(filepath.Join(dir, "awsconfig"))
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], crc64.Checksum([]byte("123456789"), crc64nv))
	fmt.Printf("crc64nvme(123456789)=%x (esperado ae8b14860a799888)\n", b)
	cert, ca := selfSigned(dir)
	go http.ListenAndServe("127.0.0.1:4160", http.HandlerFunc(handler))
	srv := &http.Server{Addr: "127.0.0.1:4161", Handler: http.HandlerFunc(handler), TLSConfig: &tls.Config{Certificates: []tls.Certificate{cert}}}
	go srv.ListenAndServeTLS("", "")
	time.Sleep(300 * time.Millisecond)
	for _, ep := range []string{"http://127.0.0.1:4160", "https://127.0.0.1:4161"} {
		fmt.Println(ep)
		goSDK(ep, ca)
		if len(os.Args) > 2 {
			awsCLI(os.Args[2], ep, ca, dir)
		}
	}
	fmt.Println("\nmodos observados (esquema, cliente, método, x-amz-content-sha256 e extras, resultado, vezes):")
	var lines []string
	for k, n := range seen {
		lines = append(lines, fmt.Sprintf("%s x%d", k, n))
	}
	sort.Strings(lines)
	fmt.Println(strings.Join(lines, "\n"))
}
