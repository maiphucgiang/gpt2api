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
var highResolutionPaidCooldownPollInterval = 500 * time.Millisecond
var errPaidCooldownGraceTimeout = errors.New("paid cooldown grace timeout")

func isHighResolutionImageSize(size string) bool {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(size)), "x")
	if len(parts) != 2 {
		return false
	}
	width, widthErr := strconv.Atoi(parts[0])
	height, heightErr := strconv.Atoi(parts[1])
	return widthErr == nil && heightErr == nil && max(width, height) > highResolutionImageMaxEdge
}

func reserveWithCooldownGrace(
	ctx context.Context,
	graceMax time.Duration,
	cooldownRemaining func() (time.Duration, bool, error),
	reservePaid func(context.Context) (*accounts.Lease, error),
	releasePaid func(*accounts.Lease),
) (*accounts.Lease, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	graceCtx, cancel := context.WithTimeout(ctx, graceMax)
	defer cancel()
	releaseLease := func(lease *accounts.Lease) {
		if lease != nil && releasePaid != nil {
			releasePaid(lease)
		}
	}

	attemptPaid := func() (lease *accounts.Lease, reserveErr error, tickDeadline bool) {
		tickBudget := highResolutionPaidCooldownPollInterval
		if deadline, ok := graceCtx.Deadline(); ok {
			if graceRemaining := time.Until(deadline); graceRemaining < tickBudget {
				tickBudget = graceRemaining
			}
		}
		tickCtx, tickCancel := context.WithTimeout(graceCtx, tickBudget)
		defer tickCancel()
		lease, reserveErr = reservePaid(tickCtx)
		tickDeadline = errors.Is(reserveErr, context.DeadlineExceeded) &&
			tickCtx.Err() == context.DeadlineExceeded &&
			ctx.Err() == nil &&
			graceCtx.Err() == nil
		return lease, reserveErr, tickDeadline
	}

	retriedUnavailableWithoutCooldown := false
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if graceCtx.Err() != nil {
			return nil, errPaidCooldownGraceTimeout
		}

		remaining, ok, coolErr := cooldownRemaining()
		if coolErr != nil {
			return nil, coolErr
		}
		if !ok {
			lease, reserveErr, tickDeadline := attemptPaid()
			if err := ctx.Err(); err != nil {
				releaseLease(lease)
				return nil, err
			}
			if graceCtx.Err() != nil {
				releaseLease(lease)
				return nil, errPaidCooldownGraceTimeout
			}
			if reserveErr == nil {
				return lease, nil
			}
			releaseLease(lease)
			if errors.Is(reserveErr, accounts.ErrUnavailable) {
				if retriedUnavailableWithoutCooldown {
					return nil, accounts.ErrUnavailable
				}
				retriedUnavailableWithoutCooldown = true
				continue
			}
			if tickDeadline {
				continue
			}
			return nil, reserveErr
		}

		retriedUnavailableWithoutCooldown = false
		waitFor := remaining + highResolutionPaidCooldownWakePadding
		if waitFor > highResolutionPaidCooldownPollInterval {
			waitFor = highResolutionPaidCooldownPollInterval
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
		if graceCtx.Err() != nil {
			return nil, errPaidCooldownGraceTimeout
		}

		lease, reserveErr, tickDeadline := attemptPaid()
		if err := ctx.Err(); err != nil {
			releaseLease(lease)
			return nil, err
		}
		if graceCtx.Err() != nil {
			releaseLease(lease)
			return nil, errPaidCooldownGraceTimeout
		}
		if reserveErr == nil {
			return lease, nil
		}
		releaseLease(lease)
		if errors.Is(reserveErr, accounts.ErrUnavailable) || tickDeadline {
			continue
		}
		return nil, reserveErr
	}
}

// High-resolution requests prefer paid accounts and wait through cooldown grace
// before falling back to another OpenAI account.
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
		func() (time.Duration, bool, error) {
			return s.accountPool.CooldownOnlyRemaining(pools, excluded, paid, time.Now(), s.cfg.ImageAccountLimit)
		},
		func(reserveCtx context.Context) (*accounts.Lease, error) {
			return s.accountPool.ReserveMatchingLimit(reserveCtx, pools, excluded, paid, s.cfg.ImageAccountLimit)
		},
		s.accountPool.Release,
	)
	if graceErr == nil && lease != nil {
		return lease, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if errors.Is(graceErr, accounts.ErrUnavailable) || errors.Is(graceErr, errPaidCooldownGraceTimeout) {
		return s.accountPool.ReserveMatchingLimit(ctx, pools, excluded, isOpenAIAccount, s.cfg.ImageAccountLimit)
	}
	return nil, graceErr
}
