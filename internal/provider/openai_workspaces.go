package provider

import (
	"context"
	"errors"
	"net/http"
)

func (c *OpenAIAccountClient) SwitchWorkspaceToken(ctx context.Context, account map[string]any, workspaceID string) (string, error) {
	accessToken := aiString(account, "access_token", "accessToken", "token")
	if accessToken == "" {
		return "", errors.New("access_token is required")
	}
	response, err := c.getJSON(ctx, http.MethodPost, "/backend-api/accounts/switch-workspace-token", accessToken, account, map[string]any{"workspace_id": workspaceID})
	if err != nil {
		return "", err
	}
	token := aiString(response, "access_token")
	if token == "" {
		return "", errors.New("switch workspace response has no access_token")
	}
	return token, nil
}
