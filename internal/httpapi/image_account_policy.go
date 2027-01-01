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
) (*accounts.Lease, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	graceCtx, cancel := context.WithTimeout(ctx, graceMax)
	defer cancel()

	classifyReserveError := func(reserveErr error, retryUnavailable bool) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if graceCtx.Err() != nil {
			return errPaidCooldownGraceTimeout
		}
		if !errors.Is(reserveErr, accounts.ErrUnavailable) {
			return reserveErr
		}
		if !retryUnavailable {
			return accounts.ErrUnavailable
		}
		return nil
	}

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
			lease, err := reservePaid(graceCtx)
			if err == nil {
				return lease, nil
			}
			return nil, classifyReserveError(err, false)
		}

		waitFor := remaining + highResolutionPaidCooldownWakePadding
		if deadline, ok := graceCtx.Deadline(); ok && !time.Now().Add(waitFor).Before(deadline) {
			<-graceCtx.Done()
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return nil, errPaidCooldownGraceTimeout
		}

		timer := time.NewTimer(waitFor)
		select {
		case <-timer.C:
		case <-graceCtx.Done():
		}
		timer.Stop()

		lease, err := reservePaid(graceCtx)
		if err == nil {
			return lease, nil
		}
		if classifiedErr := classifyReserveError(err, true); classifiedErr != nil {
			return nil, classifiedErr
		}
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
			return s.accountPool.CooldownOnlyRemaining(pools, excluded, paid, time.Now())
		},
		func(reserveCtx context.Context) (*accounts.Lease, error) {
			return s.accountPool.ReserveMatchingLimit(reserveCtx, pools, excluded, paid, s.cfg.ImageAccountLimit)
		},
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
