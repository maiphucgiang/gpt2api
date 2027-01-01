package httpapi

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/maiphucgiang/gpt2api/internal/accounts"
)

func imageAccountPolicyFixture(id, token, plan string, active bool, checked time.Time) map[string]any {
	workspace := id + "-workspace"
	account := map[string]any{
		"id":                        id,
		"access_token":              token,
		"account_id":                workspace,
		"source_type":               "chatgpt_web",
		"pool":                      "basic",
		"enabled":                   true,
		"status":                    "正常",
		"subscription_plan":         plan,
		"subscription_active":       active,
		"subscription_workspace_id": workspace,
		"subscription_checked_at":   checked.UTC().Format(time.RFC3339),
	}
	if active {
		account["subscription_expires_at"] = time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	}
	return account
}

func newImageAccountPolicyServer(t *testing.T, items ...map[string]any) *Server {
	t.Helper()
	cfg := adminTestConfig(t.TempDir())
	cfg.ImageAccountLimit = 1
	server := New(cfg)
	t.Cleanup(func() { _ = server.Close() })
	if _, _, _, err := server.store.AddAccounts(nil, items); err != nil {
		t.Fatal(err)
	}
	return server
}

func cooldownPaidImageAccount(t *testing.T, server *Server) {
	t.Helper()
	lease, err := server.accountPool.ReserveMatching(context.Background(), []string{"basic", "super", "heavy"}, nil, func(account accounts.Account) bool {
		return account.Token == "paid-token"
	})
	if err != nil {
		t.Fatal(err)
	}
	server.accountPool.Release(lease)
	server.accountPool.Feedback(lease.Account, 504, errors.New("upstream timeout"))
}

func TestReserveWithCooldownGraceRetriesPaidSelectionWhenNoCooldown(t *testing.T) {
	want := &accounts.Lease{}
	calls := 0
	lease, err := reserveWithCooldownGrace(
		context.Background(),
		time.Second,
		func() (time.Duration, bool, error) { return 0, false, nil },
		func(ctx context.Context) (*accounts.Lease, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			calls++
			return want, nil
		},
		func(*accounts.Lease) {},
	)
	if err != nil {
		t.Fatal(err)
	}
	if lease != want || calls != 1 {
		t.Fatalf("direct paid reserve = lease %p, calls=%d", lease, calls)
	}

	calls = 0
	reservePaid := func(ctx context.Context) (*accounts.Lease, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		calls++
		if calls == 1 {
			return nil, accounts.ErrUnavailable
		}
		return want, nil
	}
	first, err := reservePaid(context.Background())
	if first != nil || !errors.Is(err, accounts.ErrUnavailable) {
		t.Fatalf("initial paid reserve = lease %p, error=%v", first, err)
	}
	lease, err = reserveWithCooldownGrace(
		context.Background(),
		time.Second,
		func() (time.Duration, bool, error) { return 0, false, nil },
		reservePaid,
		func(*accounts.Lease) {},
	)
	if err != nil {
		t.Fatal(err)
	}
	if lease != want || calls != 2 {
		t.Fatalf("fallback paid reserve = lease %p, calls=%d", lease, calls)
	}
}

func TestReserveWithCooldownGraceReturnsParentCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	entered := make(chan struct{})
	var once sync.Once
	doneCh := make(chan struct{})
	var lease *accounts.Lease
	var err error
	go func() {
		lease, err = reserveWithCooldownGrace(
			ctx,
			time.Second,
			func() (time.Duration, bool, error) {
				once.Do(func() { close(entered) })
				return 5 * time.Second, true, nil
			},
			func(ctx context.Context) (*accounts.Lease, error) {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				return &accounts.Lease{}, nil
			},
			func(*accounts.Lease) {},
		)
		close(doneCh)
	}()

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("reserve did not enter cooldown check")
	}
	select {
	case <-doneCh:
		t.Fatal("reserve returned before the parent context was canceled")
	default:
	}

	cancel()
	select {
	case <-doneCh:
	case <-time.After(100 * time.Millisecond):
		t.Fatal("reserve did not return after the parent context was canceled")
	}
	if lease != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("parent cancellation = lease %p, error=%v", lease, err)
	}
}

func TestReserveWithCooldownGraceReleasesLeaseAfterParentCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	want := &accounts.Lease{}
	released := make([]*accounts.Lease, 0, 1)
	lease, err := reserveWithCooldownGrace(
		ctx,
		time.Second,
		func() (time.Duration, bool, error) { return 0, false, nil },
		func(context.Context) (*accounts.Lease, error) {
			cancel()
			return want, nil
		},
		func(lease *accounts.Lease) { released = append(released, lease) },
	)
	if lease != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("parent cancellation after reserve = lease %p, error=%v", lease, err)
	}
	if len(released) != 1 || released[0] != want {
		t.Fatalf("released leases = %v, want [%p]", released, want)
	}
}

func TestReserveWithCooldownGraceReleasesLeaseAfterGraceDeadline(t *testing.T) {
	want := &accounts.Lease{}
	released := make([]*accounts.Lease, 0, 1)
	lease, err := reserveWithCooldownGrace(
		context.Background(),
		30*time.Millisecond,
		func() (time.Duration, bool, error) { return 0, false, nil },
		func(ctx context.Context) (*accounts.Lease, error) {
			select {
			case <-ctx.Done():
			case <-time.After(500 * time.Millisecond):
				t.Fatal("tick context did not expire in time")
			}
			time.Sleep(5 * time.Millisecond)
			return want, nil
		},
		func(lease *accounts.Lease) { released = append(released, lease) },
	)
	if lease != nil || !errors.Is(err, errPaidCooldownGraceTimeout) {
		t.Fatalf("grace deadline after reserve = lease %p, error=%v", lease, err)
	}
	if len(released) != 1 || released[0] != want {
		t.Fatalf("released leases = %v, want [%p]", released, want)
	}
}

func TestReserveWithCooldownGraceReleasesLeaseOnUnavailableRetry(t *testing.T) {
	extra := &accounts.Lease{}
	want := &accounts.Lease{}
	released := make([]*accounts.Lease, 0, 1)
	calls := 0
	lease, err := reserveWithCooldownGrace(
		context.Background(),
		time.Second,
		func() (time.Duration, bool, error) { return 0, false, nil },
		func(context.Context) (*accounts.Lease, error) {
			calls++
			if calls == 1 {
				return extra, accounts.ErrUnavailable
			}
			return want, nil
		},
		func(lease *accounts.Lease) { released = append(released, lease) },
	)
	if err != nil || lease != want {
		t.Fatalf("retry after unavailable = lease %p, error=%v", lease, err)
	}
	if len(released) != 1 || released[0] != extra {
		t.Fatalf("released leases = %v, want [%p]", released, extra)
	}
}

func TestReserveWithCooldownGraceReturnsGraceDeadline(t *testing.T) {
	started := time.Now()
	lease, err := reserveWithCooldownGrace(
		context.Background(),
		80*time.Millisecond,
		func() (time.Duration, bool, error) { return 5 * time.Second, true, nil },
		func(ctx context.Context) (*accounts.Lease, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return &accounts.Lease{}, nil
		},
		func(*accounts.Lease) {},
	)
	if lease != nil || !errors.Is(err, errPaidCooldownGraceTimeout) {
		t.Fatalf("grace deadline = lease %p, error=%v", lease, err)
	}
	if elapsed := time.Since(started); elapsed < 50*time.Millisecond || elapsed > time.Second {
		t.Fatalf("grace deadline elapsed = %v", elapsed)
	}
}

func TestReserveWithCooldownGracePropagatesCooldownError(t *testing.T) {
	errStoreBroken := errors.New("store read failed")
	calls := 0
	lease, err := reserveWithCooldownGrace(
		context.Background(),
		time.Second,
		func() (time.Duration, bool, error) { return 0, false, errStoreBroken },
		func(context.Context) (*accounts.Lease, error) {
			calls++
			return &accounts.Lease{}, nil
		},
		func(*accounts.Lease) {},
	)
	if lease != nil || !errors.Is(err, errStoreBroken) {
		t.Fatalf("cooldown error = lease %p, error=%v", lease, err)
	}
	if calls != 0 {
		t.Fatalf("paid reserve was called %d times after cooldown error", calls)
	}
}

func TestReserveWithCooldownGraceReturnsUnexpectedReserveError(t *testing.T) {
	errInternal := errors.New("paid reserve failed")
	calls := 0
	lease, err := reserveWithCooldownGrace(
		context.Background(),
		time.Second,
		func() (time.Duration, bool, error) { return 5 * time.Millisecond, true, nil },
		func(ctx context.Context) (*accounts.Lease, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			calls++
			return nil, errInternal
		},
		func(*accounts.Lease) {},
	)
	if lease != nil || !errors.Is(err, errInternal) {
		t.Fatalf("reserve error = lease %p, error=%v", lease, err)
	}
	if calls != 1 {
		t.Fatalf("paid reserve was called %d times", calls)
	}
}

func TestReserveWithCooldownGraceDetectsClearedCooldown(t *testing.T) {
	originalPollInterval := highResolutionPaidCooldownPollInterval
	highResolutionPaidCooldownPollInterval = 10 * time.Millisecond
	t.Cleanup(func() { highResolutionPaidCooldownPollInterval = originalPollInterval })

	want := &accounts.Lease{}
	cooldownChecks := 0
	reserveCalls := 0
	started := time.Now()
	lease, err := reserveWithCooldownGrace(
		context.Background(),
		time.Second,
		func() (time.Duration, bool, error) {
			cooldownChecks++
			if cooldownChecks <= 2 {
				return 5 * time.Second, true, nil
			}
			return 0, false, nil
		},
		func(ctx context.Context) (*accounts.Lease, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			reserveCalls++
			if reserveCalls < 3 {
				return nil, accounts.ErrUnavailable
			}
			return want, nil
		},
		func(*accounts.Lease) {},
	)
	if err != nil {
		t.Fatal(err)
	}
	if lease != want || cooldownChecks != 3 || reserveCalls != 3 {
		t.Fatalf("cleared cooldown recovery = lease %p, cooldown checks=%d, reserve calls=%d", lease, cooldownChecks, reserveCalls)
	}
	if elapsed := time.Since(started); elapsed >= 200*time.Millisecond {
		t.Fatalf("cleared cooldown recovery took %v", elapsed)
	}
}

func TestHighResolutionImageAccountPrefersPaid(t *testing.T) {
	now := time.Now()
	server := newImageAccountPolicyServer(t,
		imageAccountPolicyFixture("free", "free-token", "free", false, now),
		imageAccountPolicyFixture("paid", "paid-token", "plus", true, now),
	)
	for _, size := range []string{"1921x1088", "2048x2048", "3840x2160"} {
		lease, err := server.reserveOpenAIImageAccount(context.Background(), nil, size)
		if err != nil {
			t.Fatalf("reserve %s: %v", size, err)
		}
		if lease.Account.Token != "paid-token" {
			t.Fatalf("reserve %s selected %q", size, lease.Account.Token)
		}
		server.accountPool.Release(lease)
	}
}

func TestStandardResolutionImageAccountAllowsFree(t *testing.T) {
	server := newImageAccountPolicyServer(t,
		imageAccountPolicyFixture("free", "free-token", "free", false, time.Now()),
	)
	for _, size := range []string{"", "auto", "1024x1024", "1920x1088"} {
		lease, err := server.reserveOpenAIImageAccount(context.Background(), nil, size)
		if err != nil {
			t.Fatalf("reserve %s: %v", size, err)
		}
		if lease.Account.Token != "free-token" {
			t.Fatalf("reserve %s selected %q", size, lease.Account.Token)
		}
		server.accountPool.Release(lease)
	}
}

func TestHighResolutionImageAccountFallsBackToFree(t *testing.T) {
	now := time.Now()
	tests := []struct {
		name     string
		items    []map[string]any
		excluded map[string]bool
	}{
		{
			name:  "no paid account",
			items: []map[string]any{imageAccountPolicyFixture("free", "free-token", "free", false, now)},
		},
		{
			name: "paid subscription is stale",
			items: []map[string]any{
				imageAccountPolicyFixture("free", "free-token", "free", false, now),
				imageAccountPolicyFixture("paid", "paid-token", "plus", true, now.Add(-2*time.Hour)),
			},
		},
		{
			name: "paid attempt was excluded",
			items: []map[string]any{
				imageAccountPolicyFixture("free", "free-token", "free", false, now),
				imageAccountPolicyFixture("paid", "paid-token", "plus", true, now),
			},
			excluded: map[string]bool{"paid-token": true},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := newImageAccountPolicyServer(t, test.items...)
			lease, err := server.reserveOpenAIImageAccount(context.Background(), test.excluded, "2048x2048")
			if err != nil {
				t.Fatal(err)
			}
			defer server.accountPool.Release(lease)
			if lease.Account.Token != "free-token" {
				t.Fatalf("selected %q", lease.Account.Token)
			}
		})
	}
}

func TestHighResolutionImageAccountWaitsForBusyPaidAccount(t *testing.T) {
	now := time.Now()
	server := newImageAccountPolicyServer(t,
		imageAccountPolicyFixture("free", "free-token", "free", false, now),
		imageAccountPolicyFixture("paid", "paid-token", "plus", true, now),
	)
	held, err := server.reserveOpenAIImageAccount(context.Background(), nil, "2048x2048")
	if err != nil {
		t.Fatal(err)
	}
	defer server.accountPool.Release(held)

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	lease, err := server.reserveOpenAIImageAccount(ctx, nil, "2048x2048")
	if lease != nil {
		server.accountPool.Release(lease)
		t.Fatal("busy paid account immediately fell back to free")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected wait deadline, got %v", err)
	}
}

func TestHighResolutionImageAccountWaitsForShortPaidCooldown(t *testing.T) {
	originalGrace := highResolutionPaidCooldownGrace
	highResolutionPaidCooldownGrace = 7 * time.Second
	t.Cleanup(func() { highResolutionPaidCooldownGrace = originalGrace })

	now := time.Now()
	server := newImageAccountPolicyServer(t,
		imageAccountPolicyFixture("free", "free-token", "free", false, now),
		imageAccountPolicyFixture("paid", "paid-token", "plus", true, now),
	)
	cooldownPaidImageAccount(t, server)

	started := time.Now()
	lease, err := server.reserveOpenAIImageAccount(context.Background(), nil, "2048x1536")
	elapsed := time.Since(started)
	if err != nil {
		t.Fatal(err)
	}
	defer server.accountPool.Release(lease)
	if lease.Account.Token != "paid-token" {
		t.Fatalf("selected %q after cooldown", lease.Account.Token)
	}
	if elapsed < 4*time.Second || elapsed >= 7*time.Second {
		t.Fatalf("short cooldown was not awaited within grace: %v", elapsed)
	}
}

func TestHighResolutionImageAccountFallsBackAfterPaidCooldownGrace(t *testing.T) {
	originalGrace := highResolutionPaidCooldownGrace
	highResolutionPaidCooldownGrace = 300 * time.Millisecond
	t.Cleanup(func() { highResolutionPaidCooldownGrace = originalGrace })

	now := time.Now()
	server := newImageAccountPolicyServer(t,
		imageAccountPolicyFixture("free", "free-token", "free", false, now),
		imageAccountPolicyFixture("paid", "paid-token", "plus", true, now),
	)
	cooldownPaidImageAccount(t, server)

	started := time.Now()
	lease, err := server.reserveOpenAIImageAccount(context.Background(), nil, "2048x1536")
	elapsed := time.Since(started)
	if err != nil {
		t.Fatal(err)
	}
	defer server.accountPool.Release(lease)
	if lease.Account.Token != "free-token" {
		t.Fatalf("selected %q after grace expired", lease.Account.Token)
	}
	if elapsed < 250*time.Millisecond || elapsed >= 3*time.Second {
		t.Fatalf("cooldown grace duration = %v", elapsed)
	}
}

func TestHighResolutionImageAccountDoesNotFallBackAfterParentCancellation(t *testing.T) {
	for _, test := range []struct {
		name   string
		cancel func() (context.Context, context.CancelFunc)
		want   error
	}{
		{
			name: "deadline",
			cancel: func() (context.Context, context.CancelFunc) {
				return context.WithTimeout(context.Background(), 100*time.Millisecond)
			},
			want: context.DeadlineExceeded,
		},
		{
			name: "manual cancel",
			cancel: func() (context.Context, context.CancelFunc) {
				ctx, cancel := context.WithCancel(context.Background())
				go func() {
					time.Sleep(100 * time.Millisecond)
					cancel()
				}()
				return ctx, cancel
			},
			want: context.Canceled,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			now := time.Now()
			server := newImageAccountPolicyServer(t,
				imageAccountPolicyFixture("free", "free-token", "free", false, now),
				imageAccountPolicyFixture("paid", "paid-token", "plus", true, now),
			)
			cooldownPaidImageAccount(t, server)

			ctx, cancel := test.cancel()
			defer cancel()
			lease, err := server.reserveOpenAIImageAccount(ctx, nil, "2048x1536")
			if lease != nil {
				server.accountPool.Release(lease)
				t.Fatalf("parent cancellation returned %q instead of an error", lease.Account.Token)
			}
			if !errors.Is(err, test.want) {
				t.Fatalf("expected %v, got %v", test.want, err)
			}
		})
	}
}

func TestStandardResolutionImageAccountDoesNotWaitForPaidCooldown(t *testing.T) {
	now := time.Now()
	server := newImageAccountPolicyServer(t,
		imageAccountPolicyFixture("free", "free-token", "free", false, now),
		imageAccountPolicyFixture("paid", "paid-token", "plus", true, now),
	)
	cooldownPaidImageAccount(t, server)

	started := time.Now()
	lease, err := server.reserveOpenAIImageAccount(context.Background(), nil, "1024x1024")
	elapsed := time.Since(started)
	if err != nil {
		t.Fatal(err)
	}
	defer server.accountPool.Release(lease)
	if lease.Account.Token != "free-token" {
		t.Fatalf("selected %q for standard resolution", lease.Account.Token)
	}
	if elapsed >= time.Second {
		t.Fatalf("standard resolution waited for cooldown: %v", elapsed)
	}
}

func TestHighResolutionImageAccountDoesNotWaitForRateLimitedPaidAccount(t *testing.T) {
	now := time.Now()
	paid := imageAccountPolicyFixture("paid", "paid-token", "plus", true, now)
	paid["status"] = "限流"
	server := newImageAccountPolicyServer(t,
		imageAccountPolicyFixture("free", "free-token", "free", false, now),
		paid,
	)

	started := time.Now()
	lease, err := server.reserveOpenAIImageAccount(context.Background(), nil, "2048x1536")
	elapsed := time.Since(started)
	if err != nil {
		t.Fatal(err)
	}
	defer server.accountPool.Release(lease)
	if lease.Account.Token != "free-token" {
		t.Fatalf("selected %q with a rate-limited paid account", lease.Account.Token)
	}
	if elapsed >= 500*time.Millisecond {
		t.Fatalf("rate-limited account triggered cooldown grace: %v", elapsed)
	}
}
