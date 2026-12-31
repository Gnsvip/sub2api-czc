//go:build unit

package middleware

import (
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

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
