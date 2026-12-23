package sigv4

import (
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
)

// Valores das páginas da AWS "Transferring Payload in Multiple Chunks" e "Signature calculations
// for trailing headers": 65536 e 1024 bytes de "a" para a chave chunkObject.txt.
var (
	docChunked = docUpload{
		payload: ChunkedSigned,
		signed:  "content-encoding;content-length;host;x-amz-content-sha256;x-amz-date;x-amz-decoded-content-length;x-amz-storage-class",
		seed:    "4f232c4386841ef735655705268965c44a0e4690baa4adea153f7db9fa80a0a9",
		length:  66824,
		body: "10000;chunk-signature=ad80c730a21e5b8d04586a2213dd63b9a0e99e0e2307b0ade35a65485a288648\r\n" + strings.Repeat("a", 65536) + "\r\n" +
			"400;chunk-signature=0055627c9e194cb4542bae2aa5492e3c1575bbb81b612b7d234b86a503ef5497\r\n" + strings.Repeat("a", 1024) + "\r\n" +
			"0;chunk-signature=b6c6ea8a5354eaf15b3cb7646744f4275b71ea724fed81ceb9323e279d449df9\r\n\r\n",
	}
	docChunkedTrailer = docUpload{
		payload: ChunkedSignedTrailer,
		signed:  "content-encoding;host;x-amz-content-sha256;x-amz-date;x-amz-decoded-content-length;x-amz-storage-class;x-amz-trailer",
		seed:    "106e2a8a18243abcf37539882f36619c00e2dfc72633413f02d3b74544bfeb8e",
		length:  66946,
		body: "10000;chunk-signature=b474d8862b1487a5145d686f57f013e54db672cee1c953b3010fb58501ef5aa2\r\n" + strings.Repeat("a", 65536) + "\r\n" +
			"400;chunk-signature=1c1344b170168f8e65b41376b44b20fe354e373826ccbbe2c1d40a8cae51e5c7\r\n" + strings.Repeat("a", 1024) + "\r\n" +
			"0;chunk-signature=2ca2aba2005185cf7159c6277faf83795951dd77a3a99e6e65d5c9f85863f992\r\n" +
			"x-amz-checksum-crc32c:sOO8/Q==\r\n" +
			"x-amz-trailer-signature:d81f82fc3505edab99d459891051a732e8730629a2e4a59689829ca17fe2e435\r\n\r\n",
	}
)

type docUpload struct {
	payload string
	signed  string
	seed    string
	length  int64
	body    string
}

func (d docUpload) build() *http.Request {
	request := docRequest{method: "PUT", target: "/examplebucket/chunkObject.txt", signed: d.signed, signature: d.seed, headers: map[string]string{
		"Content-Encoding":             "aws-chunked",
		"X-Amz-Content-Sha256":         d.payload,
		"X-Amz-Decoded-Content-Length": "66560",
		"X-Amz-Storage-Class":          "REDUCED_REDUNDANCY",
	}}.build()
	request.Host = "s3.amazonaws.com"
	request.ContentLength = d.length
	if d.payload == ChunkedSignedTrailer {
		request.Header.Set("X-Amz-Trailer", "x-amz-checksum-crc32c")
	}
	return request
}

func (d docUpload) read(t *testing.T, body io.Reader) (string, map[string]string, error) {
	t.Helper()
	request := d.build()
	if err := check(request, docTime); err != nil {
		t.Fatalf("seed signature: %v", err)
	}
	signature, err := Parse(request)
	if err != nil || !signature.IsChunked() {
		t.Fatalf("IsChunked() = false, %v", err)
	}
	chunks := signature.DecodeBody(body, docSecret)
	content, err := io.ReadAll(chunks)
	return string(content), chunks.Trailers(), err
}

func TestDecodeBodyAcceptsTheDocumentedUploads(t *testing.T) {
	uploads := map[string]docUpload{"signed": docChunked, "signed with trailer": docChunkedTrailer}
	for name, upload := range uploads {
		t.Run(name, func(t *testing.T) {
			if int64(len(upload.body)) != upload.length {
				t.Fatalf("body has %d bytes, the page says %d", len(upload.body), upload.length)
			}
			want := map[string]string{}
			if upload.payload == ChunkedSignedTrailer {
				want["x-amz-checksum-crc32c"] = "sOO8/Q=="
			}
			readers := map[string]io.Reader{
				"whole":         strings.NewReader(upload.body),
				"byte by byte":  iotest.OneByteReader(strings.NewReader(upload.body)),
				"data with EOF": iotest.DataErrReader(strings.NewReader(upload.body)),
			}
			for name, body := range readers {
				content, trailers, err := upload.read(t, body)
				if err != nil || content != strings.Repeat("a", 66560) || !maps.Equal(trailers, want) {
					t.Errorf("%s: %d bytes, trailers %v, %v", name, len(content), trailers, err)
				}
			}
		})
	}
}

func TestDecodeBodyRefusesWhatWasNotSigned(t *testing.T) {
	tests := []struct {
		name   string
		upload docUpload
		old    string
		new    string
		want   error
	}{
		{name: "first chunk content", upload: docChunked, old: "\r\na", new: "\r\nb", want: ErrMismatch},
		{name: "second chunk content", upload: docChunked, old: "a\r\n0;", new: "b\r\n0;", want: ErrMismatch},
		{name: "second chunk signature", upload: docChunked, old: "=0055", new: "=0056", want: ErrMismatch},
		{name: "last chunk signature", upload: docChunked, old: "=b6c6", new: "=b6c7", want: ErrMismatch},
		{name: "no chunk signature", upload: docChunked, old: ";chunk-signature=0055", new: ";other=0055", want: ErrMismatch},
		{name: "trailer value", upload: docChunkedTrailer, old: "sOO8", new: "sOO9", want: ErrMismatch},
		{name: "trailer signature", upload: docChunkedTrailer, old: ":d81f", new: ":d82f", want: ErrMismatch},
		{name: "no trailer signature", upload: docChunkedTrailer, old: "x-amz-trailer-signature", new: "x-amz-other", want: ErrMismatch},
		{name: "trailer without the trailer mode", upload: docChunked, old: "49df9\r\n", new: "49df9\r\nx-amz-checksum-crc32c:sOO8/Q==\r\n", want: ErrChunk},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			changed := strings.Replace(tt.upload.body, tt.old, tt.new, 1)
			if changed == tt.upload.body {
				t.Fatal("the test changed nothing")
			}
			if _, _, err := tt.upload.read(t, strings.NewReader(changed)); !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestDecodeUnsignedBody(t *testing.T) {
	const good = "3\r\nabc\r\nA\r\n0123456789\r\n0\r\nx-amz-checksum-crc32:AAAA\r\n\r\n"
	tests := []struct {
		name string
		body string
		want error
	}{
		{name: "good", body: good},
		{name: "empty without trailer", body: "0\r\n\r\n"},
		{name: "cut in the data", body: good[:5], want: io.ErrUnexpectedEOF},
		{name: "cut in the size", body: good[:8], want: io.ErrUnexpectedEOF},
		{name: "cut before the end", body: good[:len(good)-2], want: io.ErrUnexpectedEOF},
		{name: "empty", body: "", want: io.ErrUnexpectedEOF},
		{name: "no size", body: "\r\nabc", want: ErrChunk},
		{name: "negative size", body: "-3\r\nabc\r\n0\r\n\r\n", want: ErrChunk},
		{name: "overflowing size", body: "ffffffffffffffff\r\nabc", want: ErrChunk},
		{name: "size not in hex", body: "xyz\r\nabc", want: ErrChunk},
		{name: "data longer than the size", body: "2\r\nabc\r\n0\r\n\r\n", want: ErrChunk},
		{name: "endless line", body: strings.Repeat("0", 1<<20), want: ErrChunk},
		{name: "trailer without value", body: "0\r\nx-amz-checksum-crc32\r\n\r\n", want: ErrChunk},
		{name: "repeated trailer", body: "0\r\na:1\r\nA:2\r\n\r\n", want: ErrChunk},
		{name: "bytes after the end", body: "0\r\n\r\nabc", want: ErrChunk},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			chunks := Signature{PayloadHash: ChunkedUnsignedTrailer}.DecodeBody(strings.NewReader(tt.body), "")
			content, err := io.ReadAll(chunks)
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			if tt.name == "good" && (string(content) != "abc0123456789" || chunks.Trailers()["x-amz-checksum-crc32"] != "AAAA") {
				t.Errorf("content = %q, trailers = %v", content, chunks.Trailers())
			}
			if _, again := chunks.Read(make([]byte, 1)); tt.want != nil && !errors.Is(again, tt.want) {
				t.Errorf("read after the error: %v", again)
			}
		})
	}
}

func TestIsChunked(t *testing.T) {
	for _, payload := range []string{UnsignedPayload, emptySHA256, "STREAMING-AWS4-ECDSA-P256-SHA256-PAYLOAD"} {
		if (Signature{PayloadHash: payload}).IsChunked() {
			t.Errorf("IsChunked(%s) = true", payload)
		}
	}
	if _, err := Parse(httptest.NewRequest("GET", "/", nil)); !errors.Is(err, ErrAnonymous) {
		t.Errorf("err = %v, want ErrAnonymous", err)
	}
}
