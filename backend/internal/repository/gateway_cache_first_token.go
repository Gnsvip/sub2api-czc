package repository

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// Keep the original sticky key unchanged. The opaque scope additionally
// isolates the cooldown by user and API key, across models and reasoning
// levels. Hashing the whole original key as the Redis tag places both keys
// in the same slot. Never fall back to independent reads and writes.
func (c *gatewayCache) firstTokenHandoffKeys(groupID int64, sessionHash, scope, lease string) ([]string, error) {
	if c == nil || c.rdb == nil {
		return nil, errors.New("gateway cache unavailable")
	}
	if !strings.HasPrefix(sessionHash, "openai:") || len(sessionHash) <= len("openai:") ||
		strings.ContainsAny(sessionHash, "{}") || scope == "" || lease == "" {
		return nil, errors.New("invalid first token handoff")
	}
	primary := buildSessionKey(groupID, sessionHash)
	return []string{primary, "first_token_handoff:{" + primary + "}:" + scope}, nil
}

// Only the current owner can be bypassed. In particular, a missing sticky
// key must not be re-created by a request holding stale timeout history.
var acquireFirstTokenHandoffScript = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] or redis.call('EXISTS', KEYS[2]) == 1 then
  return 0
end
redis.call('SET', KEYS[2], ARGV[2], 'PX', ARGV[3])
return 1
`)

func (c *gatewayCache) AcquireFirstTokenHandoff(ctx context.Context, groupID int64, sessionHash, scope, lease string, expected int64, ttl time.Duration) (bool, error) {
	keys, err := c.firstTokenHandoffKeys(groupID, sessionHash, scope, lease)
	if err != nil {
		return false, err
	}
	if expected <= 0 || ttl.Milliseconds() <= 0 {
		return false, errors.New("invalid first token handoff lease")
	}
	n, err := acquireFirstTokenHandoffScript.Run(ctx, c.rdb, keys,
		strconv.FormatInt(expected, 10), "lease:"+lease, ttl.Milliseconds()).Int()
	return n == 1, err
}

// A lease is unique to one attempted move. A late completion must not
// replace a newer binding, start a second cooldown or claim a new lease.
var commitFirstTokenHandoffScript = redis.NewScript(`
if redis.call('GET', KEYS[2]) ~= ARGV[1] or redis.call('GET', KEYS[1]) ~= ARGV[2] then
  return 0
end
redis.call('SET', KEYS[1], ARGV[3], 'PX', ARGV[4])
redis.call('SET', KEYS[2], 'cooldown', 'PX', ARGV[5])
return 1
`)

func (c *gatewayCache) CommitFirstTokenHandoff(ctx context.Context, groupID int64, sessionHash, scope, lease string, expected, next int64, ttl, cooldown time.Duration) (bool, error) {
	keys, err := c.firstTokenHandoffKeys(groupID, sessionHash, scope, lease)
	if err != nil {
		return false, err
	}
	if expected <= 0 || next <= 0 || expected == next || ttl.Milliseconds() <= 0 || cooldown.Milliseconds() <= 0 {
		return false, errors.New("invalid first token handoff commit")
	}
	n, err := commitFirstTokenHandoffScript.Run(ctx, c.rdb, keys,
		"lease:"+lease, strconv.FormatInt(expected, 10), strconv.FormatInt(next, 10),
		ttl.Milliseconds(), cooldown.Milliseconds()).Int()
	return n == 1, err
}

func (c *gatewayCache) ReleaseFirstTokenHandoff(ctx context.Context, groupID int64, sessionHash, scope, lease string) error {
	keys, err := c.firstTokenHandoffKeys(groupID, sessionHash, scope, lease)
	if err != nil {
		return err
	}
	// The existing owner-checked delete cannot remove a cooldown or a new lease.
	return compareAndDeleteOpenAIResponsesSessionWindowScript.Run(ctx, c.rdb, keys[1:], "lease:"+lease).Err()
}
