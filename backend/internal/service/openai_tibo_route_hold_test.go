package service

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestTiboAccountProbeSwitchStopsAndResumes(t *testing.T) {
	tc := newTiboRouteCase(t, false, false, cookieWSHTTPResponse("True"))
	repo := mustTestValue[*tiboAccountRepo](t, tc.svc.accountRepo)
	state := tc.svc.openAITiboAccountState(tc.account.ID)
	now := time.Now()
	state.http = openAITiboRouteState{verdict: openAITiboHealthy, checkedAt: now, lastSampleAt: now, nextProbeAt: now.Add(-time.Second)}
	repo.setAccount(func(a *Account) { a.Extra[OpenAIAstraProbeEnabledExtraKey] = false })
	tc.svc.probeOpenAITiboRoutes(context.Background())
	tc.svc.openaiTiboProbeWG.Wait()
	require.Empty(t, tc.upstream.requests)
	require.True(t, state.http.parked)
	require.Equal(t, openAITiboHealthy, state.http.verdict)
	latest, err := repo.GetByID(context.Background(), tc.account.ID)
	require.NoError(t, err)
	require.Equal(t, "probe_disabled", openAITiboAccountSkipReason(latest, now))
	require.Equal(t, openAITiboHealthy, tc.svc.openAITiboRequestVerdicts(context.Background(), latest))
	tc.svc.openaiTiboProbeWG.Wait()
	require.Empty(t, tc.upstream.requests)
	require.NotEmpty(t, tc.svc.openAITiboRouteStatuses(latest, now), "history remains visible")
	require.True(t, latest.AllowsOpenAIOAuthModelPolicy("gpt-6-astra"), "switch does not disable model access")
	repo.setAccount(func(a *Account) { a.Extra[OpenAIAstraProbeEnabledExtraKey] = true })
	tc.svc.openaiTiboEnrolledAt.Store(0)
	tc.svc.probeOpenAITiboRoutes(context.Background())
	tc.svc.openaiTiboProbeWG.Wait()
	require.Len(t, tc.upstream.requests, 1)
	requireTiboProbe(t, tc.upstream.bodies[0])
}

func TestTiboExpiredDegradedCooldownHonorsSwitchAndRechecksOnce(t *testing.T) {
	tc := newTiboRouteCase(t, false, false, cookieWSHTTPResponse("False"))
	repo := mustTestValue[*tiboAccountRepo](t, tc.svc.accountRepo)
	now := time.Now().UTC()
	checked := now.Add(-9 * time.Hour)
	repo.setAccount(func(a *Account) {
		a.Extra[OpenAIAstraProbeEnabledExtraKey] = false
		a.Extra[OpenAIAstraProbeIntervalExtraKey] = 1440
		a.Extra[OpenAIAstraPolicyExtraKey] = map[string]any{
			"model": openAICodexTicketDefaultModel, "verdict": "degraded",
			"checked_at": checked, "flipped_at": checked, "degraded_cooldown_until": now.Add(-time.Minute),
		}
	})
	tick := func() {
		tc.svc.openaiTiboEnrolledAt.Store(0)
		tc.svc.probeOpenAITiboRoutes(context.Background())
		tc.svc.openaiTiboProbeWG.Wait()
	}
	tick()
	require.Empty(t, tc.upstream.requests)
	repo.setAccount(func(a *Account) { a.Extra[OpenAIAstraProbeEnabledExtraKey] = true })
	tick()
	tick()
	require.Len(t, tc.upstream.requests, 1)
	state := tc.svc.loadOpenAITiboAccountState(tc.account.ID)
	require.Equal(t, openAITiboDegraded, state.http.verdict)
	delay := state.http.nextDue().Sub(state.http.lastSampleAt)
	require.GreaterOrEqual(t, delay, 8*time.Hour)
	require.LessOrEqual(t, delay, 12*time.Hour)
}

func TestTiboQueuedProbeStopsOnHardEvidence(t *testing.T) {
	tc := newTiboRouteCase(t, false, false)
	sem := tc.svc.openAITiboProbeSem()
	for i := 0; i < cap(sem); i++ {
		sem <- struct{}{}
	}
	state := tc.svc.openAITiboAccountState(tc.account.ID)
	state.mu.Lock()
	done := tc.svc.startOpenAITiboProbeLocked(state, openAITiboRouteHTTP, tc.account, true, tc.svc.openAITiboRouteConfig(), time.Now())
	state.mu.Unlock()
	require.NotNil(t, done)
	tc.svc.forceOpenAITiboDegraded(tc.account, openAITiboRouteHTTP)
	<-sem
	tc.svc.openaiTiboProbeWG.Wait()
	require.Empty(t, tc.upstream.requests)
	require.Empty(t, state.http.probes)
	until := state.http.nextDue()
	require.Equal(t, state.http.degradedCooldownUntil, until)
	tc.svc.forceOpenAITiboDegraded(tc.account, openAITiboRouteHTTP)
	tc.svc.openaiTiboProbeWG.Wait()
	require.Empty(t, tc.upstream.requests)
	require.Equal(t, until, state.http.nextDue())
}

func TestTiboQueuedRequestProbeRechecksAccountSwitch(t *testing.T) {
	tc := newTiboRouteCase(t, false, false)
	repo := mustTestValue[*tiboAccountRepo](t, tc.svc.accountRepo)
	sem := tc.svc.openAITiboProbeSem()
	for i := 0; i < cap(sem); i++ {
		sem <- struct{}{}
	}
	state := tc.svc.openAITiboAccountState(tc.account.ID)
	state.mu.Lock()
	done := tc.svc.startOpenAITiboProbeLocked(state, openAITiboRouteHTTP, tc.account, true, tc.svc.openAITiboRouteConfig(), time.Now())
	state.mu.Unlock()
	require.NotNil(t, done)
	repo.setAccount(func(a *Account) { a.Extra[OpenAIAstraProbeEnabledExtraKey] = false })
	<-sem
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("queued probe did not finish")
	}
	tc.svc.openaiTiboProbeWG.Wait()
	for len(sem) > 0 {
		<-sem
	}
	require.Positive(t, repo.gets.Load())
	require.Empty(t, tc.upstream.requests, "a stale enabled snapshot must not send a probe after disable")
	require.Empty(t, state.http.recent)
	require.Empty(t, state.http.probes, "aborted probe refunds its budget")
}

// Regression (account 23156): a rate limit pushed the probe days out and
// lifting it never pulled the probe back. Holds are now re-synced from the
// database on every enrollment.
func TestTiboEnrollmentLiftsStaleHold(t *testing.T) {
	tc := newTiboRouteCase(t, false, false, cookieWSHTTPResponse("True"))
	now := time.Now()
	state := tc.svc.openAITiboAccountState(tc.account.ID)
	state.mu.Lock()
	state.http = openAITiboRouteState{
		verdict: openAITiboHealthy, checkedAt: now.Add(-20 * time.Hour), flippedAt: now.Add(-48 * time.Hour),
		lastSampleAt: now.Add(-20 * time.Hour), nextProbeAt: now.Add(-19 * time.Hour),
		holdUntil: now.Add(5 * 24 * time.Hour),
	}
	state.mu.Unlock()

	tc.svc.probeOpenAITiboRoutes(context.Background())
	tc.svc.openaiTiboProbeWG.Wait()
	require.Len(t, tc.upstream.requests, 1, "the lifted limit resumes probing on the next enrollment")
	requireTiboProbe(t, tc.upstream.bodies[0])
	state.mu.Lock()
	defer state.mu.Unlock()
	require.True(t, state.http.holdUntil.IsZero())
	require.WithinDuration(t, time.Now(), state.http.checkedAt, 5*time.Second)
}

func TestTiboEnrollmentHoldsRateLimitedAccountThenResumes(t *testing.T) {
	tc := newTiboRouteCase(t, false, false, cookieWSHTTPResponse("True"))
	repo := mustTestValue[*tiboAccountRepo](t, tc.svc.accountRepo)
	now := time.Now()
	reset := now.Add(time.Hour)
	repo.setAccount(func(a *Account) { a.RateLimitResetAt = &reset })
	state := tc.svc.openAITiboAccountState(tc.account.ID)
	state.mu.Lock()
	state.http = openAITiboRouteState{verdict: openAITiboHealthy, checkedAt: now.Add(-time.Minute), lastSampleAt: now.Add(-time.Minute), nextProbeAt: now.Add(-time.Second)}
	state.mu.Unlock()

	tc.svc.probeOpenAITiboRoutes(context.Background())
	tc.svc.openaiTiboProbeWG.Wait()
	require.Empty(t, tc.upstream.requests)
	status := tc.svc.openAITiboRouteStatuses(tc.account, time.Now())
	require.NotNil(t, status[0].HeldUntil)
	require.WithinDuration(t, reset, *status[0].HeldUntil, time.Second)
	require.WithinDuration(t, reset, *status[0].NextProbeAt, time.Second, "admin view shows the effective next probe")

	// The limit is cleared early (manual reset / recovery): next enrollment.
	repo.setAccount(func(a *Account) { a.RateLimitResetAt = nil })
	tc.svc.openaiTiboEnrolledAt.Store(0)
	tc.svc.probeOpenAITiboRoutes(context.Background())
	tc.svc.openaiTiboProbeWG.Wait()
	require.Len(t, tc.upstream.requests, 1)
}

// A request snapshot can be a stale scheduler copy; it must not set a hold.
func TestTiboRequestSnapshotDoesNotHold(t *testing.T) {
	tc := newTiboRouteCase(t, false, false)
	now := time.Now()
	next := now.Add(5 * time.Minute)
	state := tc.svc.openAITiboAccountState(tc.account.ID)
	state.mu.Lock()
	state.http = openAITiboRouteState{verdict: openAITiboHealthy, checkedAt: now, flippedAt: now, lastSampleAt: now, nextProbeAt: next}
	state.mu.Unlock()
	reset := now.Add(5 * 24 * time.Hour)
	snapshot := *tc.account
	snapshot.RateLimitResetAt = &reset

	require.Equal(t, openAITiboHealthy, tc.svc.openAITiboRequestVerdicts(context.Background(), &snapshot))
	state.mu.Lock()
	defer state.mu.Unlock()
	require.True(t, state.http.holdUntil.IsZero())
	require.Equal(t, next, state.http.nextProbeAt)
	require.Empty(t, tc.upstream.requests)
}

func TestTiboEnrollmentDropsUnlistedAccounts(t *testing.T) {
	tc := newTiboRouteCase(t, false, false)
	now := time.Now()
	gone := tc.svc.openAITiboAccountState(999)
	gone.mu.Lock()
	gone.http.nextProbeAt = now.Add(time.Hour)
	gone.mu.Unlock()
	busy := tc.svc.openAITiboAccountState(998)
	busy.mu.Lock()
	busy.http.inflight = true
	busy.mu.Unlock()
	listed := tc.svc.openAITiboAccountState(tc.account.ID)
	listed.mu.Lock()
	listed.http.nextProbeAt = now.Add(time.Hour)
	listed.mu.Unlock()

	tc.svc.enrollOpenAITiboAccounts(context.Background())
	require.Nil(t, tc.svc.loadOpenAITiboAccountState(999), "deleted/disabled accounts are dropped")
	require.NotNil(t, tc.svc.loadOpenAITiboAccountState(998), "a probe in flight is kept for the next pass")
	require.NotNil(t, tc.svc.loadOpenAITiboAccountState(tc.account.ID))
}

func TestTiboClientErrorBackoff(t *testing.T) {
	for _, tc := range []struct {
		name     string
		interval time.Duration
		minutes  []time.Duration
	}{
		{name: "default", minutes: []time.Duration{5, 10, 20, 40, 80, 120, 120}},
		{name: "custom ten minutes", interval: 10 * time.Minute, minutes: []time.Duration{10, 20, 40, 80, 120, 120}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := tiboTestSettings()
			if tc.interval > 0 {
				cfg.interval = tc.interval
			}
			now := time.Now()
			var r openAITiboRouteState
			step := func(status int) time.Duration {
				r.observe(openAITiboProbeSample{verdict: openAITiboUnknown, status: status}, now, cfg)
				r.scheduleNext(openAITiboRouteHTTP, now, cfg)
				return r.nextProbeAt.Sub(now)
			}
			for i, want := range tc.minutes {
				require.Equal(t, want*time.Minute, step(http.StatusBadRequest), "rejection %d", i+1)
			}
			require.Equal(t, len(tc.minutes), r.clientErrorStreak)
			require.Equal(t, cfg.interval, step(http.StatusTooManyRequests), "429 is transient: back to cadence")
			require.Equal(t, cfg.interval, step(http.StatusForbidden))
			require.Equal(t, 2*cfg.interval, step(http.StatusForbidden))
			require.Equal(t, cfg.interval, step(0), "network errors are transient")

			r.observe(tiboSample(openAITiboHealthy), now, cfg)
			r.scheduleNext(openAITiboRouteHTTP, now, cfg)
			require.Zero(t, r.clientErrorStreak)
			require.Equal(t, cfg.interval, r.nextProbeAt.Sub(now))
		})
	}
}

func TestTiboProbeRetryAfterIsCapped(t *testing.T) {
	cfg := tiboTestSettings()
	now := time.Now()
	var r openAITiboRouteState
	retryAt := now.Add(5 * 24 * time.Hour)
	r.observe(openAITiboProbeSample{verdict: openAITiboUnknown, status: http.StatusTooManyRequests, retryAt: &retryAt}, now, cfg)
	r.scheduleNext(openAITiboRouteHTTP, now, cfg)
	require.Equal(t, now.Add(openAITiboProbeRetryAfterCap), r.nextProbeAt)
}

func TestTiboUnknownSampleSkipsPersist(t *testing.T) {
	tc := newTiboRouteCase(t, false, false)
	repo := mustTestValue[*tiboAccountRepo](t, tc.svc.accountRepo)
	state := tc.svc.openAITiboAccountState(tc.account.ID)
	state.mu.Lock()
	state.http.recent = []openAITiboRecentSample{{Verdict: openAITiboHealthy, At: time.Now()}}
	state.http.persistedSampleAt = state.http.recent[0].At
	state.mu.Unlock()

	tc.svc.recordOpenAITiboSample(state, openAITiboRouteHTTP, tc.account, openAITiboProbeSample{verdict: openAITiboUnknown, status: http.StatusBadRequest})
	_, wrote := repo.updateFor(tc.account.ID)
	require.False(t, wrote, "unknown samples change nothing worth writing")
	tc.svc.recordOpenAITiboSample(state, openAITiboRouteHTTP, tc.account, tiboSample(openAITiboHealthy))
	_, wrote = repo.updateFor(tc.account.ID)
	require.True(t, wrote)
}

// After the degraded dwell, a disagreeing sample keeps confirm_spacing
// instead of re-probing on the next tick.
func TestTiboDwellEndKeepsConfirmSpacing(t *testing.T) {
	cfg := tiboTestSettings()
	t0 := time.Now()
	r := openAITiboRouteState{verdict: openAITiboDegraded, checkedAt: t0, flippedAt: t0}
	at := t0.Add(time.Minute)
	for _, v := range []openAITiboVerdict{openAITiboHealthy, openAITiboHealthy} {
		r.observe(tiboSample(v), at, cfg)
		r.scheduleNext(openAITiboRouteHTTP, at, cfg)
		at = r.nextProbeAt
	}
	require.True(t, r.dwellDeferred)
	require.Equal(t, t0.Add(cfg.minDegradedDwell), at, "waits for the dwell end")
	r.observe(tiboSample(openAITiboDegraded), at, cfg)
	r.scheduleNext(openAITiboRouteHTTP, at, cfg)
	require.Equal(t, at.Add(cfg.confirmSpacing), r.nextProbeAt)
}

func TestTiboProbeModelMatchIsCaseInsensitive(t *testing.T) {
	body := "data: " + string(cookieWSCompletion("GPT-6-Astra", "True")) + "\n\n"
	sample := openAITiboSampleFromObservation(http.StatusOK, observeOpenAITiboHTTPProbe([]byte(body)))
	require.Equal(t, openAITiboHealthy, sample.verdict)
}

func TestTiboAccountHold(t *testing.T) {
	now := time.Now()
	base := func() *Account {
		return &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true}
	}
	ctx := context.Background()
	require.Equal(t, openAITiboHold{}, openAITiboAccountHold(ctx, base(), now))

	paused := base()
	paused.Schedulable = false
	require.Equal(t, openAITiboHold{}, openAITiboAccountHold(ctx, paused, now))
	disabled := base()
	disabled.Status = StatusDisabled
	require.True(t, openAITiboAccountHold(ctx, disabled, now).parked)

	limited := base()
	rl, overload, past := now.Add(time.Hour), now.Add(2*time.Hour), now.Add(-time.Hour)
	limited.RateLimitResetAt, limited.OverloadUntil, limited.TempUnschedulableUntil = &rl, &overload, &past
	hold := openAITiboAccountHold(ctx, limited, now)
	require.False(t, hold.parked)
	require.Equal(t, overload, hold.until, "the latest active window")
}

func TestTiboManualProbeWhileAutomaticDisabled(t *testing.T) {
	for _, kind := range []string{AccountTypeOAuth, AccountTypeSetupToken, AccountTypeAPIKey} {
		t.Run(kind, func(t *testing.T) {
			tc := newTiboRouteCase(t, false, false, cookieWSHTTPResponse("True"))
			repo := mustTestValue[*tiboAccountRepo](t, tc.svc.accountRepo)
			repo.setAccount(func(a *Account) {
				a.Type = kind
				a.Extra[OpenAIAstraProbeEnabledExtraKey] = false
				a.Extra[OpenAIAstraProbeIntervalExtraKey] = 30
				a.Credentials["api_key"] = "test-only"
			})
			require.NoError(t, tc.svc.RunOpenAIAstraProbe(context.Background(), tc.account.ID))
			tc.svc.openaiTiboProbeWG.Wait()
			require.Len(t, tc.upstream.requests, 1)
			requireTiboProbe(t, tc.upstream.bodies[0])
			latest, err := repo.GetByID(context.Background(), tc.account.ID)
			require.NoError(t, err)
			require.False(t, latest.IsOpenAIAstraProbeEnabled())
			statuses := tc.svc.openAITiboRouteStatuses(latest, time.Now())
			require.Len(t, statuses, 1)
			require.NotNil(t, statuses[0].LastSampleAt)
			require.Equal(t, 30, statuses[0].ProbeIntervalMinutes)
			require.False(t, statuses[0].Probing)
			require.Len(t, statuses[0].RecentSamples, 1)
			tc.svc.openaiTiboEnrolledAt.Store(0)
			tc.svc.probeOpenAITiboRoutes(context.Background())
			tc.svc.openaiTiboProbeWG.Wait()
			require.Len(t, tc.upstream.requests, 1, "manual probe never enables periodic probes")
		})
	}
}

func TestTiboManualProbeSharesInflightAndSurvivesCallerCancellation(t *testing.T) {
	for _, manual := range []bool{false, true} {
		t.Run(map[bool]string{false: "automatic", true: "manual"}[manual], func(t *testing.T) {
			tc := newTiboRouteCase(t, false, false)
			safe := &tiboSafeUpstream{probeGate: make(chan struct{})}
			tc.svc.httpUpstream = safe
			release := sync.OnceFunc(func() { close(safe.probeGate) })
			defer func() {
				release()
				tc.svc.openaiTiboProbeWG.Wait()
			}()
			state := tc.svc.openAITiboAccountState(tc.account.ID)
			state.mu.Lock()
			done := tc.svc.startOpenAITiboProbeCtxLocked(context.Background(), state, openAITiboRouteHTTP, nil, true, tc.svc.openAITiboRouteConfig(), time.Now(), manual)
			state.mu.Unlock()
			require.NotNil(t, done)
			// The fake repository serves the row even after cancellation. Each
			// manual waiter must join the same probe and must not cancel it.
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			for range 2 {
				require.ErrorIs(t, tc.svc.RunOpenAIAstraProbe(ctx, tc.account.ID), context.Canceled)
			}
			state.mu.Lock()
			inflight, sharedDone, reservations := state.http.inflight, state.http.done, len(state.http.probes)
			state.mu.Unlock()
			require.True(t, inflight)
			require.Equal(t, done, (<-chan struct{})(sharedDone))
			require.Equal(t, 1, reservations, "all callers share the same budget reservation")
			release()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("shared probe did not finish")
			}
			safe.mu.Lock()
			probes := safe.probes
			safe.mu.Unlock()
			require.Equal(t, 1, probes)
		})
	}
}

func TestTiboManualProbeHonorsHoldsAndBudget(t *testing.T) {
	for _, mode := range []string{"disabled", "expired", "quota", "budget"} {
		t.Run(mode, func(t *testing.T) {
			tc := newTiboRouteCase(t, false, false)
			repo := mustTestValue[*tiboAccountRepo](t, tc.svc.accountRepo)
			repo.setAccount(func(a *Account) {
				switch mode {
				case "disabled":
					a.Status = StatusDisabled
				case "expired":
					at := time.Now().Add(-time.Hour)
					a.AutoPauseOnExpired = true
					a.ExpiresAt = &at
				case "quota":
					at := time.Now().Add(time.Hour)
					a.RateLimitResetAt = &at
				}
			})
			if mode == "budget" {
				state := tc.svc.openAITiboAccountState(tc.account.ID)
				state.mu.Lock()
				for i := 0; i < tc.svc.openAITiboRouteConfig().maxProbesPerHour; i++ {
					state.http.probes = append(state.http.probes, time.Now())
				}
				state.mu.Unlock()
			}
			require.Error(t, tc.svc.RunOpenAIAstraProbe(context.Background(), tc.account.ID))
			require.Empty(t, tc.upstream.requests)
		})
	}
}

func TestTiboAccountIntervalReschedulesWithoutErasingGuards(t *testing.T) {
	tc := newTiboRouteCase(t, false, false)
	now := time.Now()
	state := tc.svc.openAITiboAccountState(tc.account.ID)
	tc.account.Extra[OpenAIAstraProbeIntervalExtraKey] = float64(30)
	cfg := tc.svc.openAITiboConfigForAccount(tc.account)
	require.Equal(t, 30*time.Minute, cfg.interval)
	require.Zero(t, cfg.spread)
	state.http = openAITiboRouteState{interval: 10 * time.Minute, lastSampleAt: now, nextProbeAt: now.Add(10 * time.Minute)}
	tc.svc.configureOpenAITiboIntervalLocked(state, tc.account, cfg)
	require.Equal(t, now.Add(30*time.Minute), state.http.nextProbeAt)
	for _, guard := range []string{"confirmation", "backoff", "inflight", "degraded"} {
		state.http = openAITiboRouteState{interval: 10 * time.Minute, lastSampleAt: now, nextProbeAt: now.Add(time.Hour)}
		switch guard {
		case "confirmation":
			state.http.pending = []openAITiboVerdict{openAITiboDegraded}
		case "backoff":
			state.http.clientErrorStreak = 2
		case "inflight":
			state.http.inflight = true
		case "degraded":
			state.http.verdict = openAITiboDegraded
			state.http.degradedCooldownUntil = state.http.nextProbeAt
		}
		tc.svc.configureOpenAITiboIntervalLocked(state, tc.account, cfg)
		require.Equal(t, now.Add(time.Hour), state.http.nextProbeAt, guard)
	}
	state.http = openAITiboRouteState{}
	tc.svc.recordOpenAITiboSample(state, openAITiboRouteHTTP, tc.account, tiboSample(openAITiboHealthy))
	require.WithinDuration(t, state.http.lastSampleAt.Add(30*time.Minute), state.http.nextProbeAt, time.Second)
}
