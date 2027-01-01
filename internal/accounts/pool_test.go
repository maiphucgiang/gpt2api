package accounts

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/maiphucgiang/gpt2api/internal/protocol"
	"github.com/maiphucgiang/gpt2api/internal/store"
)

func TestPoolRoundRobinAndFailureCooldown(t *testing.T) {
	root := t.TempDir()
	repository := store.New(filepath.Join(root, "accounts.json"), filepath.Join(root, "keys.json"), filepath.Join(root, "config.json"))
	if err := repository.SaveAccounts([]map[string]any{
		{"access_token": "one", "pool": "basic", "enabled": true, "status": "正常"},
		{"access_token": "two", "pool": "basic", "enabled": true, "status": "正常"},
	}); err != nil {
		t.Fatal(err)
	}
	pool := New(repository)
	first, err := pool.Reserve(context.Background(), []string{"basic"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	pool.Release(first)
	pool.Feedback(first.Account, 429, nil)
	second, err := pool.Reserve(context.Background(), []string{"basic"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Release(second)
	if second.Account.Token == first.Account.Token {
		t.Fatalf("cooling account selected again: %s", second.Account.Token)
	}
}

func TestSyncAccountsLockedPreservesNewestRevision(t *testing.T) {
	p := New(nil)
	itemsV1 := []map[string]any{{"access_token": "v1", "pool": "basic"}}
	itemsV2 := []map[string]any{{"access_token": "v2", "pool": "basic"}}
	itemsV3 := []map[string]any{{"access_token": "v3", "pool": "basic"}}

	p.mu.Lock()
	defer p.mu.Unlock()
	p.syncAccountsLocked(itemsV2, 2)
	p.syncAccountsLocked(itemsV1, 1)
	if p.revision != 2 || len(p.accounts) != 1 || p.accounts[0].Token != "v2" {
		t.Fatalf("older revision changed cache: revision=%d, accounts=%#v", p.revision, p.accounts)
	}

	p.syncAccountsLocked(itemsV3, 3)
	if p.revision != 3 || len(p.accounts) != 1 || p.accounts[0].Token != "v3" {
		t.Fatalf("newer revision did not update cache: revision=%d, accounts=%#v", p.revision, p.accounts)
	}
}

func TestPoolCooldownOnlyRemainingReportsOnlyMemoryCooldown(t *testing.T) {
	root := t.TempDir()
	repository := store.New(filepath.Join(root, "accounts.json"), filepath.Join(root, "keys.json"), filepath.Join(root, "config.json"))
	if err := repository.SaveAccounts([]map[string]any{{"access_token": "one", "pool": "basic", "enabled": true, "status": "正常"}}); err != nil {
		t.Fatal(err)
	}
	p := New(repository)
	lease, err := p.Reserve(context.Background(), []string{"basic"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	p.Release(lease)

	now := time.Now()
	p.mu.Lock()
	p.cooldowns[lease.Account.Token] = now.Add(200 * time.Millisecond)
	p.mu.Unlock()

	remaining, found, err := p.CooldownOnlyRemaining([]string{"basic"}, nil, func(account Account) bool {
		return account.Token == lease.Account.Token
	}, now, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !found || remaining < 50*time.Millisecond || remaining > 300*time.Millisecond {
		t.Fatalf("cooldown query = %v, found=%v", remaining, found)
	}

	p.mu.Lock()
	delete(p.cooldowns, lease.Account.Token)
	p.mu.Unlock()
	remaining, found, err = p.CooldownOnlyRemaining([]string{"basic"}, nil, nil, time.Now(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if found || remaining != 0 {
		t.Fatalf("cleared cooldown query = %v, found=%v", remaining, found)
	}

	p.mu.Lock()
	p.cooldowns[lease.Account.Token] = time.Now().Add(200 * time.Millisecond)
	p.mu.Unlock()
	if _, _, err := repository.UpdateAccount(lease.Account.Token, map[string]any{"status": "限流"}); err != nil {
		t.Fatal(err)
	}
	remaining, found, err = p.CooldownOnlyRemaining([]string{"basic"}, nil, nil, time.Now(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if found || remaining != 0 {
		t.Fatalf("rate-limited account was reported as cooldown-only: %v, found=%v", remaining, found)
	}
}

func TestPoolCooldownOnlyRemainingIgnoresFullInflightAccount(t *testing.T) {
	root := t.TempDir()
	repository := store.New(filepath.Join(root, "accounts.json"), filepath.Join(root, "keys.json"), filepath.Join(root, "config.json"))
	if err := repository.SaveAccounts([]map[string]any{{"access_token": "one", "pool": "basic", "enabled": true, "status": "正常"}}); err != nil {
		t.Fatal(err)
	}
	p := New(repository)
	lease, err := p.ReserveMatchingLimit(context.Background(), []string{"basic"}, nil, nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Release(lease)

	now := time.Now()
	p.mu.Lock()
	p.cooldowns[lease.Account.Token] = now.Add(10 * time.Second)
	p.mu.Unlock()

	remaining, found, err := p.CooldownOnlyRemaining([]string{"basic"}, nil, nil, now, 1)
	if err != nil {
		t.Fatal(err)
	}
	if found || remaining != 0 {
		t.Fatalf("full inflight account was reported as cooldown-only: %v, found=%v", remaining, found)
	}
}

func TestPoolFeedbackHonorsUpstreamRetryWindow(t *testing.T) {
	root := t.TempDir()
	repository := store.New(filepath.Join(root, "accounts.json"), filepath.Join(root, "keys.json"), filepath.Join(root, "config.json"))
	if err := repository.SaveAccounts([]map[string]any{{"access_token": "one", "pool": "basic", "enabled": true, "status": "正常"}}); err != nil {
		t.Fatal(err)
	}
	p := New(repository)
	account := Account{Token: "one", Pool: "basic", Fields: map[string]any{"email": "one@example.test"}}
	before := time.Now().Add(19 * time.Hour)
	p.Feedback(account, 429, errors.New("{\"message\":\"Please try again in 20 hours.\"}"))
	if until := p.cooldowns[account.Token]; until.Before(before) {
		t.Fatalf("expected hour-scale cooldown, got %v", until)
	}
	items, err := repository.AccountList()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0]["cooldown_until"] == nil || items[0]["cooldown_until"] == "" {
		t.Fatalf("expected persisted cooldown_until, got %#v", items)
	}
}

func TestRetryAfterDurationPrefersUpstreamHeader(t *testing.T) {
	err := &protocol.UpstreamError{Status: 429, Message: "Please try again in 20 hours.", RetryAfter: 90 * time.Second}
	if got := RetryAfterDuration(err); got != 90*time.Second {
		t.Fatalf("RetryAfterDuration = %v", got)
	}
}

func TestPoolFeedbackInvokesInvalidCallbackOnlyForAuthFailures(t *testing.T) {
	root := t.TempDir()
	repository := store.New(filepath.Join(root, "accounts.json"), filepath.Join(root, "keys.json"), filepath.Join(root, "config.json"))
	if err := repository.SaveAccounts([]map[string]any{{"access_token": "one", "pool": "basic", "enabled": true, "status": "正常"}}); err != nil {
		t.Fatal(err)
	}
	p := New(repository)
	called := 0
	p.SetInvalidCallback(func(account Account) {
		called++
		if account.Token != "one" {
			t.Errorf("unexpected callback account: %#v", account)
		}
	})
	account := Account{Token: "one", Pool: "basic", Fields: map[string]any{"email": "one@example.test"}}
	p.Feedback(account, 502, errors.New("upstream error"))
	if called != 0 {
		t.Fatalf("temporary upstream error invoked invalid callback %d times", called)
	}
	p.Feedback(account, 403, errors.New("cloudflare forbidden"))
	if called != 0 {
		t.Fatalf("temporary forbidden response invoked invalid callback %d times", called)
	}
	items, err := repository.AccountList()
	if err != nil {
		t.Fatal(err)
	}
	if got := items[0]["status"]; got != "正常" {
		t.Fatalf("403 marked account abnormal: %#v", items[0])
	}
	p.Feedback(account, 401, errors.New("unauthorized"))
	if called != 1 {
		t.Fatalf("expected one invalid callback, got %d", called)
	}
}

func TestPoolSuccessfulFeedbackClearsStaleRequestAbnormalState(t *testing.T) {
	root := t.TempDir()
	repository := store.New(filepath.Join(root, "accounts.json"), filepath.Join(root, "keys.json"), filepath.Join(root, "config.json"))
	stored := map[string]any{
		"access_token": "one", "pool": "basic", "enabled": true, "status": "异常",
		"status_reason_code": "auth_invalid", "last_error_kind": "auth_invalid",
		"last_error_status": 403, "last_error_message": "temporary forbidden", "invalid_count": 1,
	}
	if err := repository.SaveAccounts([]map[string]any{stored}); err != nil {
		t.Fatal(err)
	}
	p := New(repository)
	p.Feedback(Account{Token: "one", Pool: "basic", Fields: stored}, 200, nil)
	items, err := repository.AccountList()
	if err != nil {
		t.Fatal(err)
	}
	if items[0]["status"] != "正常" || intValue(items[0]["invalid_count"]) != 0 || stringValue(items[0]["last_error_kind"]) != "" {
		t.Fatalf("successful request did not recover account: %#v", items[0])
	}
}

func TestPoolConcurrencyLimitWaitsForAccountRelease(t *testing.T) {
	root := t.TempDir()
	repository := store.New(filepath.Join(root, "accounts.json"), filepath.Join(root, "keys.json"), filepath.Join(root, "config.json"))
	if err := repository.SaveAccounts([]map[string]any{{"access_token": "one", "pool": "basic", "enabled": true, "status": "正常"}}); err != nil {
		t.Fatal(err)
	}
	pool := New(repository)
	first, err := pool.ReserveMatchingLimit(context.Background(), []string{"basic"}, nil, nil, 1)
	if err != nil {
		t.Fatal(err)
	}

	acquired := make(chan *Lease, 1)
	errorsOut := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	go func() {
		lease, reserveErr := pool.ReserveMatchingLimit(ctx, []string{"basic"}, nil, nil, 1)
		if reserveErr != nil {
			errorsOut <- reserveErr
			return
		}
		acquired <- lease
	}()
	select {
	case lease := <-acquired:
		pool.Release(lease)
		t.Fatal("second request bypassed the per-account concurrency limit")
	case err := <-errorsOut:
		t.Fatalf("second request failed instead of waiting: %v", err)
	case <-time.After(40 * time.Millisecond):
	}

	pool.Release(first)
	select {
	case lease := <-acquired:
		pool.Release(lease)
	case err := <-errorsOut:
		t.Fatalf("waiting request failed after release: %v", err)
	case <-time.After(time.Second):
		t.Fatal("waiting request was not woken after account release")
	}
}

func BenchmarkPoolReserveWithTwoThousandCachedAccounts(b *testing.B) {
	root := b.TempDir()
	repository := store.New(filepath.Join(root, "accounts.json"), filepath.Join(root, "keys.json"), filepath.Join(root, "config.json"))
	items := make([]map[string]any, 2000)
	for index := range items {
		items[index] = map[string]any{"access_token": fmt.Sprintf("token-%04d", index), "pool": "basic", "enabled": true, "status": "正常"}
	}
	if err := repository.SaveAccounts(items); err != nil {
		b.Fatal(err)
	}
	pool := New(repository)
	b.ResetTimer()
	for index := 0; index < b.N; index++ {
		lease, err := pool.ReserveMatchingLimit(context.Background(), []string{"basic"}, nil, nil, 1)
		if err != nil {
			b.Fatal(err)
		}
		pool.Release(lease)
	}
}
