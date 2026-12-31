package middleware

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"log"
	"net/http"
	"os"
	"sync"

	"github.com/gin-gonic/gin"
)

var (
	csrfSecret   string
	csrfInitOnce sync.Once
	csrfSecretMu sync.RWMutex
)

// initCSRFSecret 初始化 CSRF 密钥（仅在首次调用时生成）。
// crypto/rand 失败时拒绝启动，绝不降级为可预测的字节序列。
func initCSRFSecret() {
	csrfInitOnce.Do(func() {
		if s := os.Getenv("CSRF_SECRET"); s != "" {
			csrfSecret = s
			return
		}
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			log.Fatalf("[csrf] crypto/rand failed, refusing to start with a predictable CSRF secret: %v", err)
		}
		csrfSecret = hex.EncodeToString(b)
	})
}

// CSRF 返回 CSRF 保护中间件。
// 通过环境变量 CSRF_ENABLED=false 禁用，默认启用。
// 对 POST/PUT/DELETE/PATCH 请求检查 X-CSRF-Token 头。
// 只认请求头：读表单字段会迫使服务端在校验前全量解析 multipart 请求体，
// 前端也一直用请求头传 token。
func CSRF() gin.HandlerFunc {
	if os.Getenv("CSRF_ENABLED") == "false" {
		log.Printf("[csrf] 警告: CSRF_ENABLED=false，CSRF 防护已禁用")
		return func(c *gin.Context) { c.Next() }
	}

	initCSRFSecret()

	return func(c *gin.Context) {
		method := c.Request.Method
		if method == "GET" || method == "HEAD" || method == "OPTIONS" {
			c.Next()
			return
		}

		token := c.GetHeader("X-CSRF-Token")

		csrfSecretMu.RLock()
		secret := csrfSecret
		csrfSecretMu.RUnlock()

		if subtle.ConstantTimeCompare([]byte(token), []byte(secret)) != 1 {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"code":    1,
				"message": "CSRF token 无效或缺失",
			})
			return
		}

		c.Next()
	}
}

// GetCSRFToken 返回当前 CSRF 密钥。
func GetCSRFToken() string {
	initCSRFSecret()
	csrfSecretMu.RLock()
	defer csrfSecretMu.RUnlock()
	return csrfSecret
}
