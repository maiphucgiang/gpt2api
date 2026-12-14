package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestOpenAIAccountClientStoresAccessibleWorkspaces(t *testing.T) {
	checkBody, err := os.ReadFile("testdata/accounts-check-team.json")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer access-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/backend-api/me":
			_ = json.NewEncoder(w).Encode(map[string]any{"email": "workspaces@example.test", "id": "user-workspaces"})
		case "/backend-api/conversation/init":
			_ = json.NewEncoder(w).Encode(map[string]any{"limits_progress": []any{}})
		case "/backend-api/accounts/check/v4-2023-04-27":
			_, _ = w.Write(checkBody)
		case "/backend-api/models":
			_ = json.NewEncoder(w).Encode(modelLanesFixture())
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	fields, err := NewOpenAIAccountClient(server.URL, server.URL, server.Client(), nil).fetchUserInfo(context.Background(), "access-token", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	expected := []any{
		map[string]any{
			"account_id":        "11111111-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
			"plan_type":         "team",
			"name":              "Team Workspace",
			"account_user_role": "standard-user",
		},
		map[string]any{
			"account_id":        "22222222-bbbb-4bbb-8bbb-bbbbbbbbbbbb",
			"plan_type":         "free",
			"name":              nil,
			"account_user_role": "account-owner",
		},
	}
	if !reflect.DeepEqual(fields["workspaces"], expected) {
		t.Fatalf("unexpected workspaces: %#v", fields["workspaces"])
	}
}

func TestAccountWorkspacesReturnsEmptyArray(t *testing.T) {
	workspaces := accountWorkspaces(map[string]any{
		"accounts": map[string]any{
			"default": map[string]any{
				"account":                 map[string]any{"account_id": "default-workspace", "plan_type": "free"},
				"can_access_with_session": true,
			},
		},
	})
	if workspaces == nil || len(workspaces) != 0 {
		t.Fatalf("expected empty workspaces array, got %#v", workspaces)
	}
}

func TestOpenAIAccountClientSwitchesWorkspaceToken(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/backend-api/accounts/switch-workspace-token" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer primary-token" {
			t.Fatalf("unexpected authorization: %q", r.Header.Get("Authorization"))
		}
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		if len(payload) != 1 || payload["workspace_id"] != "22222222-bbbb-4bbb-8bbb-bbbbbbbbbbbb" {
			t.Fatalf("unexpected payload: %#v", payload)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "workspace-token",
			"refresh_token": "ignored-refresh-token",
		})
	}))
	defer server.Close()

	client := NewOpenAIAccountClient(server.URL, server.URL, server.Client(), nil)
	token, err := client.SwitchWorkspaceToken(context.Background(), map[string]any{"access_token": "primary-token"}, "22222222-bbbb-4bbb-8bbb-bbbbbbbbbbbb")
	if err != nil {
		t.Fatal(err)
	}
	if token != "workspace-token" {
		t.Fatalf("unexpected workspace token: %q", token)
	}
}

func TestOpenAIAccountClientSwitchWorkspaceTokenRequiresAccessToken(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"refresh_token": "ignored-refresh-token"})
	}))
	defer server.Close()

	client := NewOpenAIAccountClient(server.URL, server.URL, server.Client(), nil)
	_, err := client.SwitchWorkspaceToken(context.Background(), map[string]any{"access_token": "primary-token"}, "22222222-bbbb-4bbb-8bbb-bbbbbbbbbbbb")
	if err == nil || !strings.Contains(err.Error(), "access_token") {
		t.Fatalf("expected missing access_token error, got %v", err)
	}
}
