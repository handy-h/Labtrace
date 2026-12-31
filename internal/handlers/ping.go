package handlers

import (
	"net/http"

	"labtrace/internal/models"

	"github.com/gin-gonic/gin"
)

// Version is set by the main package at startup from the build-time
// version variable (see main.go), so /ping reports the real version.
var Version = "dev"

// Ping health check
func Ping(c *gin.Context) {
	c.JSON(http.StatusOK, models.Success(gin.H{"status": "ok", "version": Version}))
}
