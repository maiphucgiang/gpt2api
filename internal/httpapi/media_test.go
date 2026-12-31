package httpapi

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/maiphucgiang/gpt2api/internal/accounts"
	"github.com/maiphucgiang/gpt2api/internal/config"
	"github.com/maiphucgiang/gpt2api/internal/protocol"
	"github.com/maiphucgiang/gpt2api/internal/provider"
)

func TestValidOpenAIImageSizeAcceptsArbitraryDimensions(t *testing.T) {
	for _, value := range []string{"864x1152", "1800x2400", "123x456"} {
		if !validOpenAIImageSize(value) {
			t.Fatalf("rejected %s", value)
		}
	}
	for _, value := range []string{"0x100", "abc", "100"} {
		if validOpenAIImageSize(value) {
			t.Fatalf("accepted %s", value)
		}
	}
}

func TestOpenAIImageResolvePreservesGIF(t *testing.T) {
	raw, err := base64.StdEncoding.DecodeString("R0lGODlhAQABAIAAAAAAAP///ywAAAAAAQABAAACAUwAOw==")
	if err != nil {
		t.Fatal(err)
	}
	cfg := adminTestConfig(t.TempDir())
	server := New(cfg)
	defer server.Close()
	client := provider.NewOpenAIImage("https://example.com", nil, nil, time.Second)

	for _, mimeType := range []string{"image/gif", "application/octet-stream"} {
		_, localURL, err := client.Resolve(context.Background(), accounts.Account{}, provider.ImageResult{
			Base64: base64.StdEncoding.EncodeToString(raw), MIME: mimeType,
		}, "url", cfg.ImageDataDir, "")
		if err != nil {
			t.Fatal(err)
		}
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, localURL, nil))
		if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "image/gif" {
			t.Fatalf("GIF served with status=%d content-type=%q", response.Code, response.Header().Get("Content-Type"))
		}
		if !bytes.Equal(response.Body.Bytes(), raw) {
			t.Fatal("GIF bytes changed during persistence")
		}
	}
}

func newMediaFileTestServer(t *testing.T) (*Server, config.Config) {
	t.Helper()
	cfg := adminTestConfig(t.TempDir())
	server := New(cfg)
	t.Cleanup(func() { _ = server.Close() })
	for _, directory := range []string{cfg.ImageDataDir, cfg.VideoDataDir} {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return server, cfg
}

func mediaFileTestRequest(server *Server, path string) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
	return response
}

func TestServeMediaFileFindsCommonImageExtensions(t *testing.T) {
	server, cfg := newMediaFileTestServer(t)
	cases := []struct {
		id          string
		ext         string
		contentType string
		body        []byte
	}{
		{id: "1111111111111111", ext: ".png", contentType: "image/png", body: []byte("png bytes")},
		{id: "2222222222222222", ext: ".jpg", contentType: "image/jpeg", body: []byte("jpg bytes")},
		{id: "3333333333333333", ext: ".webp", contentType: "image/webp", body: []byte("webp bytes")},
		{id: "4444444444444444", ext: ".gif", contentType: "image/gif", body: []byte("gif bytes")},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.ext[1:], func(t *testing.T) {
			path := filepath.Join(cfg.ImageDataDir, tc.id+tc.ext)
			metaPath := path + ".meta.json"
			meta := []byte(`{"source":"test"}`)
			if err := os.WriteFile(path, tc.body, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(metaPath, meta, 0o600); err != nil {
				t.Fatal(err)
			}

			response := mediaFileTestRequest(server, "/v1/files/image?id="+tc.id)
			if response.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
			}
			if got := response.Header().Get("Content-Type"); got != tc.contentType {
				t.Fatalf("Content-Type = %q, want %q", got, tc.contentType)
			}
			if !bytes.Equal(response.Body.Bytes(), tc.body) {
				t.Fatalf("response body = %q, want %q", response.Body.Bytes(), tc.body)
			}
			storedMeta, err := os.ReadFile(metaPath)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(storedMeta, meta) {
				t.Fatalf("metadata changed: got %q, want %q", storedMeta, meta)
			}
		})
	}
}

func TestServeMediaFileDoesNotServeMetaJSON(t *testing.T) {
	server, cfg := newMediaFileTestServer(t)
	id := "aaaaaaaaaaaaaaaa"
	metaPath := filepath.Join(cfg.ImageDataDir, id+".png.meta.json")
	meta := []byte(`{}`)
	if err := os.WriteFile(metaPath, meta, 0o600); err != nil {
		t.Fatal(err)
	}

	response := mediaFileTestRequest(server, "/v1/files/image?id="+id)
	if response.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusNotFound)
	}
	if bytes.Equal(response.Body.Bytes(), meta) {
		t.Fatal("metadata bytes were served as the image")
	}
	storedMeta, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(storedMeta, meta) {
		t.Fatalf("metadata changed: got %q, want %q", storedMeta, meta)
	}
	entries, err := os.ReadDir(cfg.ImageDataDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != filepath.Base(metaPath) {
		t.Fatalf("unexpected directory entries: %#v", entries)
	}
}

func TestServeMediaFileFallsBackToUppercaseExtension(t *testing.T) {
	server, cfg := newMediaFileTestServer(t)
	id := "bbbbbbbbbbbbbbbb"
	path := filepath.Join(cfg.ImageDataDir, id+".PNG")
	metaPath := path + ".meta.json"
	body := []byte("historical PNG bytes")
	meta := []byte(`{"source":"test"}`)
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(metaPath, meta, 0o600); err != nil {
		t.Fatal(err)
	}

	response := mediaFileTestRequest(server, "/v1/files/image?id="+id)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	if !bytes.Equal(response.Body.Bytes(), body) {
		t.Fatalf("response body = %q, want %q", response.Body.Bytes(), body)
	}
	storedMeta, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(storedMeta, meta) {
		t.Fatalf("metadata changed: got %q, want %q", storedMeta, meta)
	}
}

func TestServeMediaFileRejectsSymlinksOutsideMediaRoot(t *testing.T) {
	server, cfg := newMediaFileTestServer(t)
	secret := []byte("TOP_SECRET_OUTSIDE_ROOT")
	secretPath := filepath.Join(cfg.RootDir, "secret.txt")
	if err := os.WriteFile(secretPath, secret, 0o600); err != nil {
		t.Fatal(err)
	}

	imageID := strings.Repeat("a", 31) + "1"
	uppercaseImageID := strings.Repeat("b", 31) + "2"
	videoID := strings.Repeat("c", 31) + "3"
	realImageID := strings.Repeat("d", 31) + "4"
	cases := []struct {
		name     string
		root     string
		filename string
		url      string
	}{
		{name: "image", root: cfg.ImageDataDir, filename: imageID + ".png", url: "/v1/files/image?id=" + imageID},
		{name: "uppercase image", root: cfg.ImageDataDir, filename: uppercaseImageID + ".PNG", url: "/v1/files/image?id=" + uppercaseImageID},
		{name: "video", root: cfg.VideoDataDir, filename: videoID + ".mp4", url: "/v1/files/video?id=" + videoID},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(tc.root, tc.filename)
			if err := os.Symlink(secretPath, path); err != nil {
				t.Fatal(err)
			}

			response := mediaFileTestRequest(server, tc.url)
			if response.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want %d", response.Code, http.StatusNotFound)
			}
			if bytes.Contains(response.Body.Bytes(), secret) {
				t.Fatal("secret bytes were served through a symlink")
			}
		})
	}

	body := []byte("real image bytes")
	if err := os.WriteFile(filepath.Join(cfg.ImageDataDir, realImageID+".png"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	response := mediaFileTestRequest(server, "/v1/files/image?id="+realImageID)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	if !bytes.Equal(response.Body.Bytes(), body) {
		t.Fatalf("response body = %q, want %q", response.Body.Bytes(), body)
	}
}

func TestServeMediaFileVideoIgnoresMetaJSON(t *testing.T) {
	server, cfg := newMediaFileTestServer(t)
	id := "cccccccccccccccc"
	path := filepath.Join(cfg.VideoDataDir, id+".mp4")
	metaPath := path + ".meta.json"
	body := []byte("video bytes")
	meta := []byte(`{"source":"test"}`)
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(metaPath, meta, 0o600); err != nil {
		t.Fatal(err)
	}

	response := mediaFileTestRequest(server, "/v1/files/video?id="+id)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	if got := response.Header().Get("Content-Type"); got != "video/mp4" {
		t.Fatalf("Content-Type = %q, want video/mp4", got)
	}
	if !bytes.Equal(response.Body.Bytes(), body) {
		t.Fatalf("response body = %q, want %q", response.Body.Bytes(), body)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}

	response = mediaFileTestRequest(server, "/v1/files/video?id="+id)
	if response.Code != http.StatusNotFound {
		t.Fatalf("metadata-only status = %d, want %d", response.Code, http.StatusNotFound)
	}
	storedMeta, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(storedMeta, meta) {
		t.Fatalf("metadata changed: got %q, want %q", storedMeta, meta)
	}
}

func TestServeMediaFileDoesNotMatchLongerID(t *testing.T) {
	server, cfg := newMediaFileTestServer(t)
	id := "dddddddddddddddd"
	if err := os.WriteFile(filepath.Join(cfg.ImageDataDir, id+"abc.png"), []byte("other image"), 0o644); err != nil {
		t.Fatal(err)
	}

	response := mediaFileTestRequest(server, "/v1/files/image?id="+id)
	if response.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusNotFound)
	}
}

func TestServeMediaFileRejectsInvalidFileID(t *testing.T) {
	server, _ := newMediaFileTestServer(t)
	for _, path := range []string{
		"/v1/files/image?id=../etc",
		"/v1/files/image?id=zzzzzzzzzzzzzzzzzz",
	} {
		response := mediaFileTestRequest(server, path)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want %d", path, response.Code, http.StatusBadRequest)
		}
	}
}

func TestImageEditsAlwaysReturnServerURL(t *testing.T) {
	for _, requested := range []string{"", "url", "b64_json"} {
		if actual := imageEditResponseFormat(requested); actual != "url" {
			t.Fatalf("imageEditResponseFormat(%q) = %q, want url", requested, actual)
		}
	}
}

var tinyPNG = []byte{
	0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
	0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4,
	0x89, 0x00, 0x00, 0x00, 0x0a, 0x49, 0x44, 0x41,
	0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
	0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00,
	0x00, 0x00, 0x00, 0x49, 0x45, 0x4e, 0x44, 0xae,
	0x42, 0x60, 0x82,
}

func TestParseImageEditRequestAcceptsJSONDataURL(t *testing.T) {
	server := &Server{}
	body := `{"model":"gpt-image-2","prompt":"换成夜景","image_url":"data:image/png;base64,` + base64.StdEncoding.EncodeToString(tinyPNG) + `","n":1}`
	request := httptest.NewRequest(http.MethodPost, "/v1/images/edits", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")

	parsed, err := server.parseImageEditRequest(request)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Prompt != "换成夜景" || parsed.Model != "gpt-image-2" || len(parsed.Inputs) != 1 {
		t.Fatalf("unexpected parsed request: %#v", parsed)
	}
	if parsed.Inputs[0].MIME != "image/png" || len(parsed.Inputs[0].Data) != len(tinyPNG) {
		t.Fatalf("unexpected parsed image: %#v", parsed.Inputs[0])
	}
}

func TestParseImageEditRequestReportsTruncatedJSON(t *testing.T) {
	server := &Server{}
	request := httptest.NewRequest(http.MethodPost, "/v1/images/edits", strings.NewReader(`{"model":"gpt-image-2","prompt":`))
	request.Header.Set("Content-Type", "application/json")

	_, err := server.parseImageEditRequest(request)
	if err == nil || !strings.Contains(err.Error(), "truncated") {
		t.Fatalf("expected a truncated JSON diagnostic, got %v", err)
	}
}

func TestParseImageEditRequestRejectsOversizedJSON(t *testing.T) {
	server := &Server{}
	request := httptest.NewRequest(http.MethodPost, "/v1/images/edits", strings.NewReader(`{}`))
	request.Header.Set("Content-Type", "application/json")
	request.ContentLength = maxJSONBodyBytes + 1

	_, err := server.parseImageEditRequest(request)
	var parseError imageEditParseError
	if !errors.As(err, &parseError) || parseError.Status != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected a 413 parse error, got %#v", err)
	}
}

func TestImageInputsFromChatContentIgnoresPlainPrompt(t *testing.T) {
	server := &Server{}
	inputs, err := server.imageInputsFromChatContent(context.Background(), "hi")
	if err != nil {
		t.Fatal(err)
	}
	if len(inputs) != 0 {
		t.Fatalf("expected no image inputs for plain prompt, got %d", len(inputs))
	}
}

func TestImageInputsFromChatContentAcceptsImageBlock(t *testing.T) {
	server := &Server{}
	value := []any{map[string]any{
		"type": "image_url",
		"image_url": map[string]any{
			"url": "data:image/png;base64," + base64.StdEncoding.EncodeToString(tinyPNG),
		},
	}}
	inputs, err := server.imageInputsFromChatContent(context.Background(), value)
	if err != nil {
		t.Fatal(err)
	}
	if len(inputs) != 1 || len(inputs[0].Data) != len(tinyPNG) {
		t.Fatalf("unexpected image inputs: %#v", inputs)
	}
}

func TestValidateRemoteImageURLRejectsPrivateAddresses(t *testing.T) {
	t.Setenv("GO_ALLOW_PRIVATE_IMAGE_URLS", "false")
	for _, source := range []string{
		"http://127.0.0.1/image.png",
		"http://169.254.169.254/latest/meta-data",
		"http://10.0.0.1/image.png",
		"http://localhost/image.png",
	} {
		if err := validateRemoteImageURL(context.Background(), source); err == nil {
			t.Fatalf("expected %s to be rejected", source)
		}
	}
}

func TestValidateRemoteImageURLAcceptsPublicAddress(t *testing.T) {
	t.Setenv("GO_ALLOW_PRIVATE_IMAGE_URLS", "false")
	if err := validateRemoteImageURL(context.Background(), "https://8.8.8.8/image.png"); err != nil {
		t.Fatalf("expected public address to be accepted: %v", err)
	}
}

func TestRequestPublicBaseDoesNotTrustPublicHostByDefault(t *testing.T) {
	t.Setenv("GO_PUBLIC_BASE_URL", "")
	t.Setenv("CHATGPT2API_BASE_URL", "")
	t.Setenv("GO_TRUST_REQUEST_PUBLIC_BASE", "false")
	t.Setenv("CHATGPT2API_TRUST_REQUEST_HOST", "false")

	tests := []struct {
		name string
		host string
		want string
	}{
		{name: "public host", host: "attacker.example", want: ""},
		{name: "local host", host: "127.0.0.1:3000", want: "http://127.0.0.1:3000"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "http://request.example/v1/images/generations", nil)
			request.Host = tt.host
			if value := requestPublicBase(request); value != tt.want {
				t.Fatalf("requestPublicBase(%q) = %q, want %q", tt.host, value, tt.want)
			}
		})
	}
}

func TestRequestPublicBaseLocalHostPreferredOverConfigured(t *testing.T) {
	const configured = "https://image-2.elycyrene.net"
	t.Setenv("GO_PUBLIC_BASE_URL", configured)
	t.Setenv("CHATGPT2API_BASE_URL", "")
	t.Setenv("GO_TRUST_REQUEST_PUBLIC_BASE", "false")
	t.Setenv("CHATGPT2API_TRUST_REQUEST_HOST", "false")

	tests := []struct {
		name    string
		host    string
		want    string
		secure  bool
		headers map[string]string
	}{
		{name: "loopback", host: "127.0.0.1:3100", want: "http://127.0.0.1:3100"},
		{name: "private IPv4", host: "10.99.0.6:3100", want: "http://10.99.0.6:3100"},
		{name: "localhost", host: "localhost:3100", want: "http://localhost:3100"},
		{name: "IPv6 loopback", host: "[::1]:3100", want: "http://[::1]:3100"},
		{name: "local TLS", host: "127.0.0.1:3100", want: "https://127.0.0.1:3100", secure: true},
		{
			name: "untrusted forwarding headers",
			host: "127.0.0.1:3100",
			want: "http://127.0.0.1:3100",
			headers: map[string]string{
				"X-Public-Base-URL": "https://evil.example",
				"X-Forwarded-Host":  "evil.example",
				"X-Forwarded-Proto": "https",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "http://request.example/v1/images/generations", nil)
			request.Host = tt.host
			if tt.secure {
				request.TLS = &tls.ConnectionState{}
			}
			for key, value := range tt.headers {
				request.Header.Set(key, value)
			}
			if value := requestPublicBase(request); value != tt.want {
				t.Fatalf("requestPublicBase(%q) = %q, want %q", tt.host, value, tt.want)
			}
		})
	}
}

func TestRequestPublicBaseUsesConfiguredPublicURL(t *testing.T) {
	const configured = "https://image-2.elycyrene.net"
	t.Setenv("GO_PUBLIC_BASE_URL", configured)
	t.Setenv("CHATGPT2API_BASE_URL", "")
	t.Setenv("GO_TRUST_REQUEST_PUBLIC_BASE", "false")
	t.Setenv("CHATGPT2API_TRUST_REQUEST_HOST", "false")

	tests := []struct {
		name string
		host string
	}{
		{name: "configured public host", host: "image-2.elycyrene.net"},
		{name: "untrusted public host", host: "attacker.example"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "http://request.example/v1/images/generations", nil)
			request.Host = tt.host
			if value := requestPublicBase(request); value != configured {
				t.Fatalf("requestPublicBase(%q) = %q, want %q", tt.host, value, configured)
			}
		})
	}
}

func TestRequestPublicBaseTrustedExplicitHeaderOverridesConfiguredURL(t *testing.T) {
	t.Setenv("GO_PUBLIC_BASE_URL", "https://image-2.elycyrene.net")
	t.Setenv("CHATGPT2API_BASE_URL", "")
	t.Setenv("GO_TRUST_REQUEST_PUBLIC_BASE", "true")
	t.Setenv("CHATGPT2API_TRUST_REQUEST_HOST", "false")

	request := httptest.NewRequest(http.MethodGet, "http://request.example/v1/images/generations", nil)
	request.Host = "127.0.0.1:3100"
	request.Header.Set("X-Public-Base-URL", "https://override.example")
	if value := requestPublicBase(request); value != "https://override.example" {
		t.Fatalf("trusted explicit base = %q, want https://override.example", value)
	}
}

func TestRequestPublicBaseTrustedForwardedProtoUsesLocalHost(t *testing.T) {
	t.Setenv("GO_PUBLIC_BASE_URL", "https://image-2.elycyrene.net")
	t.Setenv("CHATGPT2API_BASE_URL", "")
	t.Setenv("GO_TRUST_REQUEST_PUBLIC_BASE", "true")
	t.Setenv("CHATGPT2API_TRUST_REQUEST_HOST", "false")

	tests := []struct {
		name    string
		headers map[string]string
		want    string
	}{
		{
			name: "forwarded proto",
			headers: map[string]string{
				"X-Forwarded-Host":  "evil.example",
				"X-Forwarded-Proto": "https",
			},
			want: "https://127.0.0.1:3100",
		},
		{
			name: "scheme alias",
			headers: map[string]string{
				"X-Forwarded-Host": "evil.example",
				"X-Scheme":         "https",
			},
			want: "https://127.0.0.1:3100",
		},
		{
			name: "invalid proto uses TLS scheme",
			headers: map[string]string{
				"X-Forwarded-Host":  "evil.example",
				"X-Forwarded-Proto": "ftp",
			},
			want: "http://127.0.0.1:3100",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "http://request.example/v1/images/generations", nil)
			request.Host = "127.0.0.1:3100"
			for key, value := range tt.headers {
				request.Header.Set(key, value)
			}
			if value := requestPublicBase(request); value != tt.want {
				t.Fatalf("trusted local base = %q, want %q", value, tt.want)
			}
		})
	}
}

func TestRequestPublicBaseTrustedForwardedPrefixUsesLocalHost(t *testing.T) {
	t.Setenv("GO_PUBLIC_BASE_URL", "https://public.example.com")
	t.Setenv("CHATGPT2API_BASE_URL", "")
	t.Setenv("GO_TRUST_REQUEST_PUBLIC_BASE", "true")
	t.Setenv("CHATGPT2API_TRUST_REQUEST_HOST", "false")

	tests := []struct {
		name   string
		header string
		value  string
	}{
		{name: "forwarded prefix", header: "X-Forwarded-Prefix", value: "/upimg"},
		{name: "forwarded prefix without leading slash", header: "X-Forwarded-Prefix", value: "upimg/"},
		{name: "script name", header: "X-Script-Name", value: "/upimg"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "http://request.example/v1/images/generations", nil)
			request.Host = "127.0.0.1:3100"
			request.Header.Set(tt.header, tt.value)
			if value := requestPublicBase(request); value != "http://127.0.0.1:3100/upimg" {
				t.Fatalf("trusted local base with %s=%q = %q, want http://127.0.0.1:3100/upimg", tt.header, tt.value, value)
			}
		})
	}
}

func TestRequestPublicBaseUntrustedForwardedPrefixDoesNotUseLocalPrefix(t *testing.T) {
	t.Setenv("GO_PUBLIC_BASE_URL", "https://public.example.com")
	t.Setenv("CHATGPT2API_BASE_URL", "")
	t.Setenv("GO_TRUST_REQUEST_PUBLIC_BASE", "false")
	t.Setenv("CHATGPT2API_TRUST_REQUEST_HOST", "false")

	request := httptest.NewRequest(http.MethodGet, "http://request.example/v1/images/generations", nil)
	request.Host = "127.0.0.1:3100"
	request.Header.Set("X-Forwarded-Prefix", "/upimg")
	if value := requestPublicBase(request); value != "http://127.0.0.1:3100" {
		t.Fatalf("untrusted local base = %q, want http://127.0.0.1:3100", value)
	}
}

func TestRequestPublicBaseTrustedForwardedPrefixRejectsUnsafeValues(t *testing.T) {
	t.Setenv("GO_PUBLIC_BASE_URL", "https://public.example.com")
	t.Setenv("CHATGPT2API_BASE_URL", "")
	t.Setenv("GO_TRUST_REQUEST_PUBLIC_BASE", "true")
	t.Setenv("CHATGPT2API_TRUST_REQUEST_HOST", "false")

	for _, prefix := range []string{"/upimg/../private", "/upimg\\private"} {
		request := httptest.NewRequest(http.MethodGet, "http://request.example/v1/images/generations", nil)
		request.Host = "127.0.0.1:3100"
		request.Header.Set("X-Forwarded-Prefix", prefix)
		value := requestPublicBase(request)
		if value != "http://127.0.0.1:3100" {
			t.Fatalf("unsafe forwarded prefix %q produced %q, want http://127.0.0.1:3100", prefix, value)
		}
		if strings.Contains(value, "..") || strings.Contains(value, "\\") {
			t.Fatalf("unsafe forwarded prefix %q leaked into %q", prefix, value)
		}
	}
}

func TestRequestPublicBaseRejectsHostConfusionAndInjection(t *testing.T) {
	const configured = "https://image-2.elycyrene.net"
	t.Setenv("GO_PUBLIC_BASE_URL", configured)
	t.Setenv("CHATGPT2API_BASE_URL", "")
	t.Setenv("GO_TRUST_REQUEST_PUBLIC_BASE", "false")
	t.Setenv("CHATGPT2API_TRUST_REQUEST_HOST", "false")

	tests := []struct {
		name string
		host string
	}{
		{name: "userinfo confusion", host: "127.0.0.1@evil.example"},
		{name: "query injection", host: "127.0.0.1:3100?x=1"},
		{name: "path injection", host: "127.0.0.1:3100/evil"},
		{name: "empty host", host: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "http://request.example/v1/images/generations", nil)
			request.Host = tt.host
			value := requestPublicBase(request)
			if value != configured {
				t.Fatalf("requestPublicBase(%q) = %q, want configured fallback %q", tt.host, value, configured)
			}
			if strings.Contains(value, "evil.example") {
				t.Fatalf("host confusion leaked into public base: %q", value)
			}
			if strings.Contains(value, "?") {
				t.Fatalf("query leaked into public base: %q", value)
			}
		})
	}
}

func TestRequestPublicBaseBuildsLocalImageURL(t *testing.T) {
	t.Setenv("GO_PUBLIC_BASE_URL", "https://image-2.elycyrene.net")
	t.Setenv("CHATGPT2API_BASE_URL", "")
	t.Setenv("GO_TRUST_REQUEST_PUBLIC_BASE", "false")
	t.Setenv("CHATGPT2API_TRUST_REQUEST_HOST", "false")

	request := httptest.NewRequest(http.MethodGet, "http://request.example/v1/images/generations", nil)
	request.Host = "127.0.0.1:3100"
	publicBase := requestPublicBase(request)
	client := provider.NewOpenAIImage("https://example.com", nil, nil, time.Second)
	response, localURL, err := client.Resolve(
		context.Background(),
		accounts.Account{},
		provider.ImageResult{Base64: base64.StdEncoding.EncodeToString(tinyPNG), MIME: "image/png"},
		"url",
		t.TempDir(),
		publicBase,
	)
	if err != nil {
		t.Fatal(err)
	}
	const prefix = "http://127.0.0.1:3100/v1/files/image?id="
	if !strings.HasPrefix(response["url"], prefix) || response["url"] != localURL {
		t.Fatalf("unexpected local image URL: response=%q local=%q", response["url"], localURL)
	}
}

func TestUpstreamStatusUnwrapsWrappedErrors(t *testing.T) {
	err := fmt.Errorf("do request failed /v1/chat/completions: %w", &protocol.UpstreamError{Status: http.StatusTooManyRequests, Message: "throttled"})
	if status := upstreamStatus(err); status != http.StatusTooManyRequests {
		t.Fatalf("expected wrapped upstream status 429, got %d", status)
	}
}

func TestUpstreamStatusMapsDeadlineToGatewayTimeout(t *testing.T) {
	err := fmt.Errorf("image polling failed: %w", context.DeadlineExceeded)
	if status := upstreamStatus(err); status != http.StatusGatewayTimeout {
		t.Fatalf("expected deadline status 504, got %d", status)
	}
}

func TestEditableFileDownloadRequiresValidSignature(t *testing.T) {
	root := t.TempDir()
	fileRoot := filepath.Join(root, "files")
	if err := os.MkdirAll(fileRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fileRoot, "result.zip"), []byte("payload"), 0o600); err != nil {
		t.Fatal(err)
	}
	server := &Server{cfg: config.Config{DataDir: root, APIKey: "api-secret"}}
	unsigned := httptest.NewRequest(http.MethodGet, "/files/result.zip", nil)
	unsignedResponse := httptest.NewRecorder()
	server.downloadEditableFile(unsignedResponse, unsigned)
	if unsignedResponse.Code != http.StatusNotFound {
		t.Fatalf("expected unsigned download to be rejected, got %d", unsignedResponse.Code)
	}
	signature := editableFileSignature("api-secret", "result.zip")
	signed := httptest.NewRequest(http.MethodGet, "/files/result.zip?signature="+signature, nil)
	signedResponse := httptest.NewRecorder()
	server.downloadEditableFile(signedResponse, signed)
	if signedResponse.Code != http.StatusOK || signedResponse.Body.String() != "payload" {
		t.Fatalf("unexpected signed download response: %d %q", signedResponse.Code, signedResponse.Body.String())
	}
}

func TestParseImageEditRequestAcceptsMultipartImageAliases(t *testing.T) {
	server := &Server{}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_ = writer.WriteField("model", "gpt-image-2")
	_ = writer.WriteField("prompt", "加一点玻璃反光")
	part, err := writer.CreateFormFile("images[]", "source.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(tinyPNG); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/v1/images/edits", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())

	parsed, err := server.parseImageEditRequest(request)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Prompt != "加一点玻璃反光" || len(parsed.Inputs) != 1 || parsed.Inputs[0].Name != "source.png" {
		t.Fatalf("unexpected parsed request: %#v", parsed)
	}
}

func TestParseImageEditRequestReportsMissingMultipartBoundary(t *testing.T) {
	server := &Server{}
	request := httptest.NewRequest(http.MethodPost, "/v1/images/edits", strings.NewReader("--broken"))
	request.Header.Set("Content-Type", "multipart/form-data")

	_, err := server.parseImageEditRequest(request)
	if err == nil || !strings.Contains(err.Error(), "missing boundary") {
		t.Fatalf("expected missing boundary error, got %v", err)
	}
}

func TestImageGenerationsRunsOpenAIBatchesConcurrently(t *testing.T) {
	root := t.TempDir()
	cfg := testConfig()
	cfg.RootDir = root
	cfg.DataDir = root
	cfg.ConfigPath = root + "\\config.json"
	cfg.AccountsPath = root + "\\accounts.json"
	cfg.AuthKeysPath = root + "\\auth_keys.json"
	cfg.ImageDataDir = root + "\\images"

	server := New(cfg)
	if _, _, _, err := server.store.AddAccounts(nil, []map[string]any{
		{"access_token": "jwt.header.payload", "source_type": "chatgpt_web", "email": "a@example.test", "pool": "basic"},
		{"access_token": "jwt.header.payload2", "source_type": "chatgpt_web", "email": "b@example.test", "pool": "basic"},
	}); err != nil {
		t.Fatal(err)
	}

	var inflight atomic.Int32
	var peak atomic.Int32
	fileID := "file_000000001234567890abcdef12345678"
	var upstream *httptest.Server
	upstream = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/blob" && !strings.HasPrefix(r.URL.Path, "/blob/") && r.Header.Get("Authorization") == "" {
			t.Fatalf("missing OpenAI authorization on %s", r.URL.Path)
		}
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<html data-build="test-build"><script src="/static/app.js"></script></html>`))
		case "/backend-api/sentinel/chat-requirements/prepare":
			_ = json.NewEncoder(w).Encode(map[string]any{"prepare_token": "prepare-token"})
		case "/backend-api/sentinel/chat-requirements/finalize":
			_ = json.NewEncoder(w).Encode(map[string]any{"token": "requirements-token"})
		case "/backend-api/f/conversation/prepare":
			_ = json.NewEncoder(w).Encode(map[string]any{"conduit_token": "conduit-token"})
		case "/backend-api/f/conversation":
			current := inflight.Add(1)
			for {
				prev := peak.Load()
				if current <= prev {
					break
				}
				if peak.CompareAndSwap(prev, current) {
					break
				}
			}
			time.Sleep(100 * time.Millisecond)
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"conversation_id\":\"conversation-1\",\"message\":{\"content\":{\"parts\":[\"file-service://" + fileID + "\"]}}}\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
			inflight.Add(-1)
		case "/backend-api/conversation/conversation-1":
			writeHTTPAPIGeneratedImageConversation(w, fileID)
		case "/backend-api/files/" + fileID + "/download":
			_ = json.NewEncoder(w).Encode(map[string]any{"download_url": upstream.URL + "/blob"})
		case "/blob":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(tinyPNG)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	server.openAIImage = provider.NewOpenAIImage(upstream.URL, upstream.Client(), nil, 30*time.Second)

	requestBody := `{"model":"gpt-image-2","prompt":"一只猫","n":2,"size":"1024x1024","response_format":"url"}`
	request := httptest.NewRequest(http.MethodPost, "/v1/images/generations", strings.NewReader(requestBody))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer api-secret")
	response := httptest.NewRecorder()

	server.Handler().ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("unexpected response: %d %s", response.Code, response.Body.String())
	}
	var decoded struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.Data) != 2 {
		t.Fatalf("expected 2 images, got %d", len(decoded.Data))
	}
	if peak.Load() < 2 {
		t.Fatalf("expected concurrent OpenAI image requests, peak=%d", peak.Load())
	}
}

func TestOpenAIImageRequestsPersistOnlyReturnedImageCount(t *testing.T) {
	root := t.TempDir()
	cfg := testConfig()
	cfg.RootDir = root
	cfg.DataDir = root
	cfg.ConfigPath = filepath.Join(root, "config.json")
	cfg.AccountsPath = filepath.Join(root, "accounts.json")
	cfg.AuthKeysPath = filepath.Join(root, "auth_keys.json")
	cfg.ImageDataDir = filepath.Join(root, "images")

	server := New(cfg)
	if _, _, _, err := server.store.AddAccounts(nil, []map[string]any{
		{"access_token": "jwt.header.payload", "source_type": "chatgpt_web", "email": "a@example.test", "pool": "basic"},
	}); err != nil {
		t.Fatal(err)
	}

	fileIDs := []string{
		"file_000000001234567890abcdef12345678",
		"file_000000001234567890abcdef87654321",
	}
	var upstream *httptest.Server
	upstream = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<html data-build="test-build"><script src="/static/app.js"></script></html>`))
		case "/backend-api/sentinel/chat-requirements/prepare":
			_ = json.NewEncoder(w).Encode(map[string]any{"prepare_token": "prepare-token"})
		case "/backend-api/sentinel/chat-requirements/finalize":
			_ = json.NewEncoder(w).Encode(map[string]any{"token": "requirements-token"})
		case "/backend-api/f/conversation/prepare":
			_ = json.NewEncoder(w).Encode(map[string]any{"conduit_token": "conduit-token"})
		case "/backend-api/f/conversation":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprintf(w, "data: {\"conversation_id\":\"conversation-1\",\"message\":{\"content\":{\"parts\":[\"file-service://%s\",\"file-service://%s\"]}}}\n\n", fileIDs[0], fileIDs[1])
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
		case "/backend-api/conversation/conversation-1":
			writeHTTPAPIGeneratedImageConversation(w, fileIDs...)
		case "/backend-api/files/" + fileIDs[0] + "/download", "/backend-api/files/" + fileIDs[1] + "/download":
			_ = json.NewEncoder(w).Encode(map[string]any{"download_url": upstream.URL + "/blob"})
		case "/blob":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(tinyPNG)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	server.openAIImage = provider.NewOpenAIImage(upstream.URL, upstream.Client(), nil, 30*time.Second)

	request := httptest.NewRequest(http.MethodPost, "/v1/images/generations", strings.NewReader(`{"model":"gpt-image-2","prompt":"一只猫","n":1,"response_format":"url"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer api-secret")
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("unexpected response: %d %s", response.Code, response.Body.String())
	}
	var decoded struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.Data) != 1 {
		t.Fatalf("expected 1 returned image, got %d", len(decoded.Data))
	}
	entries, err := os.ReadDir(cfg.ImageDataDir)
	if err != nil {
		t.Fatal(err)
	}
	stored := 0
	for _, entry := range entries {
		if !entry.IsDir() && !strings.HasSuffix(entry.Name(), ".meta.json") {
			stored++
		}
	}
	if stored != 1 {
		t.Fatalf("expected 1 persisted image, got %d", stored)
	}

	chatRequest := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"gpt-image-2","messages":[{"role":"user","content":"一只猫"}]}`))
	chatRequest.Header.Set("Content-Type", "application/json")
	chatRequest.Header.Set("Authorization", "Bearer api-secret")
	chatResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(chatResponse, chatRequest)
	if chatResponse.Code != http.StatusOK {
		t.Fatalf("unexpected chat response: %d %s", chatResponse.Code, chatResponse.Body.String())
	}
	if count := strings.Count(chatResponse.Body.String(), "![image]("); count != 1 {
		t.Fatalf("expected 1 returned chat image, got %d: %s", count, chatResponse.Body.String())
	}
	entries, err = os.ReadDir(cfg.ImageDataDir)
	if err != nil {
		t.Fatal(err)
	}
	stored = 0
	for _, entry := range entries {
		if !entry.IsDir() && !strings.HasSuffix(entry.Name(), ".meta.json") {
			stored++
		}
	}
	if stored != 2 {
		t.Fatalf("expected one persisted image per request, got %d total", stored)
	}
}

func writeHTTPAPIGeneratedImageConversation(w http.ResponseWriter, fileIDs ...string) {
	parts := make([]any, 0, len(fileIDs))
	for _, fileID := range fileIDs {
		parts = append(parts, map[string]any{"content_type": "image_asset_pointer", "asset_pointer": "file-service://" + fileID})
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"mapping": map[string]any{"tool-message": map[string]any{"message": map[string]any{
		"author": map[string]any{"role": "tool"}, "create_time": 1,
		"metadata": map[string]any{"async_task_type": "image_gen"}, "content": map[string]any{"parts": parts},
	}}}})
}
