package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCPAV8ManagementEndpoints(t *testing.T) {
	var paths []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v8/management/credentials" && r.Method == http.MethodGet:
			if r.Header.Get("Authorization") != "Bearer cpa-v8-secret" {
				t.Errorf("missing or wrong CPA management bearer token")
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"files": []any{
				map[string]any{"name": "codex.json", "type": "codex", "provider": "codex", "email": "", "account": "acc@example.test"},
				map[string]any{"name": "provider-only.json", "provider": "codex"},
				map[string]any{"name": "gemini.json", "type": "gemini", "provider": "gemini"},
			}})
		case r.URL.Path == "/v8/management/credentials/download" && r.Method == http.MethodGet:
			if r.Header.Get("Authorization") != "Bearer cpa-v8-secret" {
				t.Errorf("missing or wrong CPA management bearer token")
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			if r.URL.Query().Get("name") != "codex.json" {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"type": "codex", "provider": "codex", "access_token": "codex-token", "email": "acc@example.test"})
		case strings.HasPrefix(r.URL.Path, "/v0/"):
			http.NotFound(w, r)
		default:
			t.Errorf("unexpected CPA upstream request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	server := New(adminTestConfig(t.TempDir()))
	defer server.Close()
	pool := externalCPAPool{ID: "cpa-v8", BaseURL: upstream.URL, SecretKey: "cpa-v8-secret"}
	files, err := server.cpaRemoteFiles(pool)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Fatalf("got %d CPA files, want 2: %v", len(files), files)
	}
	if files[0]["name"] != "codex.json" || files[0]["provider"] != "codex" || files[0]["type"] != "codex" || files[0]["email"] != "acc@example.test" {
		t.Fatalf("codex file projection is incorrect: %v", files[0])
	}
	if files[1]["name"] != "provider-only.json" || files[1]["provider"] != "codex" || files[1]["type"] != "codex" || files[1]["email"] != "" {
		t.Fatalf("provider-only codex file projection is incorrect: %v", files[1])
	}

	account, err := fetchCPACredential(context.Background(), pool, "codex.json")
	if err != nil {
		t.Fatal(err)
	}
	if account["credential_owner"] != "cpa" || account["credential_remote_id"] != "codex.json" {
		t.Fatalf("credential ownership is incorrect: %v", account)
	}

	wantPaths := []string{"/v8/management/credentials", "/v8/management/credentials/download"}
	if len(paths) != len(wantPaths) {
		t.Fatalf("got CPA upstream paths %v, want %v", paths, wantPaths)
	}
	for i, want := range wantPaths {
		if paths[i] != want {
			t.Fatalf("got CPA upstream paths %v, want %v", paths, wantPaths)
		}
	}
}
