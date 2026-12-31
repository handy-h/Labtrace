package handlers

import (
	"crypto/md5"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"labtrace/internal/appconst"
	"labtrace/internal/config"
	"labtrace/internal/database"
	"labtrace/internal/models"
	"labtrace/internal/services"

	"github.com/gin-gonic/gin"
)

var imagingReportTypes = map[string]bool{
	"CT": true, "MRI": true, "XRAY": true,
	"ULTRASOUND": true, "ECG": true, "OTHER": true,
}

func ListImagingReportTypes(c *gin.Context) {
	page, pageSize, paginated, ok := parsePagination(c)
	if !ok {
		return
	}
	query := `SELECT id, code, name, COALESCE(name_en,''), COALESCE(description,''), sort_order, created_at FROM imaging_report_types ORDER BY sort_order`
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

	types := []models.ImagingReportType{}
	for rows.Next() {
		var t models.ImagingReportType
		if err := rows.Scan(&t.ID, &t.Code, &t.Name, &t.NameEn, &t.Description, &t.SortOrder, &t.CreatedAt); err != nil {
			serverError(c, err)
			return
		}
		types = append(types, t)
	}
	if err := rows.Err(); err != nil {
		serverError(c, err)
		return
	}
	respondList(c, types, total, page, pageSize, paginated)
}

func UploadImagingReport(c *gin.Context) {
	file, header, err := c.Request.FormFile("file")
	if err != nil {
		badRequest(c, "文件上传失败")
		return
	}
	defer file.Close()
	defer cleanupMultipart(c)

	if header.Size <= 0 || header.Size > appconst.MaxUploadSize {
		badRequest(c, "文件大小无效或超过上限")
		return
	}
	if err := validateUploadFileType(header.Filename, header.Header.Get("Content-Type")); err != nil {
		badRequest(c, err.Error())
		return
	}

	subjectID, err := strconv.ParseInt(c.PostForm("subject_id"), 10, 64)
	if err != nil || subjectID <= 0 {
		badRequest(c, "subject_id 无效")
		return
	}
	var hospitalID int64
	if s := c.PostForm("hospital_id"); s != "" {
		hospitalID, err = strconv.ParseInt(s, 10, 64)
		if err != nil || hospitalID < 0 {
			badRequest(c, "hospital_id 无效")
			return
		}
	}
	sampleDate := c.PostForm("sample_date")
	if sampleDate != "" && !isValidDate(sampleDate) {
		badRequest(c, "sample_date 必须为有效的 YYYY-MM-DD 日期")
		return
	}
	reportType := c.PostForm("report_type")
	if reportType == "" {
		reportType = "OTHER"
	}
	if !imagingReportTypes[reportType] {
		badRequest(c, "report_type 无效")
		return
	}
	if exists, err := subjectExists(subjectID); err != nil {
		serverError(c, err)
		return
	} else if !exists {
		badRequest(c, "指定的受检者不存在")
		return
	}
	if hospitalID > 0 {
		if exists, err := hospitalExists(hospitalID); err != nil {
			serverError(c, err)
			return
		} else if !exists {
			badRequest(c, "指定的医院不存在")
			return
		}
	}
	if !checkOCRQuotaAvailable(c) {
		return
	}

	fileBytes, err := readLimited(file, appconst.MaxUploadSize)
	if err != nil {
		badRequest(c, "读取文件失败或文件超过大小上限")
		return
	}
	ext := strings.ToLower(filepath.Ext(header.Filename))
	if err := validateFileMagicBytes(fileBytes, ext); err != nil {
		badRequest(c, err.Error())
		return
	}
	if ext == ".jpeg" {
		ext = ".jpg"
	}

	hash := md5.Sum(fileBytes)
	fileMD5 := hex.EncodeToString(hash[:])

	if !handleDuplicateMD5(c, imagingReportsTable, fileMD5, subjectID) {
		return
	}

	cfg, err := config.Load()
	if err != nil {
		serverError(c, err)
		return
	}
	filePath, err := saveUploadFile(cfg.UploadDir, fileMD5, ext, fileBytes)
	if err != nil {
		serverError(c, err)
		return
	}

	var hospID interface{} = nil
	if hospitalID > 0 {
		hospID = hospitalID
	}

	result, err := database.DB.Exec(
		`INSERT INTO imaging_reports (subject_id, hospital_id, report_type, sample_date, file_path, file_md5, ocr_status) VALUES (?, ?, ?, ?, ?, ?, 'processing')`,
		subjectID, hospID, reportType, sampleDate, filePath, fileMD5,
	)
	if err != nil {
		removeUploadFile(filePath)
		serverError(c, err)
		return
	}
	reportID, _ := result.LastInsertId()

	if !BeginOCRTask() {
		_, _ = database.DB.Exec(`UPDATE imaging_reports SET ocr_status = 'failed' WHERE id = ?`, reportID)
		c.JSON(http.StatusServiceUnavailable, models.Error("服务正在关停，请稍后再试"))
		return
	}
	go func() {
		defer EndOCRTask()
		runImagingOCR(reportID, fileBytes, cfg, true)
	}()

	c.JSON(http.StatusCreated, models.Success(models.ImagingUploadResponse{
		ReportID: reportID,
		FileMD5:  fileMD5,
		Status:   "processing",
	}))
}

// runImagingOCR recognizes an imaging report and writes parsed fields back
// only while the report is still processing. When keepSampleDate is true
// an OCR-extracted date does not overwrite a user-supplied one.
func runImagingOCR(reportID int64, fileBytes []byte, cfg *config.Config, keepSampleDate bool) {
	fail := func(reason string) {
		if _, err := database.DB.Exec(
			`UPDATE imaging_reports SET ocr_status = 'failed', updated_at = datetime('now')
			 WHERE id = ? AND ocr_status = 'processing'`, reportID,
		); err != nil {
			log.Printf("[imaging] 更新状态失败: reportID=%d err=%v", reportID, err)
		}
		services.LogAction("imaging_ocr_failed", "影像OCR失败", "imaging_report", reportID, gin.H{"error": reason})
	}

	AcquireOCRSlot(0)
	defer ReleaseOCRSlot()

	reserved, err := reserveOCRQuota()
	if err != nil {
		log.Printf("[imaging] 配额预留失败: reportID=%d err=%v", reportID, err)
		fail("OCR 配额检查失败")
		return
	}
	if !reserved {
		fail("本月 OCR 配额已用完")
		return
	}

	ocrResults, err := services.Recognize(fileBytes, cfg)
	finishOCRQuota(err == nil)
	if err != nil {
		log.Printf("[imaging] 识别失败: reportID=%d err=%v", reportID, err)
		fail("OCR 识别失败")
		return
	}
	if len(ocrResults) == 0 {
		fail("OCR 未识别到任何文字内容")
		return
	}

	ocrJSON, err := json.Marshal(ocrResults)
	if err != nil {
		log.Printf("[imaging] 序列化OCR结果失败: reportID=%d err=%v", reportID, err)
		fail("OCR 结果序列化失败")
		return
	}

	parsed := services.ParseImagingReport(ocrResults)
	sampleDate := parsed.SampleDate
	if !isValidDate(sampleDate) {
		sampleDate = ""
	}

	// 空解析字段不覆盖已有值；状态条件保证不覆盖用户已确认/删除的报告。
	_, err = database.DB.Exec(
		`UPDATE imaging_reports SET
			exam_item_name = COALESCE(NULLIF(?, ''), exam_item_name),
			inspect_no = COALESCE(NULLIF(?, ''), inspect_no),
			sample_date = CASE WHEN ? = 1 AND sample_date != '' THEN sample_date
			                   ELSE COALESCE(NULLIF(?, ''), sample_date) END,
			exam_site = COALESCE(NULLIF(?, ''), exam_site),
			exam_description = COALESCE(NULLIF(?, ''), exam_description),
			diagnosis_result = COALESCE(NULLIF(?, ''), diagnosis_result),
			ocr_raw_json = ?, ocr_status = 'review', updated_at = datetime('now')
		 WHERE id = ? AND ocr_status = 'processing'`,
		parsed.ExamItemName, parsed.InspectNo,
		boolToInt(keepSampleDate), sampleDate,
		parsed.ExamSite, parsed.ExamDescription, parsed.DiagnosisResult,
		string(ocrJSON), reportID,
	)
	if err != nil {
		log.Printf("[imaging] 更新影像报告失败: reportID=%d err=%v", reportID, err)
		fail("写入 OCR 结果失败")
		return
	}

	services.LogAction("imaging_upload", "影像上传", "imaging_report", reportID, nil)
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func ListImagingExamItems(c *gin.Context) {
	page, pageSize, paginated, ok := parsePagination(c)
	if !ok {
		return
	}
	query := `SELECT DISTINCT exam_item_name FROM imaging_reports WHERE exam_item_name != '' ORDER BY exam_item_name`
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

	items := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			serverError(c, err)
			return
		}
		items = append(items, name)
	}
	if err := rows.Err(); err != nil {
		serverError(c, err)
		return
	}
	respondList(c, items, total, page, pageSize, paginated)
}

func ListImagingReports(c *gin.Context) {
	subjectID, ok := parseQueryID(c, "subject_id", false)
	if !ok {
		return
	}
	hospitalID, ok := parseQueryID(c, "hospital_id", false)
	if !ok {
		return
	}
	reportType := c.Query("report_type")
	examItemName := c.Query("exam_item_name")
	ocrStatus := c.Query("ocr_status")
	startDate := c.Query("start_date")
	endDate := c.Query("end_date")
	sortBy := c.Query("sort_by")
	sortOrder := c.Query("sort_order")

	if reportType != "" && !imagingReportTypes[reportType] {
		badRequest(c, "report_type 参数无效")
		return
	}
	switch ocrStatus {
	case "", "pending", "processing", "review", "imported", "failed":
	default:
		badRequest(c, "ocr_status 参数无效")
		return
	}
	if startDate != "" && !isValidDate(startDate) {
		badRequest(c, "start_date 必须为有效的 YYYY-MM-DD 日期")
		return
	}
	if endDate != "" && !isValidDate(endDate) {
		badRequest(c, "end_date 必须为有效的 YYYY-MM-DD 日期")
		return
	}
	page, pageSize, paginated, ok := parsePagination(c)
	if !ok {
		return
	}

	// 列表不回传 ocr_raw_json 大字段。
	query := `SELECT ir.id, ir.subject_id, ir.hospital_id, ir.report_type, COALESCE(ir.exam_item_name,''), COALESCE(ir.inspect_no,''),
		ir.sample_date, COALESCE(ir.exam_site,''), COALESCE(ir.exam_description,''), COALESCE(ir.diagnosis_result,''),
		ir.file_path, ir.file_md5, ir.ocr_status, COALESCE(ir.thumbnail_path,''), ir.created_at, COALESCE(ir.updated_at,''),
		COALESCE(h.name, '') as hospital_name,
		COALESCE(s.name,'') as subject_name
		FROM imaging_reports ir
		LEFT JOIN hospitals h ON h.id = ir.hospital_id
		LEFT JOIN subjects s ON s.id = ir.subject_id`
	args := []interface{}{}
	conditions := []string{}

	if subjectID > 0 {
		conditions = append(conditions, "ir.subject_id = ?")
		args = append(args, subjectID)
	}
	if hospitalID > 0 {
		conditions = append(conditions, "ir.hospital_id = ?")
		args = append(args, hospitalID)
	}
	if reportType != "" {
		conditions = append(conditions, "ir.report_type = ?")
		args = append(args, reportType)
	}
	if examItemName != "" {
		conditions = append(conditions, "ir.exam_item_name = ?")
		args = append(args, examItemName)
	}
	if ocrStatus != "" {
		conditions = append(conditions, "ir.ocr_status = ?")
		args = append(args, ocrStatus)
	}
	if startDate != "" {
		conditions = append(conditions, "ir.sample_date >= ?")
		args = append(args, startDate)
	}
	if endDate != "" {
		conditions = append(conditions, "ir.sample_date <= ?")
		args = append(args, endDate)
	}

	if len(conditions) > 0 {
		query += " WHERE " + strings.Join(conditions, " AND ")
	}

	// 排序：白名单校验，防止 SQL 注入；非法值直接 400。
	allowedSort := map[string]bool{
		"sample_date":    true,
		"exam_item_name": true,
		"exam_site":      true,
		"ocr_status":     true,
	}
	if sortBy != "" {
		if !allowedSort[sortBy] {
			badRequest(c, "sort_by 参数无效")
			return
		}
		switch strings.ToLower(sortOrder) {
		case "", "desc":
			sortOrder = "DESC"
		case "asc":
			sortOrder = "ASC"
		default:
			badRequest(c, "sort_order 参数无效")
			return
		}
		query += " ORDER BY ir." + sortBy + " " + sortOrder
	} else {
		if sortOrder != "" && !strings.EqualFold(sortOrder, "asc") && !strings.EqualFold(sortOrder, "desc") {
			badRequest(c, "sort_order 参数无效")
			return
		}
		query += " ORDER BY ir.sample_date DESC, ir.created_at DESC"
	}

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

	reports := []models.ImagingReport{}
	for rows.Next() {
		var r models.ImagingReport
		var hospID sql.NullInt64
		if err := rows.Scan(
			&r.ID, &r.SubjectID, &hospID, &r.ReportType, &r.ExamItemName, &r.InspectNo,
			&r.SampleDate, &r.ExamSite, &r.ExamDescription,
			&r.DiagnosisResult, &r.FilePath, &r.FileMD5, &r.OCRStatus, &r.ThumbnailPath,
			&r.CreatedAt, &r.UpdatedAt, &r.HospitalName, &r.SubjectName,
		); err != nil {
			serverError(c, err)
			return
		}
		if hospID.Valid {
			r.HospitalID = &hospID.Int64
		}
		reports = append(reports, r)
	}
	if err := rows.Err(); err != nil {
		serverError(c, err)
		return
	}
	respondList(c, reports, total, page, pageSize, paginated)
}

func GetImagingReport(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}

	var r models.ImagingReport
	var hospID sql.NullInt64
	err := database.DB.QueryRow(
		`SELECT ir.id, ir.subject_id, ir.hospital_id, ir.report_type, COALESCE(ir.exam_item_name,''), COALESCE(ir.inspect_no,''),
		ir.sample_date, COALESCE(ir.exam_site,''), COALESCE(ir.exam_description,''), COALESCE(ir.diagnosis_result,''),
		ir.file_path, ir.file_md5, ir.ocr_status, COALESCE(ir.thumbnail_path,''), ir.created_at, COALESCE(ir.updated_at,''),
		COALESCE(h.name, '') as hospital_name,
		COALESCE(s.name,'') as subject_name
		FROM imaging_reports ir
		LEFT JOIN hospitals h ON h.id = ir.hospital_id
		LEFT JOIN subjects s ON s.id = ir.subject_id
		WHERE ir.id = ?`, id,
	).Scan(
		&r.ID, &r.SubjectID, &hospID, &r.ReportType, &r.ExamItemName, &r.InspectNo,
		&r.SampleDate, &r.ExamSite, &r.ExamDescription,
		&r.DiagnosisResult, &r.FilePath, &r.FileMD5, &r.OCRStatus, &r.ThumbnailPath,
		&r.CreatedAt, &r.UpdatedAt, &r.HospitalName, &r.SubjectName,
	)
	if errors.Is(err, sql.ErrNoRows) {
		notFound(c, "影像报告未找到")
		return
	}
	if err != nil {
		serverError(c, err)
		return
	}
	if hospID.Valid {
		r.HospitalID = &hospID.Int64
	}

	c.JSON(http.StatusOK, models.Success(r))
}

// GetImagingOCRBlocks returns the raw OCR block data for an imaging report.
func GetImagingOCRBlocks(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}

	var rawJSON string
	err := database.DB.QueryRow(`SELECT COALESCE(ocr_raw_json,'') FROM imaging_reports WHERE id = ?`, id).Scan(&rawJSON)
	if errors.Is(err, sql.ErrNoRows) {
		notFound(c, "报告未找到")
		return
	}
	if err != nil {
		serverError(c, err)
		return
	}
	if rawJSON == "" {
		c.JSON(http.StatusOK, models.Success(gin.H{
			"blocks": []interface{}{},
		}))
		return
	}

	var blocks []services.OCRResult
	if err := json.Unmarshal([]byte(rawJSON), &blocks); err != nil {
		serverError(c, err)
		return
	}

	c.JSON(http.StatusOK, models.Success(gin.H{
		"blocks": blocks,
	}))
}

// ApplyImagingMapping applies a user-defined field mapping to an imaging
// report. Empty parsed fields never overwrite existing (manual) values,
// and imported/processing reports are protected.
func ApplyImagingMapping(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}

	var cfg models.ImagingMappingConfig
	if !bindJSON(c, &cfg) {
		return
	}

	if _, ok := guardReportState(c, imagingReportsTable, id, "review", "failed", "pending"); !ok {
		return
	}

	var rawJSON string
	err := database.DB.QueryRow(`SELECT COALESCE(ocr_raw_json,'') FROM imaging_reports WHERE id = ?`, id).Scan(&rawJSON)
	if errors.Is(err, sql.ErrNoRows) {
		notFound(c, "报告未找到")
		return
	}
	if err != nil {
		serverError(c, err)
		return
	}
	if rawJSON == "" {
		badRequest(c, "报告暂无OCR数据")
		return
	}

	var blocks []services.OCRResult
	if err := json.Unmarshal([]byte(rawJSON), &blocks); err != nil {
		serverError(c, err)
		return
	}

	parsed := services.ParseImagingReportWithMapping(blocks, cfg)
	sampleDate := parsed.SampleDate
	if !isValidDate(sampleDate) {
		sampleDate = ""
	}

	cfgJSON, err := json.Marshal(cfg)
	if err != nil {
		serverError(c, err)
		return
	}
	result, err := database.DB.Exec(
		`UPDATE imaging_reports SET
			exam_item_name = COALESCE(NULLIF(?, ''), exam_item_name),
			inspect_no = COALESCE(NULLIF(?, ''), inspect_no),
			sample_date = COALESCE(NULLIF(?, ''), sample_date),
			exam_site = COALESCE(NULLIF(?, ''), exam_site),
			exam_description = COALESCE(NULLIF(?, ''), exam_description),
			diagnosis_result = COALESCE(NULLIF(?, ''), diagnosis_result),
			mapping_config_json = ?, ocr_status = 'review', updated_at = datetime('now')
		 WHERE id = ? AND ocr_status IN ('review','failed','pending')`,
		parsed.ExamItemName, parsed.InspectNo, sampleDate,
		parsed.ExamSite, parsed.ExamDescription, parsed.DiagnosisResult,
		string(cfgJSON), id,
	)
	if err != nil {
		serverError(c, err)
		return
	}
	if n, _ := result.RowsAffected(); n == 0 {
		conflict(c, "报告状态已变化，请刷新后重试")
		return
	}

	services.LogAction("apply_imaging_mapping", "应用影像映射", "imaging_report", id, nil)
	c.JSON(http.StatusOK, models.Success(parsed))
}

// GetImagingMappingTemplate returns the imaging mapping template for a hospital.
func GetImagingMappingTemplate(c *gin.Context) {
	hospitalID, ok := parseIDParam(c, "id")
	if !ok {
		return
	}

	cfgJSON, found, err := getMappingTemplate(hospitalID, "imaging_mapping")
	if err != nil {
		serverError(c, err)
		return
	}
	if !found || cfgJSON == "" || cfgJSON == "{}" {
		c.JSON(http.StatusOK, models.Success(nil))
		return
	}

	var cfg models.ImagingMappingConfig
	if err := json.Unmarshal([]byte(cfgJSON), &cfg); err != nil {
		serverError(c, err)
		return
	}
	c.JSON(http.StatusOK, models.Success(cfg))
}

// SaveImagingMappingTemplate saves an imaging mapping as a hospital template.
func SaveImagingMappingTemplate(c *gin.Context) {
	hospitalID, ok := parseIDParam(c, "id")
	if !ok {
		return
	}

	var body struct {
		Name   string                      `json:"name"`
		Config models.ImagingMappingConfig `json:"config"`
	}
	if !bindJSON(c, &body) {
		return
	}
	if exists, err := hospitalExists(hospitalID); err != nil {
		serverError(c, err)
		return
	} else if !exists {
		notFound(c, "医院未找到")
		return
	}

	cfgJSON, err := json.Marshal(body.Config)
	if err != nil {
		serverError(c, err)
		return
	}
	ruleName := strings.TrimSpace(body.Name)
	if ruleName == "" {
		ruleName = "default"
	}

	id, err := saveMappingTemplate(hospitalID, "imaging_mapping", ruleName, string(cfgJSON))
	if err != nil {
		serverError(c, err)
		return
	}
	services.LogAction("save_imaging_mapping_template", "保存影像映射模板", "hospital", hospitalID, nil)
	c.JSON(http.StatusOK, models.Success(gin.H{"id": id}))
}

func UpdateImagingReport(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}

	var req struct {
		ExamItemName    string `json:"exam_item_name"`
		InspectNo       string `json:"inspect_no"`
		ExamSite        string `json:"exam_site"`
		ExamDescription string `json:"exam_description"`
		DiagnosisResult string `json:"diagnosis_result"`
		ReportType      string `json:"report_type"`
		HospitalID      *int64 `json:"hospital_id"`
		SampleDate      string `json:"sample_date"`
	}
	if !bindJSON(c, &req) {
		return
	}
	if req.ReportType != "" && !imagingReportTypes[req.ReportType] {
		badRequest(c, "report_type 无效")
		return
	}
	if req.SampleDate != "" && !isValidDate(req.SampleDate) {
		badRequest(c, "sample_date 必须为有效的 YYYY-MM-DD 日期")
		return
	}

	hospID := req.HospitalID
	if hospID != nil && *hospID == 0 {
		hospID = nil
	}
	if hospID != nil {
		if *hospID < 0 {
			badRequest(c, "hospital_id 无效")
			return
		}
		if exists, err := hospitalExists(*hospID); err != nil {
			serverError(c, err)
			return
		} else if !exists {
			badRequest(c, "指定的医院不存在")
			return
		}
	}

	result, err := database.DB.Exec(
		`UPDATE imaging_reports SET
		exam_item_name=?, inspect_no=?,
		exam_site=?, exam_description=?, diagnosis_result=?,
		report_type=COALESCE(NULLIF(?, ''), report_type),
		hospital_id=?, sample_date=COALESCE(NULLIF(?, ''), sample_date),
		updated_at=datetime('now')
		WHERE id=?`,
		req.ExamItemName, req.InspectNo,
		req.ExamSite, req.ExamDescription, req.DiagnosisResult,
		req.ReportType, hospID, req.SampleDate, id,
	)
	if err != nil {
		serverError(c, err)
		return
	}
	if n, _ := result.RowsAffected(); n == 0 {
		notFound(c, "影像报告未找到")
		return
	}
	services.LogAction("update", "更新影像报告", "imaging_report", id, nil)
	c.JSON(http.StatusOK, models.Success(nil))
}

func DeleteImagingReport(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}

	var filePath, thumbnailPath, status string
	err := database.DB.QueryRow(
		`SELECT file_path, COALESCE(thumbnail_path,''), ocr_status FROM imaging_reports WHERE id = ?`, id,
	).Scan(&filePath, &thumbnailPath, &status)
	if errors.Is(err, sql.ErrNoRows) {
		notFound(c, "影像报告未找到")
		return
	}
	if err != nil {
		serverError(c, err)
		return
	}
	if status == "processing" {
		conflict(c, "报告正在 OCR 处理中，请稍后再删除")
		return
	}

	result, err := database.DB.Exec(
		`DELETE FROM imaging_reports WHERE id = ? AND ocr_status != 'processing'`, id)
	if err != nil {
		serverError(c, err)
		return
	}
	if n, _ := result.RowsAffected(); n == 0 {
		conflict(c, "报告状态已变化，请刷新后重试")
		return
	}
	// 只删上传目录内的文件（removeUploadFile 内部校验路径）。
	removeUploadFile(filePath)
	removeUploadFile(thumbnailPath)

	services.LogAction("delete", "删除影像报告", "imaging_report", id, nil)
	c.JSON(http.StatusOK, models.Success(nil))
}

func GetImagingReportImage(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}

	var filePath string
	err := database.DB.QueryRow(`SELECT file_path FROM imaging_reports WHERE id = ?`, id).Scan(&filePath)
	if errors.Is(err, sql.ErrNoRows) {
		notFound(c, "影像报告未找到")
		return
	}
	if err != nil {
		serverError(c, err)
		return
	}
	serveUploadFile(c, filePath)
}

// finalizeImagingReport confirms/imports a reviewed imaging report.
func finalizeImagingReport(c *gin.Context, action, actionLabel string, withStatus bool) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	if _, ok := guardReportState(c, imagingReportsTable, id, "review"); !ok {
		return
	}

	result, err := database.DB.Exec(
		`UPDATE imaging_reports SET ocr_status = 'imported', updated_at = datetime('now')
		 WHERE id = ? AND ocr_status = 'review'`, id)
	if err != nil {
		serverError(c, err)
		return
	}
	if n, _ := result.RowsAffected(); n == 0 {
		conflict(c, "报告状态已变化，请刷新后重试")
		return
	}

	services.LogAction(action, actionLabel, "imaging_report", id, nil)
	if withStatus {
		c.JSON(http.StatusOK, models.Success(gin.H{"status": "imported"}))
		return
	}
	c.JSON(http.StatusOK, models.Success(nil))
}

func ConfirmImagingReport(c *gin.Context) {
	finalizeImagingReport(c, "imaging_confirm", "确认影像报告", false)
}

func ImportImagingReport(c *gin.Context) {
	finalizeImagingReport(c, "imaging_import", "导入影像报告", true)
}

// ReOCRImagingReport re-runs OCR on an imaging report in the background.
// Imported reports are protected from being overwritten.
func ReOCRImagingReport(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}

	unlock := lockReport(imagingReportsTable, id)
	defer unlock()

	if _, ok := guardReportState(c, imagingReportsTable, id, "review", "failed", "pending"); !ok {
		return
	}

	var filePath string
	err := database.DB.QueryRow(`SELECT file_path FROM imaging_reports WHERE id = ?`, id).Scan(&filePath)
	if errors.Is(err, sql.ErrNoRows) {
		notFound(c, "影像报告未找到")
		return
	}
	if err != nil {
		serverError(c, err)
		return
	}
	if !validateFilePath(filePath) {
		c.JSON(http.StatusForbidden, models.Error("非法文件路径"))
		return
	}
	info, err := os.Stat(filePath)
	if err != nil || info.IsDir() || info.Size() > appconst.MaxUploadSize {
		badRequest(c, "原始文件不存在或超过大小上限")
		return
	}
	if !checkOCRQuotaAvailable(c) {
		return
	}

	cfg, err := config.Load()
	if err != nil {
		serverError(c, err)
		return
	}

	// 状态 CAS 置 processing，之后后台任务回写都带 processing 条件。
	res, err := database.DB.Exec(
		`UPDATE imaging_reports SET ocr_status = 'processing', updated_at = datetime('now')
		 WHERE id = ? AND ocr_status IN ('review','failed','pending')`, id)
	if err != nil {
		serverError(c, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		conflict(c, "报告状态已变化，请刷新后重试")
		return
	}

	if !BeginOCRTask() {
		_, _ = database.DB.Exec(
			`UPDATE imaging_reports SET ocr_status = 'failed' WHERE id = ? AND ocr_status = 'processing'`, id)
		c.JSON(http.StatusServiceUnavailable, models.Error("服务正在关停，请稍后再试"))
		return
	}
	go func() {
		defer EndOCRTask()
		f, err := os.Open(filePath)
		if err != nil {
			log.Printf("[imaging] 读取文件失败: reportID=%d err=%v", id, err)
			_, _ = database.DB.Exec(
				`UPDATE imaging_reports SET ocr_status = 'failed' WHERE id = ? AND ocr_status = 'processing'`, id)
			return
		}
		fileBytes, err := readLimited(f, appconst.MaxUploadSize)
		f.Close()
		if err != nil {
			log.Printf("[imaging] 读取文件失败: reportID=%d err=%v", id, err)
			_, _ = database.DB.Exec(
				`UPDATE imaging_reports SET ocr_status = 'failed' WHERE id = ? AND ocr_status = 'processing'`, id)
			return
		}
		runImagingOCR(id, fileBytes, cfg, false)
	}()

	services.LogAction("imaging_re_ocr", "影像重新识别", "imaging_report", id, nil)
	c.JSON(http.StatusOK, models.Success(gin.H{"status": "processing"}))
}
