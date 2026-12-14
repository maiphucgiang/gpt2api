package httpapi

import (
	"context"
	"time"

	"github.com/maiphucgiang/gpt2api/internal/accountpolicy"
	"github.com/maiphucgiang/gpt2api/internal/provider"
	"github.com/maiphucgiang/gpt2api/internal/store"
)

func isWorkspaceAccount(account map[string]any) bool {
	return stringValue(account["workspace_parent_id"]) != ""
}

func (s *Server) syncAccountWorkspaces(ctx context.Context, parent map[string]any) map[string]any {
	err := s.createMissingWorkspaceAccounts(ctx, parent)
	updates := map[string]any{"workspace_sync_error": nil}
	if err != nil {
		updates["workspace_sync_error"] = safeRefreshError(err)
	}
	updated, _, updateErr := s.store.UpdateAccount(accountToken(parent), updates)
	if updateErr != nil {
		return parent
	}
	return updated
}

func (s *Server) createMissingWorkspaceAccounts(ctx context.Context, parent map[string]any) error {
	items, err := s.store.AccountList()
	if err != nil {
		return err
	}
	client := s.openAIAccountClient()
	_, parentWorkspace := accountpolicy.Identity(parent)
	parentID := store.AccountID(parent)
	workspaces, _ := parent["workspaces"].([]any)
	for _, raw := range workspaces {
		workspace, _ := raw.(map[string]any)
		accountID := stringValue(workspace["account_id"])
		if accountID == "" || accountID == parentWorkspace {
			continue
		}
		if workspaceAccountExists(items, accountID) {
			continue
		}
		token, err := client.SwitchWorkspaceToken(ctx, parent, accountID)
		if err != nil {
			return err
		}
		record := map[string]any{
			"id":                  accountID,
			"account_id":          accountID,
			"workspace_parent_id": parentID,
			"access_token":        token,
			"source_type":         parent["source_type"],
			"enabled":             true,
			"status":              "正常",
		}
		if _, _, _, err := s.store.AddAccounts(nil, []map[string]any{record}); err != nil {
			return err
		}
		items = append(items, record)
		if _, err := client.SwitchWorkspaceToken(ctx, map[string]any{"access_token": token, "account_id": accountID}, parentWorkspace); err != nil {
			if _, _, updateErr := s.store.UpdateAccount(token, map[string]any{
				"workspace_switchback_pending": parentWorkspace,
				"workspace_token_error":        safeRefreshError(err),
			}); updateErr != nil {
				return updateErr
			}
			return err
		}
		if _, err := s.refreshAccountSnapshot(context.WithValue(ctx, workspaceParentRefreshKey{}, parentID), accountID); err != nil {
			return err
		}
	}
	return nil
}

func workspaceAccountExists(items []map[string]any, accountID string) bool {
	for _, item := range items {
		if store.AccountID(item) == accountID || stringValue(item["account_id"]) == accountID {
			return true
		}
	}
	return false
}

func (s *Server) prepareWorkspaceAccountRefresh(ctx context.Context, client *provider.OpenAIAccountClient, account map[string]any, version store.CredentialVersion, rotate bool) (map[string]any, store.CredentialVersion, error) {
	workspaceID := stringValue(account["account_id"])
	if pending := stringValue(account["workspace_switchback_pending"]); pending != "" {
		if _, err := client.SwitchWorkspaceToken(ctx, account, pending); err != nil {
			return account, version, err
		}
		updated, _, err := s.store.UpdateAccount(accountToken(account), map[string]any{
			"workspace_switchback_pending": nil,
			"workspace_token_error":        nil,
		})
		if err != nil {
			return account, version, err
		}
		account = updated
		version = store.CredentialsOf(updated)
	}
	expiry := accountpolicy.Expiry(account)
	needsRenewal := rotate || accountToken(account) == "" || (!expiry.IsZero() && time.Until(expiry) <= 24*time.Hour) || !boolValue(account["survival_alive"], true)
	if !needsRenewal {
		return account, version, nil
	}
	parentID := stringValue(account["workspace_parent_id"])
	parent, err := s.accountByRef(parentID)
	if err != nil {
		return account, version, err
	}
	if accountpolicy.Due(parent, time.Now()) && !workspaceParentRefreshing(ctx, parentID) {
		if _, err := s.refreshAccountSnapshot(ctx, parentID); err != nil {
			return account, version, err
		}
		parent, err = s.accountByRef(parentID)
		if err != nil {
			return account, version, err
		}
	}
	token, err := client.SwitchWorkspaceToken(ctx, parent, workspaceID)
	if err != nil {
		return account, version, err
	}
	updated, _, err := s.store.RotateAccountTokens(accountToken(account), token, "", "", nil)
	if err != nil {
		return account, version, err
	}
	account = updated
	version = store.CredentialsOf(updated)
	_, parentWorkspace := accountpolicy.Identity(parent)
	if _, err := client.SwitchWorkspaceToken(ctx, map[string]any{"access_token": token, "account_id": workspaceID}, parentWorkspace); err != nil {
		if _, _, updateErr := s.store.UpdateAccount(token, map[string]any{
			"workspace_switchback_pending": parentWorkspace,
			"workspace_token_error":        safeRefreshError(err),
		}); updateErr != nil {
			return account, version, updateErr
		}
		return account, version, err
	}
	return account, version, nil
}

func (s *Server) alignAccountWorkspaceToken(ctx context.Context, client *provider.OpenAIAccountClient, account map[string]any, version store.CredentialVersion) (map[string]any, store.CredentialVersion, error) {
	claims := accountpolicy.Claims(accountToken(account))
	auth, _ := claims["https://api.openai.com/auth"].(map[string]any)
	claimedWorkspace := stringValue(auth["chatgpt_account_id"])
	_, recordWorkspace := accountpolicy.Identity(account)
	if claimedWorkspace == "" || recordWorkspace == "" || claimedWorkspace == recordWorkspace {
		return account, version, nil
	}
	token, err := client.SwitchWorkspaceToken(ctx, account, recordWorkspace)
	if err != nil {
		return account, version, err
	}
	updated, _, err := s.store.RotateAccountTokens(accountToken(account), token, "", "", nil)
	if err != nil {
		return account, version, err
	}
	return updated, store.CredentialsOf(updated), nil
}

type workspaceParentRefreshKey struct{}

func workspaceParentRefreshing(ctx context.Context, parentID string) bool {
	value, _ := ctx.Value(workspaceParentRefreshKey{}).(string)
	return value == parentID
}
