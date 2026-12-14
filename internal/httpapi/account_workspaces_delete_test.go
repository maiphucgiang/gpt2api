package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/maiphucgiang/gpt2api/internal/accounts"
)

func workspaceDeleteTestAccounts() []map[string]any {
	return []map[string]any{
		{
			"id":           "parent-id",
			"account_id":   "main-workspace",
			"access_token": "parent-token",
			"source_type":  "chatgpt_web",
			"enabled":      true,
			"status":       "正常",
		},
		{
			"id":                  "child-id",
			"account_id":          "child-workspace",
			"workspace_parent_id": "parent-id",
			"access_token":        "child-token",
			"source_type":         "chatgpt_web",
			"enabled":             true,
			"status":              "正常",
		},
	}
}

func TestDeleteAccountCascadesWorkspaceRecords(t *testing.T) {
	server := New(adminTestConfig(t.TempDir()))
	t.Cleanup(func() { _ = server.Close() })
	if _, _, _, err := server.store.AddAccounts(nil, workspaceDeleteTestAccounts()); err != nil {
		t.Fatal(err)
	}
	response := adminRequest(server.Handler(), http.MethodDelete, "/api/accounts", strings.NewReader(`{"tokens":["parent-id"]}`))
	if response.Code != http.StatusOK {
		t.Fatalf("delete returned %d: %s", response.Code, response.Body.String())
	}
	var payload struct {
		Removed  int      `json:"removed"`
		Disabled []string `json:"disabled"`
		Items    []any    `json:"items"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Removed != 2 || len(payload.Disabled) != 0 || len(payload.Items) != 0 {
		t.Fatalf("unexpected delete response: %s", response.Body.String())
	}
	items, err := server.store.AccountList()
	if err != nil || len(items) != 0 {
		t.Fatalf("workspace record was not deleted: %#v %v", items, err)
	}
}

func TestDeleteWorkspaceRecordOnlyDisablesIt(t *testing.T) {
	server := New(adminTestConfig(t.TempDir()))
	t.Cleanup(func() { _ = server.Close() })
	if _, _, _, err := server.store.AddAccounts(nil, workspaceDeleteTestAccounts()); err != nil {
		t.Fatal(err)
	}
	response := adminRequest(server.Handler(), http.MethodDelete, "/api/accounts", strings.NewReader(`{"tokens":["child-id"]}`))
	if response.Code != http.StatusOK {
		t.Fatalf("delete returned %d: %s", response.Code, response.Body.String())
	}
	var payload struct {
		Removed  int      `json:"removed"`
		Disabled []string `json:"disabled"`
		Items    []any    `json:"items"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Removed != 0 || len(payload.Disabled) != 1 || payload.Disabled[0] != "child-id" || len(payload.Items) != 2 {
		t.Fatalf("unexpected delete response: %s", response.Body.String())
	}
	items, err := server.store.AccountList()
	if err != nil || len(items) != 2 {
		t.Fatalf("workspace record was deleted: %#v %v", items, err)
	}
	for _, item := range items {
		if stringValue(item["id"]) != "child-id" {
			continue
		}
		if boolValue(item["enabled"], true) || stringValue(item["status"]) != "禁用" {
			t.Fatalf("workspace record was not disabled: %#v", item)
		}
		return
	}
	t.Fatal("workspace record not found")
}

func TestMaybeAutoRemoveInvalidAccountSkipsWorkspaceRecord(t *testing.T) {
	server := New(adminTestConfig(t.TempDir()))
	t.Cleanup(func() { _ = server.Close() })
	if _, err := server.store.UpdateConfig("auto_remove_invalid_accounts", true); err != nil {
		t.Fatal(err)
	}
	record := map[string]any{
		"id":                  "child-id",
		"account_id":          "child-workspace",
		"workspace_parent_id": "parent-id",
		"access_token":        "child-token",
		"source_type":         "chatgpt_web",
		"enabled":             true,
		"status":              "异常",
	}
	if _, _, _, err := server.store.AddAccounts(nil, []map[string]any{record}); err != nil {
		t.Fatal(err)
	}
	items, err := server.store.AccountList()
	if err != nil || len(items) != 1 {
		t.Fatalf("stored workspace missing: %#v %v", items, err)
	}
	server.maybeAutoRemoveInvalidAccount(accounts.Account{Token: accountToken(items[0]), Fields: items[0]})
	items, err = server.store.AccountList()
	if err != nil || len(items) != 1 {
		t.Fatalf("workspace record was removed: %#v %v", items, err)
	}
	if !boolValue(items[0]["enabled"], false) || stringValue(items[0]["status"]) != "异常" {
		t.Fatalf("workspace record was changed: %#v", items[0])
	}
}

func TestCleanupAbnormalAccountsDisablesWorkspaceRecord(t *testing.T) {
	server := New(adminTestConfig(t.TempDir()))
	t.Cleanup(func() { _ = server.Close() })
	records := workspaceDeleteTestAccounts()
	records[1]["status"] = "异常"
	if _, _, _, err := server.store.AddAccounts(nil, records); err != nil {
		t.Fatal(err)
	}
	response := adminRequest(server.Handler(), http.MethodPost, "/api/accounts/import-cleanup", strings.NewReader(`{"access_tokens":["child-id"],"remove":true}`))
	if response.Code != http.StatusOK {
		t.Fatalf("cleanup returned %d: %s", response.Code, response.Body.String())
	}
	var payload struct {
		Abnormal int `json:"abnormal"`
		Removed  int `json:"removed"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Abnormal != 1 || payload.Removed != 0 {
		t.Fatalf("unexpected cleanup response: %s", response.Body.String())
	}
	items, err := server.store.AccountList()
	if err != nil || len(items) != 2 {
		t.Fatalf("unexpected account list after cleanup: %#v %v", items, err)
	}
	for _, item := range items {
		if stringValue(item["id"]) != "child-id" {
			continue
		}
		if boolValue(item["enabled"], true) || stringValue(item["status"]) != "禁用" {
			t.Fatalf("workspace record was not disabled by cleanup: %#v", item)
		}
		return
	}
	t.Fatal("workspace record not found after cleanup")
}
