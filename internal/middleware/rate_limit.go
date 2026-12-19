package middleware

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/EbadiDev/anahix-server/pkg/result"
	"github.com/EbadiDev/anahix-server/pkg/xerr"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

var rateLimitScript = redis.NewScript(`
local current = redis.call("INCR", KEYS[1])
if current == 1 then
  redis.call("EXPIRE", KEYS[1], ARGV[1])
end
return current
`)

var (
	rateRedisMu sync.RWMutex
	rateRedis   *redis.Client
)

// ConfigureRateLimiter optionally enables distributed fixed-window rate
// limiting backed by Redis for multi-instance deployments.
func ConfigureRateLimiter(client *redis.Client) {
	rateRedisMu.Lock()
	rateRedis = client
	rateRedisMu.Unlock()
}

func getRateRedis() *redis.Client {
	rateRedisMu.RLock()
	r := rateRedis
	rateRedisMu.RUnlock()
	return r
}

func redisRateLimitAllow(c *gin.Context, route, ip string, limit int, window time.Duration) (allowed bool, retryAfter int, used bool) {
	r := getRateRedis()
	if r == nil {
		return false, 0, false
	}
	windowSecs := int64(window.Seconds())
	if windowSecs <= 0 {
		windowSecs = 60
	}
	now := time.Now()
	bucket := now.Unix() / windowSecs
	key := fmt.Sprintf("rl:%s:%s:%d", route, ip, bucket)
	ctx, cancel := context.WithTimeout(c.Request.Context(), 400*time.Millisecond)
	defer cancel()
	count, err := rateLimitScript.Run(ctx, r, []string{key}, int((window + 5*time.Second).Seconds())).Int64()
	if err != nil {
		return false, 0, false
	}
	remainingBucketSecs := int((bucket+1)*windowSecs - now.Unix())
	if remainingBucketSecs < 1 {
		remainingBucketSecs = 1
	}
	return count <= int64(limit), remainingBucketSecs, true
}

type rateBucket struct {
	windowStart time.Time
	count       int
}

// RateLimitByIP applies a fixed-window per-IP/per-route limiter. Suitable for
// single-instance deployments; use Redis for multi-instance production.
func RateLimitByIP(limit int, window time.Duration) gin.HandlerFunc {
	var mu sync.Mutex
	buckets := make(map[string]*rateBucket)

	cleanup := func(now time.Time) {
		if len(buckets) < 5000 {
			return
		}
		for key, b := range buckets {
			if now.Sub(b.windowStart) > window*2 {
				delete(buckets, key)
			}
		}
	}

	return func(c *gin.Context) {
		if limit <= 0 {
			c.Next()
			return
		}
		route := c.FullPath()
		if route == "" {
			route = c.Request.URL.Path
		}
		ip := c.ClientIP()
		if allowed, retryAfter, used := redisRateLimitAllow(c, route, ip, limit, window); used {
			if !allowed {
				c.Header("Retry-After", strconv.Itoa(retryAfter))
				c.AbortWithStatusJSON(http.StatusTooManyRequests, result.Error(xerr.TooManyRequests, "تعداد درخواست‌های شما بیش از حد مجاز است؛ لطفاً کمی بعد تلاش کنید"))
				return
			}
			c.Next()
			return
		}

		key := ip + "|" + route
		now := time.Now()

		mu.Lock()
		cleanup(now)
		b, ok := buckets[key]
		if !ok || now.Sub(b.windowStart) >= window {
			b = &rateBucket{windowStart: now, count: 0}
			buckets[key] = b
		}
		b.count++
		allowed := b.count <= limit
		retryAfter := int(b.windowStart.Add(window).Sub(now).Seconds())
		mu.Unlock()

		if !allowed {
			if retryAfter < 1 {
				retryAfter = 1
			}
			c.Header("Retry-After", strconv.Itoa(retryAfter))
			c.AbortWithStatusJSON(http.StatusTooManyRequests, result.Error(xerr.TooManyRequests, "تعداد درخواست‌های شما بیش از حد مجاز است؛ لطفاً کمی بعد تلاش کنید"))
			return
		}
		c.Next()
	}
}
