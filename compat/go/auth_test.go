package compat

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// interceptor vê a requisição já assinada, logo antes de sair.
type interceptor struct {
	client *http.Client
	see    func(request *http.Request)
}

func (i interceptor) Do(request *http.Request) (*http.Response, error) {
	i.see(request)
	return i.client.Do(request)
}

func (s *Server) intercept(see func(request *http.Request)) func(*s3.Options) {
	return func(options *s3.Options) {
		options.HTTPClient = interceptor{client: s.HTTPClient(), see: see}
		options.RetryMaxAttempts = 1
	}
}

func TestAuthRecusas(t *testing.T) {
	server := StartServer(t, ServerOptions{})
	createBucket(t, server.Client())
	putObject(t, server.Client(), "k", []byte("intacto"))

	withKey := func(access, secret string) func(*s3.Options) {
		return func(options *s3.Options) {
			options.Credentials = aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
				return aws.Credentials{AccessKeyID: access, SecretAccessKey: secret}, nil
			})
		}
	}
	tests := []struct {
		name   string
		change func(*s3.Options)
		code   string
	}{
		{name: "segredo errado", code: "SignatureDoesNotMatch", change: withKey(accessKey, "outro-segredo-qualquer")},
		{name: "chave desconhecida", code: "InvalidAccessKeyId", change: withKey("OUTRACHAVE", secretKey)},
		{name: "relógio atrasado", code: "RequestTimeTooSkewed", change: func(options *s3.Options) {
			options.HTTPSignerV4 = lateSigner{HTTPSignerV4: v4.NewSigner()}
			options.RetryMaxAttempts = 1
		}},
		{name: "cabeçalho assinado adulterado", code: "SignatureDoesNotMatch", change: server.intercept(func(request *http.Request) {
			request.Header.Set("X-Amz-Meta-Dono", "outro")
		})},
		{name: "cabeçalho sem assinatura", code: "AccessDenied", change: server.intercept(func(request *http.Request) {
			request.Header.Set("X-Amz-Acl", "public-read")
		})},
		{name: "anônima", code: "AccessDenied", change: server.intercept(func(request *http.Request) {
			request.Header.Del("Authorization")
		})},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := server.Client(tt.change).PutObject(context.Background(), &s3.PutObjectInput{
				Bucket: aws.String(bucketName), Key: aws.String("k"), Body: strings.NewReader("trocado"), Metadata: map[string]string{"dono": "eu"},
			})
			wantCode(t, err, tt.code)
		})
	}
	wantObject(t, server.Client(), "k", []byte("intacto"))
}

// TestAuthEspacos cobre o nome de captura de tela do macOS, que leva U+202F antes de AM e PM: o
// SDK Go assina espaço Unicode e tab do meio como vieram, e apara os das pontas.
func TestAuthEspacos(t *testing.T) {
	server := StartServer(t, ServerOptions{})
	client := server.Client()
	createBucket(t, client)
	tests := []struct{ name, sent, want string }{
		{name: "U+202F", sent: "Captura 10.00\u202fPM.png", want: "Captura 10.00\u202fPM.png"},
		{name: "U+00A0", sent: "a\u00a0b", want: "a\u00a0b"},
		{name: "U+3000", sent: "a\u3000b", want: "a\u3000b"},
		{name: "Unicode na ponta", sent: "\u202fa\u3000b\u202f", want: "\u202fa\u3000b\u202f"},
		{name: "tab", sent: "a\tb", want: "a\tb"},
		{name: "ASCII repetido", sent: "  a  b ", want: "a  b"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := client.PutObject(context.Background(), &s3.PutObjectInput{
				Bucket: aws.String(bucketName), Key: aws.String(tt.name), Body: strings.NewReader("x"),
				ContentDisposition: aws.String(tt.sent), Metadata: map[string]string{"nome": tt.sent},
			})
			if err != nil {
				t.Fatal(err)
			}
			head, err := client.HeadObject(context.Background(), &s3.HeadObjectInput{Bucket: aws.String(bucketName), Key: aws.String(tt.name)})
			if err != nil {
				t.Fatal(err)
			}
			if disposition := aws.ToString(head.ContentDisposition); head.Metadata["nome"] != tt.want || disposition != tt.want {
				t.Errorf("metadado %q e Content-Disposition %q, esperado %q", head.Metadata["nome"], disposition, tt.want)
			}
		})
	}
}

type lateSigner struct {
	s3.HTTPSignerV4
}

func (l lateSigner) SignHTTP(ctx context.Context, credential aws.Credentials, request *http.Request, payloadHash, service, region string, now time.Time, options ...func(*v4.SignerOptions)) error {
	return l.HTTPSignerV4.SignHTTP(ctx, credential, request, payloadHash, service, region, now.Add(-16*time.Minute), options...)
}

func TestAuthHostVirtual(t *testing.T) {
	for name, encrypted := range map[string]bool{"HTTP": false, "HTTPS": true} {
		t.Run(name, func(t *testing.T) {
			server := StartServer(t, ServerOptions{TLS: encrypted, Domain: "localhost"})
			hosts := map[string]bool{}
			see := server.intercept(func(request *http.Request) { hosts[request.URL.Hostname()] = true })
			client := server.Client(see, func(options *s3.Options) {
				options.UsePathStyle = false
				options.BaseEndpoint = aws.String(strings.Replace(server.Endpoint, "127.0.0.1", "localhost", 1))
			})
			createBucket(t, client)
			putObject(t, client, "pasta/é +", []byte("virtual"))
			wantObject(t, client, "pasta/é +", []byte("virtual"))
			wantObject(t, server.Client(), "pasta/é +", []byte("virtual"))
			if len(hosts) != 1 || !hosts[bucketName+".localhost"] {
				t.Errorf("hosts usados: %v", hosts)
			}
		})
	}
}

// TestStreaming confere também o modo enviado: sem isso, uma mudança no SDK deixaria um modo sem
// teste em silêncio.
func TestStreaming(t *testing.T) {
	content := randomContent(t, 3<<20+17)
	tests := []struct {
		name string
		tls  bool
		body func() io.Reader
		mode string
		sign func(*s3.Options)
	}{
		{name: "HTTPS sem rebobinar", tls: true, mode: "STREAMING-UNSIGNED-PAYLOAD-TRAILER", body: func() io.Reader { return io.MultiReader(bytes.NewReader(content)) }},
		{name: "HTTPS rebobinável", tls: true, mode: "STREAMING-UNSIGNED-PAYLOAD-TRAILER", body: func() io.Reader { return bytes.NewReader(content) }},
		{name: "HTTPS sem conferir o corpo", tls: true, mode: "UNSIGNED-PAYLOAD", body: func() io.Reader { return bytes.NewReader(content) }, sign: func(options *s3.Options) {
			options.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
			options.APIOptions = append(options.APIOptions, v4.SwapComputePayloadSHA256ForUnsignedPayloadMiddleware)
		}},
		{name: "HTTP", body: func() io.Reader { return bytes.NewReader(content) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := StartServer(t, ServerOptions{TLS: tt.tls})
			createBucket(t, server.Client())
			var mode string
			change := []func(*s3.Options){server.intercept(func(request *http.Request) { mode = request.Header.Get("X-Amz-Content-Sha256") })}
			if tt.sign != nil {
				change = append(change, tt.sign)
			}
			client := server.Client(change...)
			for key, encoding := range map[string]*string{"sem-codificacao": nil, "gzip": aws.String("gzip")} {
				_, err := client.PutObject(context.Background(), &s3.PutObjectInput{
					Bucket: aws.String(bucketName), Key: aws.String(key), Body: tt.body(),
					ContentLength: aws.Int64(int64(len(content))), ContentEncoding: encoding,
				})
				if err != nil {
					t.Fatal(err)
				}
				isLiteral := tt.mode == "" && len(mode) == 64
				if mode != tt.mode && !isLiteral {
					t.Errorf("modo do corpo = %q, esperado %q", mode, tt.mode)
				}
				wantObject(t, server.Client(), key, content)
				head, err := server.Client().HeadObject(context.Background(), &s3.HeadObjectInput{Bucket: aws.String(bucketName), Key: aws.String(key)})
				if err != nil {
					t.Fatal(err)
				}
				if aws.ToString(head.ContentEncoding) != aws.ToString(encoding) {
					t.Errorf("%s: Content-Encoding = %q", key, aws.ToString(head.ContentEncoding))
				}
			}
		})
	}
}

// fetch usa a URL assinada como quem a recebeu: sem SDK e sem credencial.
func (s *Server) fetch(method, address, body string) (int, string) {
	s.t.Helper()
	request, err := http.NewRequest(method, address, strings.NewReader(body))
	if err != nil {
		s.t.Fatal(err)
	}
	response, err := s.HTTPClient().Do(request)
	if err != nil {
		s.t.Fatal(err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		s.t.Fatal(err)
	}
	return response.StatusCode, string(raw)
}

func TestPresign(t *testing.T) {
	ctx := context.Background()
	server := StartServer(t, ServerOptions{TLS: true})
	createBucket(t, server.Client())
	presigner := s3.NewPresignClient(server.Client())
	sign := func(expires time.Duration) (get, put string) {
		t.Helper()
		key := aws.String("pasta/é +%.txt")
		signedGet, err := presigner.PresignGetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(bucketName), Key: key}, s3.WithPresignExpires(expires))
		if err != nil {
			t.Fatal(err)
		}
		signedPut, err := presigner.PresignPutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(bucketName), Key: key}, s3.WithPresignExpires(expires))
		if err != nil {
			t.Fatal(err)
		}
		return signedGet.URL, signedPut.URL
	}
	wantRefusal := func(address string, status int, code string) {
		t.Helper()
		if got, body := server.fetch("GET", address, ""); got != status || !strings.Contains(body, "<Code>"+code+"</Code>") {
			t.Errorf("resposta %d %s, esperado %d %s", got, body, status, code)
		}
	}

	get, put := sign(time.Hour)
	if status, body := server.fetch("PUT", put, "pela URL"); status != http.StatusOK {
		t.Fatalf("PUT: %d %s", status, body)
	}
	if status, body := server.fetch("GET", get, ""); status != http.StatusOK || body != "pela URL" {
		t.Errorf("GET: %d %s", status, body)
	}
	wantRefusal(put, http.StatusForbidden, "SignatureDoesNotMatch")
	wantRefusal(strings.Replace(get, ".txt", ".png", 1), http.StatusForbidden, "SignatureDoesNotMatch")

	tooLong, _ := sign(8 * 24 * time.Hour)
	wantRefusal(tooLong, http.StatusBadRequest, "AuthorizationQueryParametersError")
	short, _ := sign(time.Second)
	time.Sleep(2100 * time.Millisecond)
	wantRefusal(short, http.StatusForbidden, "AccessDenied")
}
