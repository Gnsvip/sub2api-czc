//go:build unit

package middleware

import (
	"context"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestCodexLongSessionAutoBudgetHTTP(t *testing.T) {
	p := service.CodexLongSessionPolicy{Mode: "smart", StatsMiB: 10, SoftMiB: 11, HardMiB: 12, RecoveryMiB: 96, ForwardBudgetAuto: true}
	a := newCodexAdmission()
	var mib int64
	a.autoBudgetMiB = func() int64 { return mib }
	r := gin.New()
	r.Use(RequestBodyLimit(256<<20, httputil.NewBodyMemoryBudget(128<<20)))
	r.Use(func(c *gin.Context) {
		k := &service.APIKey{UserID: 5, ID: 3, Group: &service.Group{ID: 1, Platform: service.PlatformOpenAI}}
		if c.GetHeader("Other-Key") != "" {
			k.ID, k.Group.ID = 4, 2
		}
		if c.GetHeader("Other-User") != "" {
			k.UserID = 6
		}
		k.GroupID = &k.Group.ID
		a.http(c, k, p, true, false, "2", 256<<20)
	})
	var during func()
	next := func(c *gin.Context) {
		if f := during; f != nil {
			during = nil
			f()
		}
		c.Status(204)
	}
	r.POST("/responses", next)
	r.POST("/v1/responses", next)
	data := sessionBody(8<<20, false)
	send := func(path string, headers ...string) *httptest.ResponseRecorder {
		req := codexUpload(path, data)
		for _, h := range headers {
			req.Header.Set(h, "1")
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	get := func(key string) int64 { return service.CodexLongSessionMetrics()[key].(int64) }
	baseline, users := get("forward_inflight_bytes"), get("forward_user_busy")
	// Zero from automatic sampling is pressure, not a manually disabled budget.
	w := send("/responses")
	require.Equal(t, 503, w.Code)
	require.Equal(t, "1", w.Header().Get("Retry-After"))
	require.Contains(t, w.Body.String(), "responses_forward_busy")
	mib = 64
	during = func() {
		require.Equal(t, baseline+(32<<20), get("forward_inflight_bytes"))
		require.Equal(t, 503, send("/v1/responses", "Other-Key").Code)
		require.Equal(t, users+1, get("forward_user_busy"))
		require.Equal(t, 204, send("/v1/responses", "Other-Key", "Other-User").Code)
		mib = 0
		require.Equal(t, 503, send("/responses", "Other-User").Code)
		require.Equal(t, baseline+(32<<20), get("forward_inflight_bytes"))
	}
	require.Equal(t, 204, send("/responses").Code)
	require.Nil(t, during)
	mib = 32
	require.Equal(t, 204, send("/v1/responses").Code)
	require.Empty(t, a.forwardByUser)
	require.Equal(t, baseline, get("forward_inflight_bytes"))
}

func TestCodexLongSessionAutoBudgetConcurrent(t *testing.T) {
	a := newCodexAdmission()
	var wg sync.WaitGroup
	var admitted atomic.Int64
	for range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if ok, _ := a.reserveForward(1, 32<<20, 256<<20, true); ok {
				admitted.Add(1)
			}
		}()
	}
	wg.Wait()
	require.Equal(t, int64(4), admitted.Load())
	// Manual requests still count across policy changes, but are not
	// subject to the automatic per-user check.
	ok, _ := a.reserveForward(1, 32<<20, 256<<20, false)
	require.True(t, ok)
	ok, userBusy := a.reserveForward(1, 32<<20, 256<<20, true)
	require.False(t, ok)
	require.True(t, userBusy)
	ok, _ = a.reserveForward(2, 96<<20, 256<<20, true)
	require.True(t, ok)
	ok, _ = a.reserveForward(3, 32<<20, 256<<20, true)
	require.False(t, ok)
	a.releaseForward(2, 96<<20)
	for range 5 {
		a.releaseForward(1, 32<<20)
	}
	require.Empty(t, a.forwardByUser)
	require.Zero(t, a.forwardBytes)
}

func TestCodexForwardWaitHTTPReleaseAndCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := newCodexAdmission()
		p := service.CodexLongSessionPolicy{Mode: "smart", StatsMiB: 10, SoftMiB: 11, HardMiB: 12, RecoveryMiB: 96, ForwardBudgetMiB: 64}
		r := gin.New()
		r.Use(RequestBodyLimit(256<<20, httputil.NewBodyMemoryBudget(128<<20)))
		r.Use(func(c *gin.Context) {
			key := &service.APIKey{ID: 5, UserID: 7, Group: &service.Group{ID: 1, Platform: service.PlatformOpenAI}}
			key.GroupID = &key.Group.ID
			a.http(c, key, p, true, false, "2", 256<<20)
		})
		var calls atomic.Int32
		r.POST("/v1/responses", func(c *gin.Context) {
			calls.Add(1)
			c.Status(204)
		})
		data := sessionBody(8<<20, false)
		send := func(ctx context.Context) <-chan int {
			done := make(chan int, 1)
			go func() {
				w := httptest.NewRecorder()
				r.ServeHTTP(w, codexUpload("/v1/responses", data).WithContext(ctx))
				done <- w.Code
			}()
			synctest.Wait()
			return done
		}
		get := func(key string) int64 { return service.CodexLongSessionMetrics()[key].(int64) }
		depth, grants, canceled := get("forward_queue_depth"), get("forward_admitted_after_wait"), get("forward_wait_canceled")
		ok, _ := a.reserveForward(1, 64<<20, 64<<20, false)
		require.True(t, ok)
		ctx, cancel := context.WithCancel(t.Context())
		first := send(ctx)
		require.Equal(t, depth+1, get("forward_queue_depth"))
		cancel()
		require.Equal(t, 499, <-first)
		require.Equal(t, depth, get("forward_queue_depth"))
		require.Equal(t, canceled+1, get("forward_wait_canceled"))
		require.Zero(t, calls.Load())

		next := send(t.Context())
		require.Equal(t, depth+1, get("forward_queue_depth"))
		require.Zero(t, calls.Load())
		a.releaseForward(1, 64<<20)
		require.Equal(t, 204, <-next)
		require.Equal(t, int32(1), calls.Load())
		require.Equal(t, grants+1, get("forward_admitted_after_wait"))
		require.Equal(t, depth, get("forward_queue_depth"))
		require.Zero(t, a.forwardBytes)
		require.Zero(t, a.forwardQueue.bytes)
	})
}

func TestCodexForwardWaitBoundsAndResampling(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := newCodexAdmission()
		var budget atomic.Int64
		budget.Store(256)
		a.autoBudgetMiB = budget.Load
		ctx := t.Context()
		const charge = 32 << 20
		ok, _ := a.reserveForward(1, 256<<20, 256<<20, true)
		require.True(t, ok)
		get := func(key string) int64 { return service.CodexLongSessionMetrics()[key].(int64) }
		full, timedOut := get("forward_queue_full"), get("forward_wait_timeout")
		results := make(chan codexForwardDecision, 4)
		for u := int64(2); u <= 5; u++ {
			go func() { results <- a.admitForward(ctx, u, charge, 256<<20, true, 8<<20) }()
		}
		synctest.Wait()
		require.Len(t, a.forwardQueue.users, 4)
		require.Equal(t, "queue_full", a.admitForward(ctx, 6, charge, 256<<20, true, 8<<20).reason)
		require.Equal(t, "queue_full", a.admitForward(ctx, 2, charge, 256<<20, true, 8<<20).reason)
		require.Equal(t, full+2, get("forward_queue_full"))
		require.Equal(t, "no_wait", a.admitForward(ctx, 6, charge, 0, true, 8<<20).reason)
		require.Equal(t, "no_wait", a.admitForward(ctx, 6, charge, 256<<20, true, 0).reason)
		// A release wakes the waiters, but a reduced live allowance must
		// override the original snapshot. No additional stream can start.
		budget.Store(0)
		a.releaseForward(1, 256<<20)
		synctest.Wait()
		require.Zero(t, a.forwardBytes)
		for range 4 {
			require.Equal(t, "timeout", (<-results).reason)
		}
		require.Equal(t, timedOut+4, get("forward_wait_timeout"))
		require.Empty(t, a.forwardQueue.users)
		require.Zero(t, a.forwardQueue.bytes)

		// A sampling refresh can also free a per-user share without a release.
		budget.Store(64)
		ok, _ = a.reserveForward(9, charge, 64<<20, true)
		require.True(t, ok)
		go func() { results <- a.admitForward(ctx, 9, charge, 64<<20, true, 8<<20) }()
		synctest.Wait()
		require.Contains(t, a.forwardQueue.users, int64(9))
		budget.Store(128)
		time.Sleep(time.Second)
		require.True(t, (<-results).admitted)
		require.Equal(t, int64(2*charge), a.forwardBytes)
		a.releaseForward(9, charge)
		a.releaseForward(9, charge)
	})
}

func TestCodexForwardWaitUsersAndSlots(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := newCodexAdmission()
		const budget = 1024 << 20
		ok, _ := a.reserveForward(1, budget, budget, false)
		require.True(t, ok)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		enroll := func(user int64) codexForwardDecision {
			return a.admitForward(ctx, user, 32<<20, budget, false, 8<<20)
		}
		results := make(chan codexForwardDecision, 8)
		go func() { results <- enroll(2) }()
		synctest.Wait()
		// More than enough bytes and slots, but one wait per user.
		require.Equal(t, "queue_full", enroll(2).reason)
		for id := int64(3); id <= 9; id++ {
			go func() { results <- enroll(id) }()
		}
		synctest.Wait()
		require.Len(t, a.forwardQueue.users, 8)
		require.Equal(t, int64(64<<20), a.forwardQueue.bytes)
		require.Equal(t, "queue_full", enroll(10).reason)
		cancel()
		for range 8 {
			require.True(t, (<-results).canceled)
		}
		require.Empty(t, a.forwardQueue.users)
		require.Zero(t, a.forwardQueue.bytes)
		a.releaseForward(1, budget)
	})
}
