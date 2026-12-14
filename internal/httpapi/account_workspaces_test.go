package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	workspaceTestParentID = "11111111-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	workspaceTestSecondID = "22222222-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
)

type workspaceTestCall struct {
	Path        string
	Auth        string
	WorkspaceID string
}

type workspaceTestUpstream struct {
	t           *testing.T
	server      *httptest.Server
	mu          sync.Mutex
	calls       []workspaceTestCall
	workspaces  []string
	switchToken func(auth, workspace string) (string, int)
	oauth       atomic.Int32
}

func newWorkspaceTestUpstream(t *testing.T, workspaces []string, switchToken func(auth, workspace string) (string, int)) *workspaceTestUpstream {
	t.Helper()
	u := &workspaceTestUpstream{t: t, workspaces: workspaces, switchToken: switchToken}
	u.server = httptest.NewServer(http.HandlerFunc(u.handle))
	t.Cleanup(u.server.Close)
	return u
}

func (u *workspaceTestUpstream) handle(w http.ResponseWriter, r *http.Request) {
	auth := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	call := workspaceTestCall{Path: r.URL.Path, Auth: auth}
	if r.URL.Path == "/oauth/token" {
		u.oauth.Add(1)
		http.Error(w, "must not rotate", http.StatusInternalServerError)
		return
	}
	if r.URL.Path == "/backend-api/accounts/switch-workspace-token" {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		call.WorkspaceID = stringValue(body["workspace_id"])
		u.mu.Lock()
		u.calls = append(u.calls, call)
		u.mu.Unlock()
		token, status := u.switchToken(auth, call.WorkspaceID)
		if status != 0 {
			http.Error(w, "switch failed", status)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": token})
		return
	}
	u.mu.Lock()
	u.calls = append(u.calls, call)
	u.mu.Unlock()
	workspace := workspaceTokenWorkspace(auth)
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/backend-api/me":
		_ = json.NewEncoder(w).Encode(map[string]any{"email": workspace + "@example.test", "id": "user-" + workspace})
	case "/backend-api/conversation/init":
		quota := 0
		if workspace == workspaceTestParentID {
			quota = 11
		} else if workspace == workspaceTestSecondID {
			quota = 5
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"default_model_slug": "gpt-5",
			"limits_progress":    []any{map[string]any{"feature_name": "image_gen", "remaining": quota}},
		})
	case "/backend-api/accounts/check/v4-2023-04-27":
		accounts := map[string]any{}
		for _, workspaceID := range u.workspaces {
			plan := "free"
			if workspaceID == workspaceTestParentID {
				plan = "team"
			}
			accounts[workspaceID] = map[string]any{
				"account": map[string]any{
					"account_id":        workspaceID,
					"plan_type":         plan,
					"name":              workspaceID,
					"account_user_role": "standard-user",
					"is_deactivated":    false,
				},
				"entitlement":             map[string]any{"has_active_subscription": plan == "team", "expires_at": nil},
				"can_access_with_session": true,
			}
		}
		if len(u.workspaces) > 0 {
			accounts["default"] = accounts[u.workspaces[0]]
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"accounts": accounts})
	case "/backend-api/models":
		_ = json.NewEncoder(w).Encode(workspaceTestModels())
	default:
		http.NotFound(w, r)
	}
}

func (u *workspaceTestUpstream) callsSnapshot() []workspaceTestCall {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]workspaceTestCall(nil), u.calls...)
}

func (u *workspaceTestUpstream) switchCalls() []workspaceTestCall {
	var result []workspaceTestCall
	for _, call := range u.callsSnapshot() {
		if call.Path == "/backend-api/accounts/switch-workspace-token" {
			result = append(result, call)
		}
	}
	return result
}

func workspaceTestToken(workspace string, expiry time.Time) string {
	raw, _ := json.Marshal(map[string]any{
		"exp":                         expiry.Unix(),
		"https://api.openai.com/auth": map[string]any{"chatgpt_account_id": workspace},
	})
	return "e30." + base64.RawURLEncoding.EncodeToString(raw) + ".sig"
}

func workspaceTokenWorkspace(token string) string {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims map[string]any
	if json.Unmarshal(raw, &claims) != nil {
		return ""
	}
	auth, _ := claims["https://api.openai.com/auth"].(map[string]any)
	return stringValue(auth["chatgpt_account_id"])
}

func workspaceTestModels() map[string]any {
	return map[string]any{
		"categories": []any{
			map[string]any{"model_lane": "thinking_mini", "default_model": "gpt-6-t-mini"},
		},
		"versions": []any{
			map[string]any{
				"enabled": true,
				"intelligence_presets": []any{
					map[string]any{"preset_type": "available", "lane": "instant", "model_slug": "gpt-6-2-instant"},
					map[string]any{"preset_type": "available", "lane": "thinking", "model_slug": "gpt-6-2-thinking"},
				},
				"slugs": []any{"gpt-6-2-instant", "gpt-6-2-thinking", "gpt-6-t-mini"},
			},
		},
	}
}

func workspaceTestParentRecord(token string) map[string]any {
	return map[string]any{
		"id":           "parent-id",
		"account_id":   workspaceTestParentID,
		"access_token": token,
		"source_type":  "chatgpt_web",
		"enabled":      true,
		"status":       "正常",
	}
}

func workspaceTestChildRecord(token string) map[string]any {
	return map[string]any{
		"id":                  workspaceTestSecondID,
		"account_id":          workspaceTestSecondID,
		"workspace_parent_id": "parent-id",
		"access_token":        token,
		"source_type":         "chatgpt_web",
		"enabled":             true,
		"status":              "正常",
	}
}

func workspaceTestRecordByID(t *testing.T, server *Server, id string) map[string]any {
	t.Helper()
	items, err := server.store.AccountList()
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if stringValue(item["id"]) == id {
			return item
		}
	}
	t.Fatalf("account %s not found in %#v", id, items)
	return nil
}

func TestAccountRefreshCreatesWorkspaceRecord(t *testing.T) {
	longExpiry := time.Now().Add(72 * time.Hour)
	parentToken := workspaceTestToken(workspaceTestParentID, longExpiry)
	secondToken := workspaceTestToken(workspaceTestSecondID, longExpiry)
	mainToken := workspaceTestToken(workspaceTestParentID, longExpiry)
	upstream := newWorkspaceTestUpstream(t, []string{workspaceTestParentID, workspaceTestSecondID}, func(auth, workspace string) (string, int) {
		if auth == parentToken && workspace == workspaceTestSecondID {
			return secondToken, 0
		}
		if auth == secondToken && workspace == workspaceTestParentID {
			return mainToken, 0
		}
		t.Errorf("unexpected switch request: %s -> %s", auth, workspace)
		return "", http.StatusBadRequest
	})
	server := newAccountRefreshTestServer(t, upstream.server.URL)
	t.Cleanup(func() { _ = server.Close() })
	if _, _, _, err := server.store.AddAccounts(nil, []map[string]any{workspaceTestParentRecord(parentToken)}); err != nil {
		t.Fatal(err)
	}
	updated, err := server.refreshAccountSnapshot(context.Background(), "parent-id")
	if err != nil {
		t.Fatal(err)
	}
	if updated["workspace_sync_error"] != nil {
		t.Fatalf("unexpected workspace sync error: %#v", updated["workspace_sync_error"])
	}
	record := workspaceTestRecordByID(t, server, workspaceTestSecondID)
	if stringValue(record["account_id"]) != workspaceTestSecondID ||
		stringValue(record["workspace_parent_id"]) != "parent-id" ||
		stringValue(record["source_type"]) != "chatgpt_web" ||
		!boolValue(record["enabled"], false) ||
		record["refresh_token"] != nil {
		t.Fatalf("unexpected workspace record: %#v", record)
	}
	if stringValue(record["type"]) != "free" || intValue(record["quota"]) != 5 {
		t.Fatalf("workspace record was not refreshed for its own workspace: %#v", record)
	}
	switchCalls := upstream.switchCalls()
	if len(switchCalls) != 2 {
		t.Fatalf("unexpected switch calls: %#v", switchCalls)
	}
	if switchCalls[0].Auth != parentToken || switchCalls[0].WorkspaceID != workspaceTestSecondID {
		t.Fatalf("unexpected switch out call: %#v", switchCalls[0])
	}
	if switchCalls[1].Auth != secondToken || switchCalls[1].WorkspaceID != workspaceTestParentID {
		t.Fatalf("unexpected switch back call: %#v", switchCalls[1])
	}
	calls := upstream.callsSnapshot()
	secondSwitchIndex, childMeIndex := -1, -1
	for index, call := range calls {
		if call.Path == "/backend-api/accounts/switch-workspace-token" && call.Auth == secondToken {
			secondSwitchIndex = index
		}
		if call.Path == "/backend-api/me" && call.Auth == secondToken {
			childMeIndex = index
		}
	}
	if secondSwitchIndex < 0 || childMeIndex <= secondSwitchIndex {
		t.Fatalf("workspace refresh did not run after switch back: %#v", calls)
	}
}

func TestAccountRefreshSkipsExistingWorkspaceRecord(t *testing.T) {
	longExpiry := time.Now().Add(72 * time.Hour)
	parentToken := workspaceTestToken(workspaceTestParentID, longExpiry)
	existingToken := workspaceTestToken(workspaceTestSecondID, longExpiry)
	upstream := newWorkspaceTestUpstream(t, []string{workspaceTestParentID, workspaceTestSecondID}, func(auth, workspace string) (string, int) {
		t.Errorf("unexpected switch request: %s -> %s", auth, workspace)
		return "", http.StatusBadRequest
	})
	server := newAccountRefreshTestServer(t, upstream.server.URL)
	t.Cleanup(func() { _ = server.Close() })
	if _, _, _, err := server.store.AddAccounts(nil, []map[string]any{
		workspaceTestParentRecord(parentToken),
		workspaceTestChildRecord(existingToken),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := server.refreshAccountSnapshot(context.Background(), "parent-id"); err != nil {
		t.Fatal(err)
	}
	if calls := upstream.switchCalls(); len(calls) != 0 {
		t.Fatalf("existing workspace was switched again: %#v", calls)
	}
	items, err := server.store.AccountList()
	if err != nil || len(items) != 2 {
		t.Fatalf("unexpected account list: %#v %v", items, err)
	}
	record := workspaceTestRecordByID(t, server, workspaceTestSecondID)
	if stringValue(record["access_token"]) != existingToken {
		t.Fatalf("existing workspace token was overwritten: %#v", record)
	}
}

func TestAccountRefreshRenewsWorkspaceToken(t *testing.T) {
	longExpiry := time.Now().Add(72 * time.Hour)
	parentToken := workspaceTestToken(workspaceTestParentID, longExpiry)
	oldSecondToken := workspaceTestToken(workspaceTestSecondID, time.Now().Add(time.Hour))
	newSecondToken := workspaceTestToken(workspaceTestSecondID, longExpiry)
	mainToken := workspaceTestToken(workspaceTestParentID, longExpiry)
	upstream := newWorkspaceTestUpstream(t, []string{workspaceTestParentID, workspaceTestSecondID}, func(auth, workspace string) (string, int) {
		if auth == parentToken && workspace == workspaceTestSecondID {
			return newSecondToken, 0
		}
		if auth == newSecondToken && workspace == workspaceTestParentID {
			return mainToken, 0
		}
		t.Errorf("unexpected switch request: %s -> %s", auth, workspace)
		return "", http.StatusBadRequest
	})
	server := newAccountRefreshTestServer(t, upstream.server.URL)
	t.Cleanup(func() { _ = server.Close() })
	if _, _, _, err := server.store.AddAccounts(nil, []map[string]any{
		workspaceTestParentRecord(parentToken),
		workspaceTestChildRecord(oldSecondToken),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := server.refreshAccountSnapshot(context.Background(), workspaceTestSecondID); err != nil {
		t.Fatal(err)
	}
	record := workspaceTestRecordByID(t, server, workspaceTestSecondID)
	if stringValue(record["access_token"]) != newSecondToken {
		t.Fatalf("workspace token was not renewed: %#v", record)
	}
	if stringValue(record["type"]) != "free" || intValue(record["quota"]) != 5 {
		t.Fatalf("workspace record was not refreshed with the new token: %#v", record)
	}
	switchCalls := upstream.switchCalls()
	if len(switchCalls) != 2 {
		t.Fatalf("unexpected switch calls: %#v", switchCalls)
	}
	if switchCalls[0].Auth != parentToken || switchCalls[0].WorkspaceID != workspaceTestSecondID {
		t.Fatalf("unexpected switch out call: %#v", switchCalls[0])
	}
	if switchCalls[1].Auth != newSecondToken || switchCalls[1].WorkspaceID != workspaceTestParentID {
		t.Fatalf("unexpected switch back call: %#v", switchCalls[1])
	}
	calls := upstream.callsSnapshot()
	secondSwitchIndex, profileIndex := -1, -1
	for index, call := range calls {
		if call.Path == "/backend-api/accounts/switch-workspace-token" && call.Auth == newSecondToken {
			secondSwitchIndex = index
		}
		if call.Path == "/backend-api/me" && call.Auth == newSecondToken {
			profileIndex = index
		}
	}
	if secondSwitchIndex < 0 || profileIndex <= secondSwitchIndex {
		t.Fatalf("workspace refresh did not use the renewed token after switch back: %#v", calls)
	}
}

func TestAccountRefreshReplaysPendingWorkspaceSwitchback(t *testing.T) {
	longExpiry := time.Now().Add(72 * time.Hour)
	parentToken := workspaceTestToken(workspaceTestParentID, longExpiry)
	oldSecondToken := workspaceTestToken(workspaceTestSecondID, time.Now().Add(time.Hour))
	newSecondToken := workspaceTestToken(workspaceTestSecondID, longExpiry)
	mainToken := workspaceTestToken(workspaceTestParentID, longExpiry)
	failSwitchback := atomic.Bool{}
	failSwitchback.Store(true)
	upstream := newWorkspaceTestUpstream(t, []string{workspaceTestParentID, workspaceTestSecondID}, func(auth, workspace string) (string, int) {
		if auth == parentToken && workspace == workspaceTestSecondID {
			return newSecondToken, 0
		}
		if auth == newSecondToken && workspace == workspaceTestParentID {
			if failSwitchback.Load() {
				return "", http.StatusServiceUnavailable
			}
			return mainToken, 0
		}
		t.Errorf("unexpected switch request: %s -> %s", auth, workspace)
		return "", http.StatusBadRequest
	})
	server := newAccountRefreshTestServer(t, upstream.server.URL)
	t.Cleanup(func() { _ = server.Close() })
	if _, _, _, err := server.store.AddAccounts(nil, []map[string]any{
		workspaceTestParentRecord(parentToken),
		workspaceTestChildRecord(oldSecondToken),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := server.refreshAccountSnapshot(context.Background(), workspaceTestSecondID); err == nil {
		t.Fatal("expected switch back failure")
	}
	record := workspaceTestRecordByID(t, server, workspaceTestSecondID)
	if stringValue(record["access_token"]) != newSecondToken {
		t.Fatalf("renewed token was not saved before switch back: %#v", record)
	}
	if stringValue(record["workspace_switchback_pending"]) != workspaceTestParentID || stringValue(record["workspace_token_error"]) == "" {
		t.Fatalf("switch back failure was not recorded: %#v", record)
	}

	failSwitchback.Store(false)
	before := len(upstream.callsSnapshot())
	if _, err := server.refreshAccountSnapshot(context.Background(), workspaceTestSecondID); err != nil {
		t.Fatal(err)
	}
	record = workspaceTestRecordByID(t, server, workspaceTestSecondID)
	if record["workspace_switchback_pending"] != nil || record["workspace_token_error"] != nil {
		t.Fatalf("pending switch back was not cleared: %#v", record)
	}
	if stringValue(record["access_token"]) != newSecondToken {
		t.Fatalf("pending replay changed the workspace token: %#v", record)
	}
	var secondCalls []workspaceTestCall
	for _, call := range upstream.callsSnapshot()[before:] {
		secondCalls = append(secondCalls, call)
	}
	var switches []workspaceTestCall
	for _, call := range secondCalls {
		if call.Path == "/backend-api/accounts/switch-workspace-token" {
			switches = append(switches, call)
		}
	}
	if len(switches) != 1 || switches[0].Auth != newSecondToken || switches[0].WorkspaceID != workspaceTestParentID {
		t.Fatalf("pending switch back should be the only exchange: %#v", switches)
	}
	sawProfile := false
	for _, call := range secondCalls {
		if call.Path == "/backend-api/me" && call.Auth == newSecondToken {
			sawProfile = true
		}
	}
	if !sawProfile {
		t.Fatalf("workspace refresh did not continue after pending switch back: %#v", secondCalls)
	}
}

func TestAccountRefreshRestoresMainWorkspaceToken(t *testing.T) {
	longExpiry := time.Now().Add(72 * time.Hour)
	wrongWorkspaceToken := workspaceTestToken(workspaceTestSecondID, longExpiry)
	restoredToken := workspaceTestToken(workspaceTestParentID, longExpiry)
	upstream := newWorkspaceTestUpstream(t, []string{workspaceTestParentID}, func(auth, workspace string) (string, int) {
		if auth == wrongWorkspaceToken && workspace == workspaceTestParentID {
			return restoredToken, 0
		}
		t.Errorf("unexpected switch request: %s -> %s", auth, workspace)
		return "", http.StatusBadRequest
	})
	server := newAccountRefreshTestServer(t, upstream.server.URL)
	t.Cleanup(func() { _ = server.Close() })
	if _, _, _, err := server.store.AddAccounts(nil, []map[string]any{workspaceTestParentRecord(wrongWorkspaceToken)}); err != nil {
		t.Fatal(err)
	}
	if _, err := server.refreshAccountSnapshot(context.Background(), "parent-id"); err != nil {
		t.Fatal(err)
	}
	switchCalls := upstream.switchCalls()
	if len(switchCalls) != 1 || switchCalls[0].Auth != wrongWorkspaceToken || switchCalls[0].WorkspaceID != workspaceTestParentID {
		t.Fatalf("unexpected switch calls: %#v", switchCalls)
	}
	record := workspaceTestRecordByID(t, server, "parent-id")
	if stringValue(record["access_token"]) != restoredToken || stringValue(record["type"]) != "team" {
		t.Fatalf("main record was not refreshed in its workspace: %#v", record)
	}
	calls := upstream.callsSnapshot()
	switchIndex, meIndex := -1, -1
	for index, call := range calls {
		if call.Path == "/backend-api/accounts/switch-workspace-token" {
			switchIndex = index
		}
		if call.Path == "/backend-api/me" && call.Auth == restoredToken {
			meIndex = index
		}
	}
	if switchIndex < 0 || meIndex <= switchIndex {
		t.Fatalf("main workspace switch did not happen before profile refresh: %#v", calls)
	}
}

func TestAccountRefreshForcedWorkspaceRefreshRenewsWithoutOAuth(t *testing.T) {
	longExpiry := time.Now().Add(72 * time.Hour)
	parentToken := workspaceTestToken(workspaceTestParentID, longExpiry)
	oldSecondToken := workspaceTestToken(workspaceTestSecondID, longExpiry)
	newSecondToken := workspaceTestToken(workspaceTestSecondID, longExpiry)
	mainToken := workspaceTestToken(workspaceTestParentID, longExpiry)
	upstream := newWorkspaceTestUpstream(t, []string{workspaceTestParentID, workspaceTestSecondID}, func(auth, workspace string) (string, int) {
		if auth == parentToken && workspace == workspaceTestSecondID {
			return newSecondToken, 0
		}
		if auth == newSecondToken && workspace == workspaceTestParentID {
			return mainToken, 0
		}
		t.Errorf("unexpected switch request: %s -> %s", auth, workspace)
		return "", http.StatusBadRequest
	})
	server := newAccountRefreshTestServer(t, upstream.server.URL)
	t.Cleanup(func() { _ = server.Close() })
	parent := workspaceTestParentRecord(parentToken)
	parent["source_type"] = "oauth_login"
	child := workspaceTestChildRecord(oldSecondToken)
	child["source_type"] = "oauth_login"
	if _, _, _, err := server.store.AddAccounts(nil, []map[string]any{parent, child}); err != nil {
		t.Fatal(err)
	}
	if _, err := server.refreshAccountSnapshotMode(context.Background(), workspaceTestSecondID, true); err != nil {
		t.Fatal(err)
	}
	record := workspaceTestRecordByID(t, server, workspaceTestSecondID)
	if stringValue(record["access_token"]) != newSecondToken {
		t.Fatalf("forced workspace refresh did not renew token: %#v", record)
	}
	if upstream.oauth.Load() != 0 {
		t.Fatal("workspace refresh called OAuth token endpoint")
	}
	switchCalls := upstream.switchCalls()
	if len(switchCalls) != 2 {
		t.Fatalf("unexpected switch calls: %#v", switchCalls)
	}
	if switchCalls[0].Auth != parentToken || switchCalls[0].WorkspaceID != workspaceTestSecondID {
		t.Fatalf("unexpected switch out call: %#v", switchCalls[0])
	}
	if switchCalls[1].Auth != newSecondToken || switchCalls[1].WorkspaceID != workspaceTestParentID {
		t.Fatalf("unexpected switch back call: %#v", switchCalls[1])
	}
}
