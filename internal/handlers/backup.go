package handlers

import (
	"database/sql"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"labtrace/internal/appconst"
	"labtrace/internal/config"
	"labtrace/internal/database"
	"labtrace/internal/models"
	"labtrace/internal/services"

	"github.com/gin-gonic/gin"
)

// Export rate control: exporting copies the whole database, so repeated
// calls must not pile up archives and fill the disk.
var (
	exportMu       sync.Mutex
	lastExportTime time.Time
)

const minExportInterval = 10 * time.Second

// ExportBackup handles backup export request. An empty body is fine.
func ExportBackup(c *gin.Context) {
	var req struct {
		Description string `json:"description"`
	}
	if c.Request.ContentLength > 0 {
		if !bindJSON(c, &req) {
			return
		}
	}
	if len(req.Description) > 500 {
		badRequest(c, "description 过长")
		return
	}

	exportMu.Lock()
	if time.Since(lastExportTime) < minExportInterval {
		exportMu.Unlock()
		c.JSON(http.StatusTooManyRequests, models.Error("备份导出过于频繁，请稍后再试"))
		return
	}
	lastExportTime = time.Now()
	exportMu.Unlock()

	cfg, err := config.Load()
	if err != nil {
		serverError(c, err)
		return
	}

	filename, fileSize, err := services.ExportBackup(cfg.DBPath, cfg.UploadDir, cfg.BackupDir, req.Description)
	if err != nil {
		serverError(c, err)
		return
	}

	services.LogAction("export", "导出备份", "backup", 0, map[string]interface{}{"filename": filename})

	c.JSON(http.StatusOK, models.Success(gin.H{
		"filename":  filename,
		"file_size": fileSize,
	}))
}

// ImportBackup handles backup import request. The archive is size-capped
// (middleware.BodyLimit plus the checks here) and must look like a zip.
func ImportBackup(c *gin.Context) {
	file, header, err := c.Request.FormFile("file")
	if err != nil {
		badRequest(c, "文件上传失败")
		return
	}
	defer file.Close()
	defer cleanupMultipart(c)

	if header.Size <= 0 || header.Size > appconst.MaxBackupSize {
		badRequest(c, "备份文件大小无效或超过上限")
		return
	}
	if !strings.HasSuffix(strings.ToLower(header.Filename), ".zip") {
		badRequest(c, "备份文件必须为 .zip")
		return
	}

	// Save uploaded file to a unique temporary file (0600 by CreateTemp).
	tmpFile, err := os.CreateTemp(os.TempDir(), "labtrace_restore_*.zip")
	if err != nil {
		serverError(c, err)
		return
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)

	written, err := io.Copy(tmpFile, io.LimitReader(file, appconst.MaxBackupSize+1))
	if err != nil {
		tmpFile.Close()
		serverError(c, err)
		return
	}
	if written > appconst.MaxBackupSize {
		tmpFile.Close()
		badRequest(c, "备份文件超过大小上限")
		return
	}
	if err := tmpFile.Sync(); err != nil {
		tmpFile.Close()
		serverError(c, err)
		return
	}
	if err := tmpFile.Close(); err != nil {
		serverError(c, err)
		return
	}

	// Zip magic: local file header PK\x03\x04 (or empty-archive PK\x05\x06).
	f, err := os.Open(tmpPath)
	if err != nil {
		serverError(c, err)
		return
	}
	magic := make([]byte, 4)
	_, readErr := io.ReadFull(f, magic)
	f.Close()
	if readErr != nil || magic[0] != 'P' || magic[1] != 'K' ||
		!((magic[2] == 0x03 && magic[3] == 0x04) || (magic[2] == 0x05 && magic[3] == 0x06)) {
		badRequest(c, "备份文件不是有效的 zip 压缩包")
		return
	}

	cfg, err := config.Load()
	if err != nil {
		serverError(c, err)
		return
	}
	if err := services.ImportBackup(cfg.DBPath, cfg.UploadDir, tmpPath); err != nil {
		serverError(c, err)
		return
	}

	services.LogAction("import", "导入备份", "backup", 0, nil)
	c.JSON(http.StatusOK, models.Success(gin.H{"status": "restored"}))
}

// ListBackups returns backup history.
func ListBackups(c *gin.Context) {
	page, pageSize, paginated, ok := parsePagination(c)
	if !ok {
		return
	}
	query := `SELECT id, filename, COALESCE(description,''), file_size, created_at FROM backups ORDER BY created_at DESC`
	args := []interface{}{}

	total, err := listTotal(query, args)
	if err != nil {
		serverError(c, err)
		return
	}
	query, args = applyPagination(c, query, args, page, pageSize, paginated, total)

	rows, err := database.DB.Query(query, args...)
	if err != nil {
		serverError(c, err)
		return
	}
	defer rows.Close()

	backups := []models.Backup{}
	for rows.Next() {
		var b models.Backup
		if err := rows.Scan(&b.ID, &b.Filename, &b.Description, &b.FileSize, &b.CreatedAt); err != nil {
			serverError(c, err)
			return
		}
		backups = append(backups, b)
	}
	if err := rows.Err(); err != nil {
		serverError(c, err)
		return
	}
	respondList(c, backups, total, page, pageSize, paginated)
}

// DeleteBackup removes a backup record and its archive file.
func DeleteBackup(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}

	var filename string
	err := database.DB.QueryRow(`SELECT filename FROM backups WHERE id = ?`, id).Scan(&filename)
	if errors.Is(err, sql.ErrNoRows) {
		notFound(c, "备份记录未找到")
		return
	}
	if err != nil {
		serverError(c, err)
		return
	}

	result, err := database.DB.Exec(`DELETE FROM backups WHERE id=?`, id)
	if err != nil {
		serverError(c, err)
		return
	}
	if n, _ := result.RowsAffected(); n == 0 {
		notFound(c, "备份记录未找到")
		return
	}

	// Delete the archive too — only a plain basename inside BackupDir,
	// never a path taken from the database row verbatim.
	if cfg, err := config.Load(); err == nil && filename != "" {
		base := filepath.Base(filename)
		if base == filename && strings.HasSuffix(strings.ToLower(base), ".zip") {
			archivePath := filepath.Join(cfg.BackupDir, base)
			if err := os.Remove(archivePath); err != nil && !os.IsNotExist(err) {
				// 记录已删，文件删除失败只记录日志，不把成功误报为失败。
				services.LogAction("delete_backup_file_failed", "删除备份文件失败", "backup", id,
					map[string]interface{}{"filename": base})
			}
		}
	}

	services.LogAction("delete", "删除备份", "backup", id, map[string]interface{}{"filename": filename})
	c.JSON(http.StatusOK, models.Success(nil))
}
