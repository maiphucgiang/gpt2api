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

	graceCtx, cancel := context.WithTimeout(ctx, highResolutionPaidCooldownGrace)
	defer cancel()
	// 付费号只因短暂失败冷却不可用时，最多宽限一段时间，冷却恢复后优先使用付费号。
	// 宽限到期继续原有 Free 兜底；父请求取消或超时则直接返回请求错误。
	for {
		remaining, ok := s.accountPool.CooldownOnlyRemaining(pools, excluded, paid, time.Now())
		if !ok {
			break
		}

		waitFor := remaining + highResolutionPaidCooldownWakePadding
		if deadline, ok := graceCtx.Deadline(); ok {
			if graceRemaining := time.Until(deadline); waitFor > graceRemaining {
				waitFor = graceRemaining
			}
		}
		timer := time.NewTimer(waitFor)
		select {
		case <-timer.C:
		case <-graceCtx.Done():
			timer.Stop()
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := graceCtx.Err(); err != nil {
			break
		}

		lease, err := s.accountPool.ReserveMatchingLimit(graceCtx, pools, excluded, paid, s.cfg.ImageAccountLimit)
		if err == nil {
			return lease, nil
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := graceCtx.Err(); err != nil {
			break
		}
		if !errors.Is(err, accounts.ErrUnavailable) {
			return nil, err
		}
	}
	return s.accountPool.ReserveMatchingLimit(ctx, pools, excluded, isOpenAIAccount, s.cfg.ImageAccountLimit)
}
