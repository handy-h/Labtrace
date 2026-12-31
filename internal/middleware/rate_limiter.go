package middleware

import (
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

type ipRateTracker struct {
	count       int
	windowStart time.Time
}

// maxRateTrackers bounds the tracker map so spoofed source addresses
// cannot grow it without limit.
const maxRateTrackers = 10000

// RateLimiter 返回基于客户端 IP 的速率限制中间件（固定窗口，
// 窗口边界处最多可突发 2 倍配额——本机个人应用可接受）。
// 通过环境变量 RATE_LIMIT_RPM 配置每分钟请求数（默认 100）。
// 通过环境变量 RATE_LIMIT_ENABLED=false 禁用，默认启用。
//
// 客户端 IP 取 TCP 连接的 RemoteAddr，不采信 X-Forwarded-For：
// 本服务不部署在可信反向代理之后，采信该头可被任意伪造绕过限流。
func RateLimiter() gin.HandlerFunc {
	if os.Getenv("RATE_LIMIT_ENABLED") == "false" {
		log.Printf("[rate-limit] 警告: RATE_LIMIT_ENABLED=false，限流已禁用")
		return func(c *gin.Context) { c.Next() }
	}

	rpm := 100
	if v := os.Getenv("RATE_LIMIT_RPM"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			rpm = n
		} else {
			log.Printf("[rate-limit] RATE_LIMIT_RPM=%q 无效，使用默认值 %d", v, rpm)
		}
	}

	var mu sync.Mutex
	trackers := make(map[string]*ipRateTracker)

	cleanup := func(now time.Time) {
		cutoff := now.Add(-2 * time.Minute)
		for ip, t := range trackers {
			if t.windowStart.Before(cutoff) {
				delete(trackers, ip)
			}
		}
	}

	// 定时清理过期记录
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for now := range ticker.C {
			mu.Lock()
			cleanup(now)
			mu.Unlock()
		}
	}()

	return func(c *gin.Context) {
		ip := remoteIP(c.Request.RemoteAddr)

		mu.Lock()
		now := time.Now()
		t, ok := trackers[ip]
		if !ok {
			if len(trackers) >= maxRateTrackers {
				cleanup(now)
			}
			if len(trackers) >= maxRateTrackers {
				// 表已满且无可清理项：对新来源直接限流，保护内存。
				mu.Unlock()
				c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
					"code":    1,
					"message": "请求过于频繁，请稍后再试",
				})
				return
			}
			t = &ipRateTracker{windowStart: now}
			trackers[ip] = t
		}
		if now.Sub(t.windowStart) > time.Minute {
			t.windowStart = now
			t.count = 0
		}
		t.count++
		current := t.count
		mu.Unlock()

		if current > rpm {
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
				"code":    1,
				"message": "请求过于频繁，请稍后再试",
			})
			return
		}
		c.Next()
	}
}

func remoteIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return remoteAddr
	}
	return host
}
