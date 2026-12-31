package httpapi

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/maiphucgiang/gpt2api/internal/accountpolicy"
	"github.com/maiphucgiang/gpt2api/internal/accounts"
)

const highResolutionImageMaxEdge = 1920
const highResolutionPaidCooldownWakePadding = 25 * time.Millisecond

var highResolutionPaidCooldownGrace = 15 * time.Second

func isHighResolutionImageSize(size string) bool {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(size)), "x")
	if len(parts) != 2 {
		return false
	}
	width, widthErr := strconv.Atoi(parts[0])
	height, heightErr := strconv.Atoi(parts[1])
	return widthErr == nil && heightErr == nil && max(width, height) > highResolutionImageMaxEdge
}

// 当没有仍处于冷却中的付费号时，最后补查一次付费选号，以覆盖查询前冷却恰好到期的窗口。
func reserveWithCooldownGrace(
	ctx context.Context,
	graceMax time.Duration,
	cooldownRemaining func() (time.Duration, bool),
	reservePaid func(context.Context) (*accounts.Lease, error),
) (*accounts.Lease, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	graceCtx, cancel := context.WithTimeout(ctx, graceMax)
	defer cancel()

	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := graceCtx.Err(); err != nil {
			return nil, err
		}

		remaining, ok := cooldownRemaining()
		if !ok {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if err := graceCtx.Err(); err != nil {
				return nil, err
			}
			lease, err := reservePaid(graceCtx)
			if err == nil {
				return lease, nil
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return nil, err
		}

		waitFor := remaining + highResolutionPaidCooldownWakePadding
		if deadline, ok := graceCtx.Deadline(); ok {
			graceRemaining := time.Until(deadline)
			if graceRemaining <= 0 {
				<-graceCtx.Done()
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				return nil, graceCtx.Err()
			}
			if waitFor > graceRemaining {
				waitFor = graceRemaining
			}
		}

		timer := time.NewTimer(waitFor)
		select {
		case <-timer.C:
		case <-graceCtx.Done():
		}
		timer.Stop()

		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := graceCtx.Err(); err != nil {
			return nil, err
		}
		if deadline, ok := graceCtx.Deadline(); ok && !time.Now().Before(deadline) {
			<-graceCtx.Done()
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return nil, graceCtx.Err()
		}

		lease, err := reservePaid(graceCtx)
		if err == nil {
			return lease, nil
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := graceCtx.Err(); err != nil {
			return nil, err
		}
	}
}

// High-resolution requests prefer verified paid accounts and use other OpenAI
// accounts only when no paid account can currently be scheduled.
func (s *Server) reserveOpenAIImageAccount(ctx context.Context, excluded map[string]bool, size string) (*accounts.Lease, error) {
	pools := []string{"basic", "super", "heavy"}
	if !isHighResolutionImageSize(size) {
		return s.accountPool.ReserveMatchingLimit(ctx, pools, excluded, isOpenAIAccount, s.cfg.ImageAccountLimit)
	}

	paid := func(account accounts.Account) bool {
		return isOpenAIAccount(account) && accountpolicy.SubscriptionEligible(account.Fields, time.Now())
	}
	lease, err := s.accountPool.ReserveMatchingLimit(ctx, pools, excluded, paid, s.cfg.ImageAccountLimit)
	if !errors.Is(err, accounts.ErrUnavailable) {
		return lease, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	lease, graceErr := reserveWithCooldownGrace(
		ctx,
		highResolutionPaidCooldownGrace,
		func() (time.Duration, bool) {
			remaining, ok, err := s.accountPool.CooldownOnlyRemaining(pools, excluded, paid, time.Now())
			if err != nil {
				return 0, false
			}
			return remaining, ok
		},
		func(reserveCtx context.Context) (*accounts.Lease, error) {
			return s.accountPool.ReserveMatchingLimit(reserveCtx, pools, excluded, paid, s.cfg.ImageAccountLimit)
		},
	)
	if lease != nil && graceErr == nil {
		return lease, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return s.accountPool.ReserveMatchingLimit(ctx, pools, excluded, isOpenAIAccount, s.cfg.ImageAccountLimit)
}
