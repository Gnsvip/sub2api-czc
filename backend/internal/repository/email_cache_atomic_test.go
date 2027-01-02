package repository

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func newMiniredisEmailCache(t *testing.T) (service.EmailCache, *miniredis.Miniredis, *redis.Client) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	return NewEmailCache(rdb), mr, rdb
}

func TestEmailCache_ReserveAndPublishOnceAcrossInstances(t *testing.T) {
	cache, mr, _ := newMiniredisEmailCache(t)
	second := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = second.Close() })
	workers := []service.VerificationDeliveryCache{
		cache.(service.VerificationDeliveryCache), NewEmailCache(second).(service.VerificationDeliveryCache),
	}
	ctx := context.Background()
	const email = "user@example.com"
	const ttl = 15 * time.Minute
	type result struct {
		owner string
		wait  time.Duration
		err   error
	}
	done := make(chan result, 2)
	start := make(chan struct{})
	for i, worker := range workers {
		go func() {
			<-start
			owner := []string{"first", "second"}[i]
			address := []string{email, strings.ToUpper(email)}[i]
			wait, err := worker.ReserveVerificationDelivery(ctx, address, owner, ttl, time.Minute)
			done <- result{owner, wait, err}
		}()
	}
	close(start)
	winner, other := <-done, <-done
	require.NoError(t, winner.err)
	require.NoError(t, other.err)
	if winner.wait != 0 {
		winner, other = other, winner
	}
	require.Zero(t, winner.wait)
	require.Equal(t, time.Minute, other.wait)
	require.False(t, mr.Exists(verifyCodeKey(email)))

	mr.FastForward(8 * time.Second)
	data := &service.VerificationCodeData{Code: "123456"}
	require.NoError(t, workers[0].FinishVerificationDelivery(ctx, email, winner.owner, data, ttl, time.Minute))
	require.Equal(t, ttl, mr.TTL(verifyCodeKey(email)))
	svc := service.NewEmailService(nil, cache)
	require.ErrorIs(t, svc.VerifyCode(ctx, email, "000000"), service.ErrInvalidVerifyCode)
	require.NoError(t, workers[0].FinishVerificationDelivery(ctx, email, winner.owner, data, ttl, time.Minute))
	active, err := cache.GetVerificationCode(ctx, email)
	require.NoError(t, err)
	require.Equal(t, 1, active.Attempts)
	require.NoError(t, svc.VerifyCode(ctx, email, data.Code))
	require.ErrorIs(t, svc.VerifyCode(ctx, email, data.Code), service.ErrInvalidVerifyCode)

	// Consuming the code must not remove the cooldown. Round up fractional seconds.
	mr.FastForward(12500 * time.Millisecond)
	err = svc.SendVerifyCode(ctx, strings.ToUpper(email), "test")
	require.ErrorIs(t, err, service.ErrVerifyCodeTooFrequent)
	require.Equal(t, "48", infraerrors.FromError(err).Metadata["retry_after"])
}

func TestEmailCache_FailedDeliveryPreservesCodeAndAttempts(t *testing.T) {
	cache, mr, _ := newMiniredisEmailCache(t)
	delivery := cache.(service.VerificationDeliveryCache)
	ctx := context.Background()
	const email = "user@example.com"
	const ttl = 15 * time.Minute
	previous := &service.VerificationCodeData{Code: "123456", Attempts: 3}
	require.NoError(t, cache.SetVerificationCode(ctx, email, previous, ttl))
	wait, err := delivery.ReserveVerificationDelivery(ctx, email, "old", ttl, time.Minute)
	require.NoError(t, err)
	require.Equal(t, time.Minute, wait)
	mr.FastForward(time.Minute)
	wait, err = delivery.ReserveVerificationDelivery(ctx, email, "old", ttl, time.Minute)
	require.NoError(t, err)
	require.Zero(t, wait)
	svc := service.NewEmailService(nil, cache)
	require.ErrorIs(t, svc.VerifyCode(ctx, email, "000000"), service.ErrInvalidVerifyCode)
	require.NoError(t, delivery.FinishVerificationDelivery(ctx, email, "old", nil, ttl, time.Minute))
	remaining, err := cache.GetVerificationCode(ctx, email)
	require.NoError(t, err)
	require.Equal(t, previous.Code, remaining.Code)
	require.Equal(t, 4, remaining.Attempts)
	require.Equal(t, 14*time.Minute, mr.TTL(verifyCodeKey(email)))
	require.ErrorIs(t, svc.VerifyCode(ctx, email, "000000"), service.ErrVerifyCodeMaxAttempts)
	require.ErrorIs(t, svc.VerifyCode(ctx, email, previous.Code), service.ErrVerifyCodeMaxAttempts)

	wait, err = delivery.ReserveVerificationDelivery(ctx, email, "late", ttl, time.Minute)
	require.NoError(t, err)
	require.Zero(t, wait)
	mr.FastForward(time.Minute)
	wait, err = delivery.ReserveVerificationDelivery(ctx, email, "next", ttl, time.Minute)
	require.NoError(t, err)
	require.Zero(t, wait)
	require.Error(t, delivery.FinishVerificationDelivery(ctx, email, "late", nil, ttl, time.Minute))
	require.Error(t, delivery.FinishVerificationDelivery(ctx, email, "late", previous, ttl, time.Minute))
	updated := &service.VerificationCodeData{Code: "654321"}
	require.NoError(t, delivery.FinishVerificationDelivery(ctx, email, "next", updated, ttl, time.Minute))
	require.NoError(t, svc.VerifyCode(ctx, email, updated.Code))
}

func TestEmailCache_VerificationRedisFailures(t *testing.T) {
	cache, mr, client := newMiniredisEmailCache(t)
	ctx := context.Background()
	svc := service.NewEmailService(nil, cache)
	const email = "user@example.com"
	const code = "123456"
	require.ErrorIs(t, svc.VerifyCode(ctx, email, code), service.ErrInvalidVerifyCode)
	require.NoError(t, cache.SetVerificationCode(ctx, email, &service.VerificationCodeData{Code: code}, 15*time.Minute))
	require.NoError(t, mr.Set(verifyCodeKey(email)+attemptsKeySuffix, "invalid"))
	require.ErrorIs(t, svc.VerifyCode(ctx, email, code), service.ErrServiceUnavailable)
	require.True(t, mr.Exists(verifyCodeKey(email)))
	require.NoError(t, client.Close())
	require.ErrorIs(t, svc.VerifyCode(ctx, email, code), service.ErrServiceUnavailable)
	require.ErrorIs(t, svc.SendVerifyCode(ctx, email, "test"), service.ErrServiceUnavailable)
}

func TestEmailCache_ConcurrentValidCodeConsumedOnce(t *testing.T) {
	cache, _, _ := newMiniredisEmailCache(t)
	ctx := context.Background()
	svc := service.NewEmailService(nil, cache)
	const email = "user@example.com"
	const code = "123456"
	require.NoError(t, cache.SetVerificationCode(ctx, email, &service.VerificationCodeData{Code: code}, 15*time.Minute))
	const workers = 16
	results := make(chan error, workers)
	for range workers {
		go func() { results <- svc.VerifyCode(ctx, email, code) }()
	}
	successes := 0
	for range workers {
		if err := <-results; err == nil {
			successes++
		} else {
			require.ErrorIs(t, err, service.ErrInvalidVerifyCode)
		}
	}
	require.Equal(t, 1, successes)
}

func TestEmailCache_ConcurrentWrongCodesCannotExceedAttemptCap(t *testing.T) {
	cache, _, _ := newMiniredisEmailCache(t)
	ctx := context.Background()
	email := "user@example.com"

	svc := service.NewEmailService(nil, cache)
	require.NoError(t, cache.SetVerificationCode(ctx, email, &service.VerificationCodeData{
		Code:      "123456",
		CreatedAt: time.Now(),
		ExpiresAt: time.Now().Add(15 * time.Minute),
	}, 15*time.Minute))

	const workers = 50
	var invalid, maxed atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := svc.VerifyCode(ctx, email, "000000")
			switch {
			case errors.Is(err, service.ErrInvalidVerifyCode):
				invalid.Add(1)
			case errors.Is(err, service.ErrVerifyCodeMaxAttempts):
				maxed.Add(1)
			default:
				t.Errorf("unexpected result: %v", err)
			}
		}()
	}
	wg.Wait()

	// Only attempts 1..4 may return "invalid"; every other guess is rejected by the cap.
	require.LessOrEqual(t, int(invalid.Load()), 4)
	require.Equal(t, workers, int(invalid.Load()+maxed.Load()))

	// Even the correct code is now rejected.
	require.ErrorIs(t, svc.VerifyCode(ctx, email, "123456"), service.ErrVerifyCodeMaxAttempts)

	data, err := cache.GetVerificationCode(ctx, email)
	require.NoError(t, err)
	require.GreaterOrEqual(t, data.Attempts, 5)
}

func TestEmailCache_AttemptsResetOnNewCodeAndTTLFollowsCode(t *testing.T) {
	cache, mr, _ := newMiniredisEmailCache(t)
	ctx := context.Background()
	email := "User@Example.com"

	require.NoError(t, cache.SetVerificationCode(ctx, email, &service.VerificationCodeData{Code: "1"}, time.Minute))
	n, err := cache.IncrVerificationCodeAttempts(ctx, email)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Greater(t, mr.TTL(verifyCodeKey(email)+attemptsKeySuffix), time.Duration(0))

	require.NoError(t, cache.SetVerificationCode(ctx, email, &service.VerificationCodeData{Code: "2"}, time.Minute))
	data, err := cache.GetVerificationCode(ctx, email)
	require.NoError(t, err)
	require.Equal(t, 0, data.Attempts)

	require.NoError(t, cache.DeleteVerificationCode(ctx, email))
	_, err = cache.IncrVerificationCodeAttempts(ctx, email)
	require.Error(t, err)
	require.False(t, mr.Exists(verifyCodeKey(email)+attemptsKeySuffix))
}

func TestEmailCache_PasswordResetTokenHashedAndSingleUse(t *testing.T) {
	cache, mr, _ := newMiniredisEmailCache(t)
	ctx := context.Background()
	email := "reset@example.com"

	svc := service.NewEmailService(nil, cache)

	// Seed the token the same way SendPasswordResetEmail does (hash only).
	token, err := svc.GeneratePasswordResetToken()
	require.NoError(t, err)
	sum := sha256.Sum256([]byte(token))
	require.NoError(t, cache.SetPasswordResetToken(ctx, email, &service.PasswordResetTokenData{
		Token: hex.EncodeToString(sum[:]), CreatedAt: time.Now(),
	}, 30*time.Minute))

	raw, err := mr.Get(passwordResetKey(email))
	require.NoError(t, err)
	require.False(t, strings.Contains(raw, token), "plaintext token must not be stored")

	require.NoError(t, svc.VerifyPasswordResetToken(ctx, email, token))
	require.ErrorIs(t, svc.ConsumePasswordResetToken(ctx, email, "wrong"), service.ErrInvalidResetToken)

	const workers = 30
	var ok atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if svc.ConsumePasswordResetToken(ctx, email, token) == nil {
				ok.Add(1)
			}
		}()
	}
	wg.Wait()
	require.Equal(t, int32(1), ok.Load())
	require.False(t, mr.Exists(passwordResetKey(email)))
}

func TestEmailCache_ConsumePasswordResetTokenMismatchKeepsToken(t *testing.T) {
	cache, mr, _ := newMiniredisEmailCache(t)
	ctx := context.Background()
	email := "keep@example.com"
	require.NoError(t, cache.SetPasswordResetToken(ctx, email, &service.PasswordResetTokenData{Token: "abc"}, time.Minute))

	ok, err := cache.ConsumePasswordResetToken(ctx, email, "xyz")
	require.NoError(t, err)
	require.False(t, ok)
	require.True(t, mr.Exists(passwordResetKey(email)))

	ok, err = cache.ConsumePasswordResetToken(ctx, email, "abc")
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = cache.ConsumePasswordResetToken(ctx, email, "abc")
	require.NoError(t, err)
	require.False(t, ok)
}
