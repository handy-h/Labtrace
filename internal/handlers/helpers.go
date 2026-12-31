package handlers

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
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

// ---------------------------------------------------------------------------
// 通用响应与参数解析
// ---------------------------------------------------------------------------

func badRequest(c *gin.Context, msg string) {
	c.JSON(http.StatusBadRequest, models.Error(msg))
}

func notFound(c *gin.Context, msg string) {
	c.JSON(http.StatusNotFound, models.Error(msg))
}

func conflict(c *gin.Context, msg string) {
	c.JSON(http.StatusConflict, models.Error(msg))
}

func serverError(c *gin.Context, err error) {
	log.Printf("[handlers] %s %s: %v", c.Request.Method, c.Request.URL.Path, err)
	c.JSON(http.StatusInternalServerError, models.Error(sanitizeError(err)))
}

// bindJSON binds a JSON body; on failure it writes a generic 400
// (bind errors leak struct field names, so they are not echoed back).
func bindJSON(c *gin.Context, v interface{}) bool {
	if err := c.ShouldBindJSON(v); err != nil {
		badRequest(c, "请求参数错误")
		return false
	}
	return true
}

// bindJSONUseNumber is like bindJSON but decodes numbers as json.Number,
// preserving full precision for values that round-trip through
// map[string]interface{} (batch import). The body is already size-capped
// by middleware.BodyLimit; the LimitReader is a second line of defence.
func bindJSONUseNumber(c *gin.Context, v interface{}, limit int64) bool {
	dec := json.NewDecoder(io.LimitReader(c.Request.Body, limit+1))
	dec.UseNumber()
	if err := dec.Decode(v); err != nil {
		badRequest(c, "请求参数错误")
		return false
	}
	return true
}

// parseIDParam parses a positive integer path parameter; writes 400 on failure.
func parseIDParam(c *gin.Context, name string) (int64, bool) {
	id, err := strconv.ParseInt(c.Param(name), 10, 64)
	if err != nil || id <= 0 {
		badRequest(c, "无效的 ID 参数")
		return 0, false
	}
	return id, true
}

// parseQueryID parses an optional positive integer query parameter.
// Empty means "not provided" (0, true) unless required is set.
func parseQueryID(c *gin.Context, name string, required bool) (int64, bool) {
	s := c.Query(name)
	if s == "" {
		if required {
			badRequest(c, name+" 为必填参数")
			return 0, false
		}
		return 0, true
	}
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil || id <= 0 {
		badRequest(c, name+" 无效")
		return 0, false
	}
	return id, true
}

// parsePagination reads page/page_size. Pagination is opt-in for backward
// compatibility: when neither parameter is present, paginated=false and the
// caller returns the full list (with an X-Total-Count header). When present,
// values are validated and page_size is capped at appconst.MaxPageSize.
func parsePagination(c *gin.Context) (page, pageSize int, paginated, ok bool) {
	pageStr, hasPage := c.GetQuery("page")
	sizeStr, hasSize := c.GetQuery("page_size")
	if !hasPage && !hasSize {
		return appconst.DefaultPage, appconst.DefaultPageSize, false, true
	}
	page, pageSize = appconst.DefaultPage, appconst.DefaultPageSize
	if hasPage {
		n, err := strconv.Atoi(pageStr)
		if err != nil || n < 1 || n > appconst.MaxPage {
			badRequest(c, "page 参数无效")
			return 0, 0, false, false
		}
		page = n
	}
	if hasSize {
		n, err := strconv.Atoi(sizeStr)
		if err != nil || n < 1 {
			badRequest(c, "page_size 参数无效")
			return 0, 0, false, false
		}
		pageSize = n
		if pageSize > appconst.MaxPageSize {
			pageSize = appconst.MaxPageSize
		}
	}
	return page, pageSize, true, true
}

// listTotal counts rows for a list query by wrapping it in a subquery.
// The query must be built only from static fragments and ? placeholders.
func listTotal(query string, args []interface{}) (int64, error) {
	var total int64
	err := database.DB.QueryRow("SELECT COUNT(*) FROM ("+query+")", args...).Scan(&total)
	return total, err
}

// applyPagination appends LIMIT/OFFSET when pagination was requested and
// always sets X-Total-Count. Call it after listTotal with the same query.
func applyPagination(c *gin.Context, query string, args []interface{}, page, pageSize int, paginated bool, total int64) (string, []interface{}) {
	c.Header("X-Total-Count", strconv.FormatInt(total, 10))
	if paginated {
		query += ` LIMIT ? OFFSET ?`
		args = append(args, pageSize, int64(page-1)*int64(pageSize))
	}
	return query, args
}

// respondList writes either the plain array (legacy shape) or the paginated
// envelope, matching what the client asked for.
func respondList(c *gin.Context, items interface{}, total int64, page, pageSize int, paginated bool) {
	if paginated {
		c.JSON(http.StatusOK, models.Success(models.PaginatedResponse{
			Data: items, Total: total, Page: page, PageSize: pageSize,
		}))
		return
	}
	c.JSON(http.StatusOK, models.Success(items))
}

// escapeLike escapes LIKE wildcards so user input matches literally.
// Use with `LIKE ? ESCAPE '\'`.
func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

// ---------------------------------------------------------------------------
// 日期校验
// ---------------------------------------------------------------------------

// isValidDate reports whether s is a real calendar date in YYYY-MM-DD form.
func isValidDate(s string) bool {
	if len(s) != 10 {
		return false
	}
	_, err := time.Parse("2006-01-02", s)
	return err == nil
}

// validateDateFormat accepts YYYY-MM-DD (real calendar date) or YYYY-MM.
func validateDateFormat(date string) bool {
	if len(date) == 7 {
		_, err := time.Parse("2006-01", date)
		return err == nil
	}
	return isValidDate(date)
}

// isValidYearMonth reports whether s is YYYY-MM with a real month.
func isValidYearMonth(s string) bool {
	if len(s) != 7 {
		return false
	}
	t, err := time.Parse("2006-01", s)
	return err == nil && t.Year() >= 2000 && t.Year() <= 2100
}

// ---------------------------------------------------------------------------
// 文件路径与上传安全
// ---------------------------------------------------------------------------

// validateFilePath 校验文件路径是否在上传目录内，防止目录遍历攻击。
// 符号链接会被解析后再比较；大小写不敏感文件系统（Windows/macOS）
// 上按小写比较，避免合法文件被误拒。
func validateFilePath(filePath string) bool {
	if filePath == "" {
		return false
	}
	cfg, err := config.Load()
	if err != nil {
		return false
	}
	target, err := filepath.Abs(filepath.Clean(filePath))
	if err != nil {
		return false
	}
	target, err = filepath.EvalSymlinks(target)
	if err != nil {
		return false
	}
	base, err := filepath.Abs(filepath.Clean(cfg.UploadDir))
	if err != nil {
		return false
	}
	base, err = filepath.EvalSymlinks(base)
	if err != nil {
		return false
	}
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		target = strings.ToLower(target)
		base = strings.ToLower(base)
	}
	sep := string(os.PathSeparator)
	if !strings.HasSuffix(base, sep) {
		base += sep
	}
	return strings.HasPrefix(target, base)
}

// removeUploadFile deletes a file only if it lives inside the upload dir.
// Missing files are not an error.
func removeUploadFile(filePath string) {
	if filePath == "" || !validateFilePath(filePath) {
		if filePath != "" {
			log.Printf("[handlers] 拒绝删除上传目录之外的文件: %s", filePath)
		}
		return
	}
	if err := os.Remove(filePath); err != nil && !os.IsNotExist(err) {
		log.Printf("[handlers] 删除文件失败: %s err=%v", filePath, err)
	}
}

// contentTypeByExt is the whitelist for serving uploaded files inline.
// Anything else is served as an opaque download, never as HTML/JS.
var contentTypeByExt = map[string]string{
	".pdf":  "application/pdf",
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".bmp":  "image/bmp",
	".webp": "image/webp",
}

// serveUploadFile serves an uploaded report file with a whitelisted
// Content-Type, nosniff, and an inline Content-Disposition whose filename
// contains no user-controlled path components.
func serveUploadFile(c *gin.Context, filePath string) {
	if !validateFilePath(filePath) {
		c.JSON(http.StatusForbidden, models.Error("非法文件路径"))
		return
	}
	info, err := os.Stat(filePath)
	if err != nil || info.IsDir() {
		notFound(c, "原始文件不存在")
		return
	}
	ext := strings.ToLower(filepath.Ext(filePath))
	ct, ok := contentTypeByExt[ext]
	disposition := "inline"
	if !ok {
		ct = "application/octet-stream"
		disposition = "attachment"
	}
	c.Header("Content-Type", ct)
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Disposition", disposition+`; filename="`+filepath.Base(filePath)+`"`)
	c.Header("Cache-Control", "no-cache, no-store, must-revalidate")
	c.Header("Pragma", "no-cache")
	c.Header("Expires", "0")
	c.File(filePath)
}

// validateUploadFileType validates an uploaded report file by extension and,
// when provided, by Content-Type. Allowed: PDF, PNG, JPG/JPEG.
func validateUploadFileType(fileName, contentType string) error {
	ext := strings.ToLower(filepath.Ext(fileName))
	extType := map[string]string{
		".pdf":  "application/pdf",
		".png":  "image/png",
		".jpg":  "image/jpeg",
		".jpeg": "image/jpeg",
	}
	want, ok := extType[ext]
	if !ok {
		return fmt.Errorf("不支持的文件类型，仅支持 PDF、PNG、JPG、JPEG")
	}
	if contentType != "" {
		ct := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
		if ct == "image/jpg" {
			ct = "image/jpeg"
		}
		// application/octet-stream means the client did not declare a type;
		// the magic-byte check is authoritative in that case.
		if ct != want && ct != "application/octet-stream" {
			return fmt.Errorf("文件类型与扩展名不一致")
		}
	}
	return nil
}

// detectFileType identifies a file from its magic bytes. The client-declared
// MIME type and filename extension are never trusted for storage.
func detectFileType(data []byte) (ext string, ok bool) {
	switch {
	case len(data) >= 4 && string(data[:4]) == "%PDF":
		return ".pdf", true
	case len(data) >= 8 && data[0] == 0x89 && data[1] == 0x50 && data[2] == 0x4E && data[3] == 0x47:
		return ".png", true
	case len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF:
		return ".jpg", true
	case len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a"):
		return ".gif", true
	case len(data) >= 2 && string(data[:2]) == "BM":
		return ".bmp", true
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return ".webp", true
	}
	return "", false
}

// validateFileMagicBytes checks that data really is the type ext claims.
func validateFileMagicBytes(data []byte, ext string) error {
	detected, ok := detectFileType(data)
	if !ok {
		return fmt.Errorf("无法识别的文件内容，仅支持 PDF、PNG、JPG、JPEG")
	}
	ext = strings.ToLower(ext)
	if ext == ".jpeg" {
		ext = ".jpg"
	}
	if detected != ext {
		return fmt.Errorf("文件内容与扩展名不一致")
	}
	return nil
}

// saveUploadFile writes an uploaded file under a server-generated name
// (content hash + validated extension — no user input in the path)
// with owner-only permissions.
func saveUploadFile(uploadDir, fileMD5, ext string, data []byte) (string, error) {
	if err := os.MkdirAll(uploadDir, 0700); err != nil {
		return "", err
	}
	// MkdirAll does not tighten an existing directory.
	_ = os.Chmod(uploadDir, 0700)
	filePath := filepath.Join(uploadDir, fileMD5+ext)
	if err := os.WriteFile(filePath, data, 0600); err != nil {
		return "", err
	}
	return filePath, nil
}

// readLimited reads at most limit bytes; more data is an error, not a
// silently truncated file.
func readLimited(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("文件超过大小上限")
	}
	return data, nil
}

// cleanupMultipart removes multipart temp files spilled to disk.
func cleanupMultipart(c *gin.Context) {
	if c.Request.MultipartForm != nil {
		_ = c.Request.MultipartForm.RemoveAll()
	}
}

// sanitizeError 根据 DevMode 返回安全的错误消息。
func sanitizeError(err error) string {
	return config.SanitizeError(err)
}

// ---------------------------------------------------------------------------
// 存在性与状态守卫
// ---------------------------------------------------------------------------

func rowExists(query string, args ...interface{}) (bool, error) {
	var n int
	err := database.DB.QueryRow(query, args...).Scan(&n)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func subjectExists(id int64) (bool, error) {
	return rowExists(`SELECT COUNT(*) FROM subjects WHERE id = ?`, id)
}

func hospitalExists(id int64) (bool, error) {
	return rowExists(`SELECT COUNT(*) FROM hospitals WHERE id = ?`, id)
}

// reportStatus returns the ocr_status of a report; sql.ErrNoRows if absent.
// table must be one of the two internal constants below.
func reportStatus(table string, id int64) (string, error) {
	var status string
	err := database.DB.QueryRow(`SELECT ocr_status FROM `+table+` WHERE id = ?`, id).Scan(&status)
	return status, err
}

const (
	labReportsTable     = "lab_reports"
	imagingReportsTable = "imaging_reports"
)

// guardReportState loads a report's status and checks it is in allowed.
// It writes 404/409/500 and returns ok=false when the caller must stop.
func guardReportState(c *gin.Context, table string, id int64, allowed ...string) (string, bool) {
	status, err := reportStatus(table, id)
	if errors.Is(err, sql.ErrNoRows) {
		notFound(c, "报告未找到")
		return "", false
	}
	if err != nil {
		serverError(c, err)
		return "", false
	}
	for _, a := range allowed {
		if status == a {
			return status, true
		}
	}
	conflict(c, fmt.Sprintf("报告当前状态为 %s，不允许此操作", status))
	return status, false
}

// duplicateInfo describes an existing report with the same file MD5.
type duplicateInfo struct {
	ID        int64
	SubjectID int64
	Status    string
	FilePath  string
}

// findDuplicateByMD5 looks up a report by file MD5. table is an internal
// constant (labReportsTable / imagingReportsTable).
func findDuplicateByMD5(table, fileMD5 string) (*duplicateInfo, error) {
	var d duplicateInfo
	err := database.DB.QueryRow(
		`SELECT id, subject_id, ocr_status, file_path FROM `+table+` WHERE file_md5 = ?`, fileMD5,
	).Scan(&d.ID, &d.SubjectID, &d.Status, &d.FilePath)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}

// handleDuplicateMD5 decides what an MD5 collision means:
//   - no collision: proceed (true)
//   - collision with a failed report: delete the failed record and its
//     file so the same file can be re-uploaded, then proceed (true)
//   - collision with a live report: write 409 with an explicit message
//     (distinguishing another subject's report) and stop (false)
func handleDuplicateMD5(c *gin.Context, table, fileMD5 string, subjectID int64) bool {
	dup, err := findDuplicateByMD5(table, fileMD5)
	if err != nil {
		serverError(c, err)
		return false
	}
	if dup == nil {
		return true
	}
	if dup.Status == "failed" {
		if _, err := database.DB.Exec(`DELETE FROM `+table+` WHERE id = ?`, dup.ID); err != nil {
			serverError(c, err)
			return false
		}
		removeUploadFile(dup.FilePath)
		services.LogAction("delete_failed_report", "删除失败报告以便重传", strings.TrimSuffix(table, "s"), dup.ID, nil)
		return true
	}
	if dup.SubjectID != subjectID {
		conflict(c, fmt.Sprintf("该文件已在其他受检者名下入库（报告 #%d，状态 %s），禁止重复录入", dup.ID, dup.Status))
	} else {
		conflict(c, fmt.Sprintf("该文件已入库（报告 #%d，状态 %s），禁止重复录入", dup.ID, dup.Status))
	}
	return false
}

// ---------------------------------------------------------------------------
// OCR 配额（调用前预留，避免只记账不拦截）
// ---------------------------------------------------------------------------

// checkOCRQuotaAvailable is the pre-flight check before accepting an upload.
func checkOCRQuotaAvailable(c *gin.Context) bool {
	ok, err := services.CheckOCRQuota()
	if err != nil {
		serverError(c, err)
		return false
	}
	if !ok {
		used, limit := 0, appconst.OCRQuotaDefault
		if q, err := services.GetOCRQuota(); err == nil && q != nil {
			used, limit = q.UsedCount, q.TotalQuota
		}
		c.JSON(http.StatusTooManyRequests, models.Error(
			fmt.Sprintf("本月 OCR 配额已用完（%d/%d），请下月再试或调整配额", used, limit)))
		return false
	}
	return true
}

// reserveOCRQuota atomically consumes one quota slot before calling the
// paid OCR API (services.TryReserveOCRQuota). Pair with finishOCRQuota.
func reserveOCRQuota() (bool, error) {
	return services.TryReserveOCRQuota()
}

// finishOCRQuota records the success/failure half of a reserved call.
func finishOCRQuota(success bool) {
	if err := services.RecordOCRCallResult(success); err != nil {
		log.Printf("[ocr-quota] 记录结果失败: %v", err)
	}
}

// ---------------------------------------------------------------------------
// 单位归一化（normalized_value / normalized_unit）
// ---------------------------------------------------------------------------

// rowQuerier is satisfied by both *sql.DB and *sql.Tx.
type rowQuerier interface {
	QueryRow(query string, args ...interface{}) *sql.Row
	Query(query string, args ...interface{}) (*sql.Rows, error)
}

// normalizeUnitKey mirrors services' unit comparison: trim, unify
// μ/µ to u, drop spaces, lower-case.
func normalizeUnitKey(u string) string {
	u = strings.TrimSpace(u)
	u = strings.ReplaceAll(u, "μ", "u")
	u = strings.ReplaceAll(u, "µ", "u")
	u = strings.ReplaceAll(u, " ", "")
	return strings.ToLower(u)
}

// computeNormalized converts a report item value into the test item's
// default unit using unit_conversions, so flag/trend logic can compare
// like with like. It returns (nil, "") for non-numeric values.
// When no conversion applies, the value itself is the normalized value.
// It queries through q (DB or Tx) so it is safe inside a transaction —
// services.ConvertToNormalized uses the global DB and must not be called
// while a write transaction is open (MaxOpenConns=2 deadlock risk).
func computeNormalized(q rowQuerier, testItemID *int64, valueStr, unit string) (*float64, string) {
	value, err := strconv.ParseFloat(strings.TrimSpace(valueStr), 64)
	if err != nil {
		return nil, ""
	}
	if testItemID == nil || *testItemID <= 0 {
		return &value, unit
	}
	var defaultUnit string
	if err := q.QueryRow(`SELECT COALESCE(default_unit,'') FROM test_items WHERE id = ?`, *testItemID).Scan(&defaultUnit); err != nil {
		return &value, unit
	}
	if unit == "" || defaultUnit == "" || normalizeUnitKey(unit) == normalizeUnitKey(defaultUnit) {
		nu := unit
		if nu == "" {
			nu = defaultUnit
		}
		return &value, nu
	}
	rows, err := q.Query(
		`SELECT source_unit, target_unit, formula FROM unit_conversions
		 WHERE test_item_id = ? ORDER BY id`, *testItemID)
	if err != nil {
		return &value, unit
	}
	defer rows.Close()
	var formula, targetUnit string
	found := false
	for rows.Next() {
		var src, dst, f string
		if err := rows.Scan(&src, &dst, &f); err != nil {
			return &value, unit
		}
		if normalizeUnitKey(src) == normalizeUnitKey(unit) {
			formula, targetUnit, found = f, dst, true
			break
		}
	}
	if err := rows.Err(); err != nil || !found {
		// 没有换算配置：保留原值原单位，至少不捏造换算结果。
		return &value, unit
	}
	converted, err := services.EvalSimpleExpr(formula, value)
	if err != nil {
		log.Printf("[handlers] 单位换算失败: formula=%q err=%v", formula, err)
		return &value, unit
	}
	return &converted, targetUnit
}

// templateSaveMu serializes hospital template saves so the
// select-then-insert/update sequence cannot create duplicate rows.
var templateSaveMu sync.Mutex
