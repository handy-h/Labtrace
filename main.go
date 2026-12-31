package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"labtrace/internal/appconst"
	"labtrace/internal/config"
	"labtrace/internal/database"
	"labtrace/internal/handlers"
	"labtrace/internal/middleware"
	"labtrace/internal/services"

	"github.com/gin-gonic/gin"
)

// 由 Makefile / labtrace.ps1 在编译时注入
var (
	version   = "0.9.0"
	buildTime = "unknown"
)

func main() {
	handlers.Version = version

	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("Config error: %v", err)
	}

	// Open database (关闭由下方 graceful shutdown 流程统一执行，避免 OCR/audit 还在写库时被提前关闭)
	if err := database.Open(cfg.DBPath); err != nil {
		log.Fatalf("Database error: %v", err)
	}

	// Start background audit log worker
	services.InitAuditWorker()

	// Set OCR monthly quota from config
	services.SetOCRQuotaMonthly(cfg.OCRQuotaMonthly)

	// Backfill test_item_id on existing report_items
	if n, err := services.BackfillTestItemIDsE(); err != nil {
		log.Printf("Backfill test_item_id warning: %v", err)
	} else if n > 0 {
		fmt.Printf("Backfilled test_item_id for %d report items\n", n)
	}

	addr := net.JoinHostPort(cfg.Host, cfg.Port)
	fmt.Printf("LabTrace %s (built %s) starting on http://%s (db: %s)\n", version, buildTime, addr, cfg.DBPath)
	if !cfg.IsLoopback() {
		log.Printf("============================================================")
		log.Printf("警告: HOST=%s 不是回环地址！本服务没有登录认证，", cfg.Host)
		log.Printf("同一网络内的任何设备都能读写全部医疗数据、导出/覆盖整库。")
		log.Printf("如非确有需要，请改回 HOST=127.0.0.1。")
		log.Printf("============================================================")
	}

	// Vendor libraries are checked in the background: a slow or unreachable
	// CDN must not block startup. Local copies already in web/vendor are
	// served as-is; failures only log a warning.
	go func() {
		vendorDir := filepath.Join("web", "vendor")
		downloaded, err := services.EnsureVendorLibraries(vendorDir, services.DefaultVendorLibraries, 30*time.Second)
		if err != nil {
			log.Printf("Vendor library warning: %v", err)
		} else if len(downloaded) > 0 {
			log.Printf("Downloaded vendor libraries: %v", downloaded)
		}
	}()

	r := gin.Default()
	// 本服务不部署在可信反向代理之后：不信任任何代理头，
	// ClientIP 只取 TCP 对端，X-Forwarded-For 无法伪造绕过限流。
	if err := r.SetTrustedProxies(nil); err != nil {
		log.Fatalf("SetTrustedProxies error: %v", err)
	}
	// multipart 内存阈值（超限落临时盘）；真正的大小上限由 BodyLimit 强制。
	r.MaxMultipartMemory = appconst.MaxUploadSize
	if cfg.IsLoopback() {
		// 防 DNS rebinding：回环模式下 Host 头必须是回环名。
		r.Use(middleware.HostGuard())
	}
	r.Use(middleware.CORS())
	r.Use(middleware.BodyLimit())

	// CSRF token endpoint (expose token to frontend)
	r.GET("/api/csrf-token", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"code": 0, "message": "ok", "data": gin.H{"token": middleware.GetCSRFToken()}})
	})

	// Serve web frontend (no directory listing)
	r.GET("/web/*filepath", serveStaticNoList("web"))
	r.HEAD("/web/*filepath", serveStaticNoList("web"))
	r.GET("/vendor/*filepath", serveStaticNoList(filepath.Join("web", "vendor")))
	r.HEAD("/vendor/*filepath", serveStaticNoList(filepath.Join("web", "vendor")))
	r.StaticFile("/", "./web/index.html")
	r.StaticFile("/api.html", "./web/api.html")

	// API v1
	v1 := r.Group("/api/v1")
	v1.Use(middleware.RateLimiter())
	v1.Use(middleware.CSRF())
	// 备份恢复换库期间持数据库写锁；普通请求持读锁与之互斥，避免
	// 恢复窗口里请求访问正在替换的全局 DB。备份导入/导出自身管理
	// 锁（导出读锁、导入写锁），跳过以免同 goroutine 重入死锁。
	v1.Use(func(c *gin.Context) {
		if c.Request.URL.Path == "/api/v1/backups/import" || c.Request.URL.Path == "/api/v1/backups/export" {
			c.Next()
			return
		}
		release := database.AcquireRead()
		defer release()
		c.Next()
	})
	{
		v1.GET("/ping", handlers.Ping)

		// Subjects
		v1.GET("/subjects", handlers.ListSubjects)
		v1.POST("/subjects", handlers.CreateSubject)
		v1.GET("/subjects/:id", handlers.GetSubject)
		v1.PUT("/subjects/:id", handlers.UpdateSubject)
		v1.DELETE("/subjects/:id", handlers.DeleteSubject)

		// Hospitals
		v1.GET("/hospitals", handlers.ListHospitals)
		v1.POST("/hospitals", handlers.CreateHospital)
		v1.PUT("/hospitals/:id", handlers.UpdateHospital)
		v1.DELETE("/hospitals/:id", handlers.DeleteHospital)

		// Test Items
		v1.GET("/test-items", handlers.ListTestItems)
		v1.POST("/test-items", handlers.CreateTestItem)
		v1.PUT("/test-items/:id", handlers.UpdateTestItem)
		v1.DELETE("/test-items/:id", handlers.DeleteTestItem)

		// Test Item Aliases
		v1.GET("/test-items/:id/aliases", handlers.ListAliases)
		v1.POST("/test-items/:id/aliases", handlers.CreateAlias)
		v1.DELETE("/test-item-aliases/:aliasId", handlers.DeleteAlias)

		// Reference Intervals
		v1.GET("/test-items/:id/reference-intervals", handlers.ListRefIntervals)
		v1.POST("/test-items/:id/reference-intervals", handlers.CreateRefInterval)
		v1.PUT("/reference-intervals/:refId", handlers.UpdateRefInterval)
		v1.DELETE("/reference-intervals/:refId", handlers.DeleteRefInterval)

		// Unit Conversions
		v1.GET("/unit-conversions", handlers.ListUnitConversions)
		v1.POST("/unit-conversions", handlers.CreateUnitConversion)
		v1.PUT("/unit-conversions/:id", handlers.UpdateUnitConversion)
		v1.DELETE("/unit-conversions/:id", handlers.DeleteUnitConversion)

		// Calculation Rules
		v1.GET("/calculation-rules", handlers.ListCalcRules)
		v1.POST("/calculation-rules", handlers.CreateCalcRule)
		v1.PUT("/calculation-rules/:id", handlers.UpdateCalcRule)
		v1.DELETE("/calculation-rules/:id", handlers.DeleteCalcRule)

		// OCR & Reports
		v1.POST("/ocr/upload", handlers.Upload)
		v1.GET("/reports", handlers.ListReports)
		v1.GET("/reports/:id", handlers.GetReport)
		v1.PUT("/reports/:id", handlers.UpdateReport)
		v1.DELETE("/reports/:id", handlers.DeleteReport)
		v1.POST("/reports/:id/items", handlers.CreateReportItem)
		v1.PUT("/reports/:id/items/:itemId", handlers.UpdateReportItem)
		v1.DELETE("/reports/:id/items/:itemId", handlers.DeleteReportItem)
		v1.POST("/reports/:id/confirm", handlers.ConfirmReport)
		v1.POST("/reports/:id/import", handlers.ImportReport)
		v1.POST("/reports/:id/re-ocr", handlers.ReOCR)
		v1.GET("/reports/:id/image", handlers.GetReportImage)
		v1.GET("/reports/:id/ocr-blocks", handlers.GetOCRBlocks)
		v1.POST("/reports/:id/apply-mapping", handlers.ApplyColumnMapping)

		// OCR Quota
		v1.GET("/ocr/quota", handlers.GetOCRQuota)
		v1.PUT("/ocr/quota", handlers.UpdateOCRQuota)

		// Hospital Rules
		v1.GET("/hospital-rules", handlers.ListHospitalRules)
		v1.POST("/hospital-rules", handlers.CreateHospitalRule)
		v1.PUT("/hospital-rules/:id", handlers.UpdateHospitalRule)
		v1.DELETE("/hospital-rules/:id", handlers.DeleteHospitalRule)
		v1.GET("/hospitals/:id/mapping-template", handlers.GetHospitalMappingTemplate)
		v1.POST("/hospitals/:id/mapping-template", handlers.SaveHospitalMappingTemplate)

		// Trend
		v1.GET("/trend/data", handlers.GetTrendData)

		// Dashboard
		v1.GET("/dashboard/summary", handlers.DashboardSummary)
		v1.GET("/dashboard/anomalies", handlers.DashboardAnomalies)

		// Backups
		v1.POST("/backups/export", handlers.ExportBackup)
		v1.POST("/backups/import", handlers.ImportBackup)
		v1.GET("/backups", handlers.ListBackups)
		v1.DELETE("/backups/:id", handlers.DeleteBackup)

		// Audit Logs
		v1.GET("/audit-logs", handlers.ListAuditLogs)

		// Imaging Reports
		v1.GET("/imaging-report-types", handlers.ListImagingReportTypes)
		v1.GET("/imaging-exam-items", handlers.ListImagingExamItems)
		v1.POST("/imaging/upload", handlers.UploadImagingReport)
		v1.GET("/imaging-reports", handlers.ListImagingReports)
		v1.GET("/imaging-reports/:id", handlers.GetImagingReport)
		v1.PUT("/imaging-reports/:id", handlers.UpdateImagingReport)
		v1.DELETE("/imaging-reports/:id", handlers.DeleteImagingReport)
		v1.GET("/imaging-reports/:id/image", handlers.GetImagingReportImage)
		v1.GET("/imaging-reports/:id/ocr-blocks", handlers.GetImagingOCRBlocks)
		v1.POST("/imaging-reports/:id/apply-mapping", handlers.ApplyImagingMapping)
		v1.POST("/imaging-reports/:id/confirm", handlers.ConfirmImagingReport)
		v1.POST("/imaging-reports/:id/import", handlers.ImportImagingReport)
		v1.POST("/imaging-reports/:id/re-ocr", handlers.ReOCRImagingReport)
		v1.GET("/hospitals/:id/imaging-mapping-template", handlers.GetImagingMappingTemplate)
		v1.POST("/hospitals/:id/imaging-mapping-template", handlers.SaveImagingMappingTemplate)

		// Batch Import
		v1.POST("/batch/upload", handlers.UploadBatchFiles)
		v1.POST("/batch/confirm", handlers.ConfirmBatchImport)

		// Batch Import (Imaging)
		v1.POST("/batch/imaging/upload", handlers.UploadBatchImagingFiles)
		v1.POST("/batch/imaging/confirm", handlers.ConfirmBatchImagingImport)
	}

	srv := &http.Server{
		Addr:              addr,
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       120 * time.Second,
		WriteTimeout:      120 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	// 在主流程中监听信号，保证 Shutdown → Wait OCR → Stop audit → Close DB 的顺序执行
	quit := make(chan os.Signal, 2)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	serverErr := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			serverErr <- err
		}
	}()

	exitCode := 0
	select {
	case sig := <-quit:
		fmt.Printf("\nReceived signal %v, shutting down... (再次发送信号将强制退出)\n", sig)
		// 第二个信号强制退出，避免关停流程挂死时无路可走。
		go func() {
			<-quit
			log.Printf("收到第二个信号，强制退出")
			os.Exit(130)
		}()
	case err := <-serverErr:
		log.Printf("Server error: %v", err)
		exitCode = 1
	}

	// 1) 停止接收新 HTTP 请求，等待在途请求结束
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("Server shutdown error: %v", err)
	}
	cancel()

	// 2) 拒绝新 OCR 任务并等待后台 OCR 完成（带超时，防 Recognize 挂死）
	if !handlers.ShutdownOCRTasks(60 * time.Second) {
		log.Printf("警告: 后台 OCR 任务在 60 秒内未完成，继续关停（相关报告将停留在 processing 状态）")
	}

	// 3) 关闭审计日志 worker，等待缓冲区剩余日志落库
	services.StopAuditWorker()

	// 4) 关闭数据库连接
	database.Close()

	if exitCode != 0 {
		os.Exit(exitCode)
	}
}

// serveStaticNoList serves files under root without directory listing and
// without allowing path traversal outside root.
func serveStaticNoList(root string) gin.HandlerFunc {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		log.Fatalf("static root %s: %v", root, err)
	}
	return func(c *gin.Context) {
		rel := path.Clean("/" + c.Param("filepath"))
		full := filepath.Join(absRoot, filepath.FromSlash(rel))
		if full != absRoot && !strings.HasPrefix(full, absRoot+string(os.PathSeparator)) {
			c.AbortWithStatus(http.StatusForbidden)
			return
		}
		info, err := os.Stat(full)
		if err != nil || info.IsDir() {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		c.Header("X-Content-Type-Options", "nosniff")
		c.File(full)
	}
}
