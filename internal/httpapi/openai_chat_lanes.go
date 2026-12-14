package httpapi

import (
	"github.com/maiphucgiang/gpt2api/internal/accounts"
	"github.com/maiphucgiang/gpt2api/internal/model"
)

func resolveOpenAIChatRequestModel(account accounts.Account, id string) (string, bool) {
	return model.UpstreamModelForAccount(account.Fields, id)
}

func openAIChatAccountMatcher(id string) func(accounts.Account) bool {
	return func(account accounts.Account) bool {
		if !isOpenAIAccount(account) {
			return false
		}
		_, ok := resolveOpenAIChatRequestModel(account, id)
		return ok
	}
}
