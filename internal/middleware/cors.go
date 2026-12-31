package middleware

import (
	"os"
	"strings"

	"github.com/gin-gonic/gin"
)

// CORS 返回 CORS 中间件。
// 默认仅允许同源请求（不设置 Allow-Origin 头）。
// 通过 CORS_ORIGIN 环境变量可配置允许的 Origin 白名单（逗号分隔）。
func CORS() gin.HandlerFunc {
	allowedOrigins := make(map[string]bool)
	if v := os.Getenv("CORS_ORIGIN"); v != "" {
		for _, o := range strings.Split(v, ",") {
			o = strings.TrimSpace(o)
			if o != "" {
				allowedOrigins[o] = true
			}
		}
	}

	return func(c *gin.Context) {
		origin := c.Request.Header.Get("Origin")
		allowed := origin != "" && allowedOrigins[origin]
		if origin != "" {
			// 响应随 Origin 变化，缓存必须按 Origin 区分。
			c.Header("Vary", "Origin")
		}

		// 只有真正的预检请求（OPTIONS + Origin + Access-Control-Request-Method）
		// 才在这里应答；普通 OPTIONS 交给路由处理。
		isPreflight := c.Request.Method == "OPTIONS" &&
			origin != "" &&
			c.Request.Header.Get("Access-Control-Request-Method") != ""
		if isPreflight {
			c.Header("Vary", "Origin, Access-Control-Request-Headers")
			if allowed {
				c.Header("Access-Control-Allow-Origin", origin)
				c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
				c.Header("Access-Control-Allow-Headers", "Content-Type, Authorization, X-CSRF-Token")
				c.Header("Access-Control-Allow-Credentials", "true")
				c.Header("Access-Control-Max-Age", "600")
			}
			c.AbortWithStatus(204)
			return
		}

		if allowed {
			c.Header("Access-Control-Allow-Origin", origin)
			c.Header("Access-Control-Allow-Credentials", "true")
		}

		c.Next()
	}
}
