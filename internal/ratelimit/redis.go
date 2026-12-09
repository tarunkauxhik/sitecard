package ratelimit

import (
	"context"
	"errors"
	"time"

	"github.com/redis/go-redis/v9"
)

// Check every quota before incrementing any so rejected requests cannot spend
// the global quota. A window expires relative to its first admitted request.
var takeQuota = redis.NewScript(`
local retry = 0
for i, key in ipairs(KEYS) do
  local count = tonumber(redis.call('GET', key)) or 0
  if count >= tonumber(ARGV[2*i - 1]) then
    retry = math.max(retry, 1, redis.call('PTTL', key))
  end
end
if retry > 0 then return retry end
for i, key in ipairs(KEYS) do
  if redis.call('INCR', key) == 1 then
    redis.call('PEXPIRE', key, ARGV[2*i])
  end
end
return 0
`)

// The expiration identifies the quota window so an old reservation cannot
// refund a slot in a newer one.
var reserveBrowserQuota = redis.NewScript(`
local count = tonumber(redis.call('GET', KEYS[1]))
if count and count >= tonumber(ARGV[1]) then return 0 end
redis.call('INCR', KEYS[1])
if not count then redis.call('PEXPIRE', KEYS[1], ARGV[2]) end
return redis.call('PEXPIRETIME', KEYS[1])
`)

var refundBrowserQuota = redis.NewScript(`
if redis.call('PEXPIRETIME', KEYS[1]) == tonumber(ARGV[1])
  and tonumber(redis.call('GET', KEYS[1])) > 0 then
  redis.call('DECR', KEYS[1])
end
return 0
`)

type redisStore struct {
	client *redis.Client
	prefix string
}

func newRedisStore(url string) (*redisStore, error) {
	opts, err := redis.ParseURL(url)
	if err != nil {
		// Parser errors can contain the URL and its password.
		return nil, errors.New("invalid REDIS_URL configuration")
	}
	opts.ContextTimeoutEnabled = true
	opts.DialTimeout = redisTimeout
	opts.ReadTimeout = redisTimeout
	opts.WriteTimeout = redisTimeout
	opts.PoolTimeout = redisTimeout
	opts.DialerRetries = 1
	opts.MaxRetries = -1
	opts.Protocol = 2
	opts.DisableIdentity = true
	return &redisStore{client: redis.NewClient(opts), prefix: "sitecard:ratelimit:"}, nil
}

func (s *redisStore) take(ctx context.Context, buckets []bucket) (time.Duration, error) {
	keys := make([]string, 0, len(buckets))
	args := make([]any, 0, 2*len(buckets))
	for _, b := range buckets {
		keys = append(keys, s.prefix+b.key)
		args = append(args, b.limit, b.window.Milliseconds())
	}
	retry, err := takeQuota.Run(ctx, s.client, keys, args...).Int64()
	return time.Duration(retry) * time.Millisecond, err
}
