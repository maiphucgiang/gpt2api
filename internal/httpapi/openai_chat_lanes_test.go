package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/maiphucgiang/gpt2api/internal/accounts"
)

func TestOpenAIChatResolvesAccountLaneModel(t *testing.T) {
	for _, tc := range []struct {
		name      string
		path      string
		body      string
		checkJSON bool
	}{
		{"chat", "/v1/chat/completions", `{"model":"thinking","messages":[{"role":"user","content":"hi"}]}`, true},
		{"chat_stream", "/v1/chat/completions", `{"model":"thinking","stream":true,"messages":[{"role":"user","content":"hi"}]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var upstreamModels, upstreamAuths []string
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/":
					w.Header().Set("Content-Type", "text/html")
					_, _ = w.Write([]byte(`<html data-build="test-build"></html>`))
				case "/backend-api/sentinel/chat-requirements/prepare":
					_ = json.NewEncoder(w).Encode(map[string]any{"prepare_token": "test"})
				case "/backend-api/sentinel/chat-requirements/finalize":
					_ = json.NewEncoder(w).Encode(map[string]any{"token": "test"})
				case "/backend-api/conversation":
					var payload map[string]any
					if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
						t.Errorf("conversation body: %v", err)
					}
					mu.Lock()
					upstreamModels = append(upstreamModels, stringValue(payload["model"]))
					upstreamAuths = append(upstreamAuths, r.Header.Get("Authorization"))
					mu.Unlock()
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = w.Write([]byte("data: {\"message\":{\"author\":{\"role\":\"assistant\"},\"content\":{\"content_type\":\"text\",\"parts\":[\"hello\"]}}}\n\ndata: [DONE]\n\n"))
				default:
					t.Errorf("unexpected GPT upstream path: %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer upstream.Close()

			server := New(chatTestConfig(t, upstream.URL))
			t.Cleanup(func() { _ = server.Close() })
			if _, _, _, err := server.store.AddAccounts(nil, []map[string]any{
				{"id": "primary", "access_token": "primary-token", "source_type": "chatgpt_web", "model_lanes": map[string]any{"auto": "gpt-6-2-instant", "thinking": "gpt-6-2-thinking"}},
				{"id": "secondary", "access_token": "secondary-token", "source_type": "chatgpt_web", "model_lanes": map[string]string{"auto": "gpt-6"}},
			}); err != nil {
				t.Fatal(err)
			}
			response := chatLaneRequest(server, tc.path, tc.body)
			if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "hello") {
				t.Fatalf("response: %d %s", response.Code, response.Body.String())
			}
			if tc.checkJSON {
				var body map[string]any
				if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				if body["model"] != "thinking" {
					t.Fatalf("client model = %#v; want thinking", body["model"])
				}
			} else if !strings.Contains(response.Body.String(), `"model":"thinking"`) {
				t.Fatalf("client stream model missing: %s", response.Body.String())
			}
			mu.Lock()
			models := append([]string(nil), upstreamModels...)
			auths := append([]string(nil), upstreamAuths...)
			mu.Unlock()
			if len(models) != 1 || models[0] != "gpt-6-2-thinking" {
				t.Fatalf("upstream models = %#v; want [gpt-6-2-thinking]", models)
			}
			if len(auths) != 1 || auths[0] != "Bearer primary-token" {
				t.Fatalf("upstream auth = %#v; want primary account", auths)
			}
			primary := chatLaneAccountRow(t, server, "primary")
			secondary := chatLaneAccountRow(t, server, "secondary")
			if intValue(primary["success"]) != 1 || intValue(secondary["success"]) != 0 || intValue(secondary["fail"]) != 0 {
				t.Fatalf("unexpected account counters: primary=%#v secondary=%#v", primary, secondary)
			}
		})
	}
}

func TestOpenAIChatWithoutModelLanesOnlySupportsAuto(t *testing.T) {
	for _, tc := range []struct {
		name     string
		setLanes bool
		lanes    any
	}{
		{"missing", false, nil},
		{"empty", true, map[string]any{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var upstreamModels []string
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/":
					w.Header().Set("Content-Type", "text/html")
					_, _ = w.Write([]byte(`<html data-build="test-build"></html>`))
				case "/backend-api/sentinel/chat-requirements/prepare":
					_ = json.NewEncoder(w).Encode(map[string]any{"prepare_token": "test"})
				case "/backend-api/sentinel/chat-requirements/finalize":
					_ = json.NewEncoder(w).Encode(map[string]any{"token": "test"})
				case "/backend-api/conversation":
					var payload map[string]any
					if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
						t.Errorf("conversation body: %v", err)
					}
					mu.Lock()
					upstreamModels = append(upstreamModels, stringValue(payload["model"]))
					mu.Unlock()
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = w.Write([]byte("data: {\"message\":{\"author\":{\"role\":\"assistant\"},\"content\":{\"content_type\":\"text\",\"parts\":[\"hello\"]}}}\n\ndata: [DONE]\n\n"))
				default:
					t.Errorf("unexpected GPT upstream path: %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer upstream.Close()

			server := New(chatTestConfig(t, upstream.URL))
			t.Cleanup(func() { _ = server.Close() })
			account := map[string]any{"id": "legacy", "access_token": "legacy-token", "source_type": "chatgpt_web"}
			if tc.setLanes {
				account["model_lanes"] = tc.lanes
			}
			if _, _, _, err := server.store.AddAccounts(nil, []map[string]any{account}); err != nil {
				t.Fatal(err)
			}
			response := chatLaneRequest(server, "/v1/chat/completions", `{"model":"auto","messages":[{"role":"user","content":"hi"}]}`)
			if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "hello") {
				t.Fatalf("auto response: %d %s", response.Code, response.Body.String())
			}
			mu.Lock()
			models := append([]string(nil), upstreamModels...)
			mu.Unlock()
			if len(models) != 1 || models[0] != "auto" {
				t.Fatalf("upstream models = %#v; want [auto]", models)
			}
			response = chatLaneRequest(server, "/v1/chat/completions", `{"model":"thinking","messages":[{"role":"user","content":"hi"}]}`)
			if response.Code != http.StatusTooManyRequests || !strings.Contains(response.Body.String(), "no available accounts") {
				t.Fatalf("thinking response: %d %s", response.Code, response.Body.String())
			}
			mu.Lock()
			models = append([]string(nil), upstreamModels...)
			mu.Unlock()
			if len(models) != 1 {
				t.Fatalf("thinking request reached upstream: %#v", models)
			}
			row := chatLaneAccountRow(t, server, "legacy")
			if intValue(row["success"]) != 1 || intValue(row["fail"]) != 0 {
				t.Fatalf("unexpected account counters: %#v", row)
			}
		})
	}
}

func TestResolveOpenAIChatRequestModelReadsLaneTableTypes(t *testing.T) {
	for _, tc := range []struct {
		name   string
		fields map[string]any
	}{
		{"map string", map[string]any{"model_lanes": map[string]string{"auto": "gpt-6", "thinking": "gpt-6-thinking"}}},
		{"map any", map[string]any{"model_lanes": map[string]any{"auto": "gpt-6", "thinking": "gpt-6-thinking"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account := accounts.Account{Fields: tc.fields}
			if got, ok := resolveOpenAIChatRequestModel(account, "thinking"); !ok || got != "gpt-6-thinking" {
				t.Fatalf("thinking resolved to %q, %v", got, ok)
			}
			if got, ok := resolveOpenAIChatRequestModel(account, "auto"); !ok || got != "gpt-6" {
				t.Fatalf("auto resolved to %q, %v", got, ok)
			}
			if got, ok := resolveOpenAIChatRequestModel(account, "pro"); ok || got != "" {
				t.Fatalf("missing pro resolved to %q, %v", got, ok)
			}
		})
	}
	legacy := accounts.Account{Fields: map[string]any{}}
	if got, ok := resolveOpenAIChatRequestModel(legacy, "auto"); !ok || got != "auto" {
		t.Fatalf("legacy auto resolved to %q, %v", got, ok)
	}
	if got, ok := resolveOpenAIChatRequestModel(legacy, "thinking"); ok || got != "" {
		t.Fatalf("legacy thinking resolved to %q, %v", got, ok)
	}
}

func chatLaneRequest(server *Server, path, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer api-secret")
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	return response
}

func chatLaneAccountRow(t *testing.T, server *Server, id string) map[string]any {
	t.Helper()
	rows, err := server.store.AccountList()
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row["id"] == id {
			return row
		}
	}
	t.Fatalf("account %q not found", id)
	return nil
}
