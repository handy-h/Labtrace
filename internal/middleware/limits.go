package middleware

import (
	"net"
	"net/http"
	"strings"

	"labtrace/internal/appconst"

	"github.com/gin-gonic/gin"
)

// BodyLimit caps request body size with http.MaxBytesReader. The limit
// depends on the route: ordinary JSON is small, batch-import confirm
// carries base64 files, backup import carries a whole archive, and
// multipart uploads are capped at the single-file upload limit
// (plus a small allowance for form fields and boundaries).
func BodyLimit() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Body != nil && c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
			limit := bodyLimitFor(c)
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		}
		c.Next()
	}
}

func bodyLimitFor(c *gin.Context) int64 {
	path := c.Request.URL.Path
	switch {
	case path == "/api/v1/backups/import":
		return appconst.MaxBackupSize
	case path == "/api/v1/batch/confirm" || path == "/api/v1/batch/imaging/confirm" ||
		path == "/api/v1/batch/upload" || path == "/api/v1/batch/imaging/upload":
		// 批量接口一次携带多个文件，总量上限放宽，单文件仍在 handler 内校验。
		return appconst.MaxBatchJSONSize
	case strings.HasPrefix(c.GetHeader("Content-Type"), "multipart/form-data"):
		// 整个 multipart 请求（含多个文件与表单字段）的上限。
		// 批量上传多个文件时总大小同样受此约束。
		return appconst.MaxUploadSize + (1 << 20)
	default:
		return appconst.MaxJSONSize
	}
}

// HostGuard rejects requests whose Host header is not a loopback name.
// It is only enabled when the server binds loopback: it stops DNS
// rebinding, where a malicious website resolves its own domain to
// 127.0.0.1 and drives the victim's browser against this service —
// such requests arrive with the attacker's domain in the Host header.
func HostGuard() gin.HandlerFunc {
	return func(c *gin.Context) {
		host := c.Request.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		host = strings.Trim(host, "[]")
		if strings.EqualFold(host, "localhost") || host == "127.0.0.1" || host == "::1" {
			c.Next()
			return
		}
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
			"code":    1,
			"message": "非法 Host 头",
		})
	}
}
