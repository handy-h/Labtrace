package handlers

import (
	"crypto/md5"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"labtrace/internal/appconst"
	"labtrace/internal/config"
	"labtrace/internal/database"
	"labtrace/internal/models"
	"labtrace/internal/services"

	"github.com/gin-gonic/gin"
)

// Upload handles file upload and triggers OCR recognition.
func Upload(c *gin.Context) {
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

	// 表单字段先校验，再落盘，避免脏数据入库后靠 FK/CHECK 报错。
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

	if !handleDuplicateMD5(c, labReportsTable, fileMD5, subjectID) {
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
		`INSERT INTO lab_reports (subject_id, hospital_id, sample_date, file_path, file_md5, ocr_status) VALUES (?, ?, ?, ?, ?, 'processing')`,
		subjectID, hospID, sampleDate, filePath, fileMD5,
	)
	if err != nil {
		removeUploadFile(filePath)
		serverError(c, err)
		return
	}
	reportID, _ := result.LastInsertId()

	if !BeginOCRTask() {
		// 服务关停中：不启动 OCR，报告置 failed 以便重传/删除。
		_, _ = database.DB.Exec(`UPDATE lab_reports SET ocr_status = 'failed' WHERE id = ?`, reportID)
		c.JSON(http.StatusServiceUnavailable, models.Error("服务正在关停，请稍后再试"))
		return
	}
	go func() {
		defer EndOCRTask()
		runLabOCR(reportID, fileBytes, cfg)
	}()

	c.JSON(http.StatusCreated, models.Success(gin.H{
		"report_id": reportID,
		"file_md5":  fileMD5,
		"status":    "processing",
	}))
}

// runLabOCR performs OCR for a freshly uploaded lab report and writes the
// results back only while the report is still in processing state, so a
// user action taken meanwhile is never overwritten.
func runLabOCR(reportID int64, fileBytes []byte, cfg *config.Config) {
	fail := func(reason string) {
		if _, err := database.DB.Exec(
			`UPDATE lab_reports SET ocr_status = 'failed' WHERE id = ? AND ocr_status = 'processing'`, reportID,
		); err != nil {
			log.Printf("[ocr] 更新报告状态失败: reportID=%d err=%v", reportID, err)
		}
		services.LogAction("ocr_failed", "OCR失败", "lab_report", reportID, gin.H{"error": reason})
	}

	if !AcquireOCRSlot(0) {
		fail("OCR 并发槽获取失败")
		return
	}
	defer ReleaseOCRSlot()

	reserved, err := reserveOCRQuota()
	if err != nil {
		log.Printf("[ocr] 配额预留失败: reportID=%d err=%v", reportID, err)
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
		log.Printf("[ocr] 识别失败: reportID=%d err=%v", reportID, err)
		fail("OCR 识别失败")
		return
	}
	if len(ocrResults) == 0 {
		fail("OCR 未识别到任何文字内容")
		return
	}

	ocrJSON, err := json.Marshal(ocrResults)
	if err != nil {
		log.Printf("[ocr] 序列化OCR结果失败: reportID=%d err=%v", reportID, err)
		fail("OCR 结果序列化失败")
		return
	}

	parsedItems := services.ParseLabResults(ocrResults)

	// 条目、分类、原始 JSON 与状态在同一事务内落库；
	// 事务内先确认状态仍为 processing，否则放弃回写。
	tx, err := database.DB.Begin()
	if err != nil {
		log.Printf("[ocr] 开启事务失败: reportID=%d err=%v", reportID, err)
		tx.Rollback()
		fail("写入 OCR 结果失败")
		return
	}
	defer tx.Rollback()

	var status string
	if err := tx.QueryRow(`SELECT ocr_status FROM lab_reports WHERE id = ?`, reportID).Scan(&status); err != nil {
		log.Printf("[ocr] 查询报告状态失败: reportID=%d err=%v", reportID, err)
		return
	}
	if status != "processing" {
		log.Printf("[ocr] 报告状态已变为 %s，放弃 OCR 回写: reportID=%d", status, reportID)
		return
	}

	inserted := 0
	if len(parsedItems) > 0 {
		for _, item := range parsedItems {
			value := services.NormalizeQualitative(item.Value)
			normValue, normUnit := computeNormalized(tx, nil, value, item.Unit)
			if _, err := tx.Exec(
				`INSERT INTO report_items (report_id, test_item_name, original_value, original_unit, normalized_value, normalized_unit, confidence, ocr_bbox, ref_interval_text, row_notes, category) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				reportID, item.Name, value, item.Unit, normValue, normUnit, item.Confidence, item.BBox, item.Range, item.RowText, item.Category,
			); err != nil {
				log.Printf("[ocr] 插入报告项失败: reportID=%d err=%v", reportID, err)
				tx.Rollback()
				fail("写入 OCR 结果失败")
				return
			}
			inserted++
		}
	} else {
		// Fallback: insert raw OCR blocks as individual items
		for _, r := range ocrResults {
			value := services.NormalizeQualitative(r.Text)
			if _, err := tx.Exec(
				`INSERT INTO report_items (report_id, original_value, confidence, ocr_bbox) VALUES (?, ?, ?, ?)`,
				reportID, value, int(r.Confidence), fmt.Sprintf(`{"x":%d,"y":%d,"w":%d,"h":%d}`, r.Left, r.Top, r.Width, r.Height),
			); err != nil {
				log.Printf("[ocr] 插入原始OCR块失败: reportID=%d err=%v", reportID, err)
				tx.Rollback()
				fail("写入 OCR 结果失败")
				return
			}
			inserted++
		}
	}
	if inserted == 0 {
		tx.Rollback()
		fail("OCR 未解析出任何条目")
		return
	}

	catSet := make(map[string]bool)
	for _, item := range parsedItems {
		if item.Category != "" {
			catSet[item.Category] = true
		}
	}
	cats := make([]string, 0, len(catSet))
	for cat := range catSet {
		cats = append(cats, cat)
	}
	sort.Strings(cats)

	if _, err := tx.Exec(
		`UPDATE lab_reports SET ocr_raw_json = ?, categories = ?, ocr_status = 'review'
		 WHERE id = ? AND ocr_status = 'processing'`,
		string(ocrJSON), strings.Join(cats, ","), reportID,
	); err != nil {
		log.Printf("[ocr] 更新报告失败: reportID=%d err=%v", reportID, err)
		tx.Rollback()
		fail("写入 OCR 结果失败")
		return
	}
	if err := tx.Commit(); err != nil {
		log.Printf("[ocr] 提交事务失败: reportID=%d err=%v", reportID, err)
		tx.Rollback()
		fail("写入 OCR 结果失败")
		return
	}

	services.LogAction("ocr_upload", "OCR上传", "lab_report", reportID, gin.H{"item_count": inserted})
}

// GetReportImage serves the original file for a report.
func GetReportImage(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}

	var filePath string
	err := database.DB.QueryRow(`SELECT file_path FROM lab_reports WHERE id = ?`, id).Scan(&filePath)
	if errors.Is(err, sql.ErrNoRows) {
		notFound(c, "报告未找到")
		return
	}
	if err != nil {
		serverError(c, err)
		return
	}
	serveUploadFile(c, filePath)
}

// GetOCRBlocks returns the raw OCR block data for a report (used by the mapping wizard).
func GetOCRBlocks(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}

	var rawJSON string
	err := database.DB.QueryRow(`SELECT COALESCE(ocr_raw_json,'') FROM lab_reports WHERE id = ?`, id).Scan(&rawJSON)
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
			"blocks":      []interface{}{},
			"auto_region": services.TableRegion{Page: -1},
		}))
		return
	}

	var blocks []services.OCRResult
	if err := json.Unmarshal([]byte(rawJSON), &blocks); err != nil {
		serverError(c, err)
		return
	}

	autoRegion := services.AutoDetectTableRegion(blocks)
	c.JSON(http.StatusOK, models.Success(gin.H{
		"blocks":      blocks,
		"auto_region": autoRegion,
	}))
}

// ApplyColumnMapping re-parses a report using a user-defined column mapping.
// Imported/processing reports are protected: their items are never deleted.
func ApplyColumnMapping(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}

	var cfg services.ColumnMappingConfig
	if !bindJSON(c, &cfg) {
		return
	}
	if cfg.SampleDate != "" && !isValidDate(cfg.SampleDate) {
		badRequest(c, "sample_date 必须为有效的 YYYY-MM-DD 日期")
		return
	}

	if _, ok := guardReportState(c, labReportsTable, id, "review", "failed", "pending"); !ok {
		return
	}

	var rawJSON, sampleDate string
	err := database.DB.QueryRow(
		`SELECT COALESCE(ocr_raw_json,''), sample_date FROM lab_reports WHERE id = ?`, id,
	).Scan(&rawJSON, &sampleDate)
	if errors.Is(err, sql.ErrNoRows) {
		notFound(c, "报告未找到")
		return
	}
	if err != nil {
		serverError(c, err)
		return
	}
	if rawJSON == "" {
		badRequest(c, "该报告尚无OCR数据，请先完成OCR识别")
		return
	}

	var blocks []services.OCRResult
	if err := json.Unmarshal([]byte(rawJSON), &blocks); err != nil {
		serverError(c, err)
		return
	}

	parsedItems := services.ParseLabResultsWithMapping(blocks, cfg)
	if len(parsedItems) == 0 {
		// 解析为空时绝不清空已有条目。
		badRequest(c, "按当前列映射未解析出任何条目，已保留原有数据")
		return
	}

	mappingJSON, err := services.MarshalColumnMappingConfig(cfg)
	if err != nil {
		serverError(c, err)
		return
	}

	tx, err := database.DB.Begin()
	if err != nil {
		serverError(c, err)
		return
	}
	defer tx.Rollback()

	if cfg.SampleDate != "" && cfg.SampleDate != sampleDate {
		if _, err := tx.Exec(`UPDATE lab_reports SET sample_date = ? WHERE id = ?`, cfg.SampleDate, id); err != nil {
			serverError(c, err)
			return
		}
	}
	if _, err := tx.Exec(`UPDATE lab_reports SET column_mapping_json = ? WHERE id = ?`, mappingJSON, id); err != nil {
		serverError(c, err)
		return
	}
	if _, err := tx.Exec(`DELETE FROM report_items WHERE report_id = ?`, id); err != nil {
		serverError(c, err)
		return
	}

	for _, item := range parsedItems {
		normValue, normUnit := computeNormalized(tx, nil, item.Value, item.Unit)
		if _, err := tx.Exec(
			`INSERT INTO report_items (report_id, test_item_name, original_value, original_unit, normalized_value, normalized_unit, confidence, ocr_bbox, ref_interval_text, row_notes, category) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, item.Name, item.Value, item.Unit, normValue, normUnit, item.Confidence, item.BBox, item.Range, item.RowText, item.Category,
		); err != nil {
			serverError(c, err)
			return
		}
	}

	categorySet := make(map[string]bool)
	for _, item := range parsedItems {
		if item.Category != "" {
			categorySet[item.Category] = true
		}
	}
	cats := make([]string, 0, len(categorySet))
	for cat := range categorySet {
		cats = append(cats, cat)
	}
	sort.Strings(cats)
	// 无分类时清空旧 categories，不残留上一版解析的分类。
	if _, err := tx.Exec(
		`UPDATE lab_reports SET categories = ?, ocr_status = 'review' WHERE id = ?`,
		strings.Join(cats, ","), id,
	); err != nil {
		serverError(c, err)
		return
	}

	if err := tx.Commit(); err != nil {
		serverError(c, err)
		return
	}

	services.LogAction("apply_column_mapping", "应用列映射", "lab_report", id, gin.H{"item_count": len(parsedItems)})

	// 事务已提交；回查失败不能返回 500 误导客户端重试（重试会删条目重插）。
	items, err := loadReportItems(id)
	if err != nil {
		log.Printf("[ocr] 列映射提交后回查失败: reportID=%d err=%v", id, err)
		c.JSON(http.StatusOK, models.Success(gin.H{
			"report_id":  id,
			"items":      []models.ReportItem{},
			"item_count": len(parsedItems),
		}))
		return
	}

	c.JSON(http.StatusOK, models.Success(gin.H{
		"report_id":  id,
		"items":      items,
		"item_count": len(items),
	}))
}

// --- Hospital mapping templates ---
//
// Lab templates live in hospital_rules with rule_type='lab_mapping';
// imaging templates use rule_type='imaging_mapping'. The two must never
// read or overwrite each other's rows.

// getMappingTemplate returns the newest template row of the given type.
// found=false means no template saved yet (not an error).
func getMappingTemplate(hospitalID int64, ruleType string) (string, bool, error) {
	var colMappings string
	err := database.DB.QueryRow(
		`SELECT column_mappings FROM hospital_rules
		 WHERE hospital_id = ? AND rule_type = ? ORDER BY updated_at DESC, id DESC LIMIT 1`,
		hospitalID, ruleType,
	).Scan(&colMappings)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return colMappings, true, nil
}

// saveMappingTemplate upserts the newest template row of the given type.
// Serialized by templateSaveMu and done in one transaction, selecting the
// same row (newest by updated_at, id) that getMappingTemplate reads.
func saveMappingTemplate(hospitalID int64, ruleType, ruleName, cfgJSON string) (int64, error) {
	templateSaveMu.Lock()
	defer templateSaveMu.Unlock()

	tx, err := database.DB.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	var existingID int64
	err = tx.QueryRow(
		`SELECT id FROM hospital_rules
		 WHERE hospital_id = ? AND rule_type = ? ORDER BY updated_at DESC, id DESC LIMIT 1`,
		hospitalID, ruleType,
	).Scan(&existingID)
	if errors.Is(err, sql.ErrNoRows) {
		res, err := tx.Exec(
			`INSERT INTO hospital_rules (hospital_id, rule_name, rule_type, column_mappings) VALUES (?, ?, ?, ?)`,
			hospitalID, ruleName, ruleType, cfgJSON,
		)
		if err != nil {
			return 0, err
		}
		newID, err := res.LastInsertId()
		if err != nil {
			return 0, err
		}
		if err := tx.Commit(); err != nil {
			return 0, err
		}
		return newID, nil
	}
	if err != nil {
		return 0, err
	}
	if _, err := tx.Exec(
		`UPDATE hospital_rules SET rule_name = ?, column_mappings = ?, updated_at = datetime('now') WHERE id = ?`,
		ruleName, cfgJSON, existingID,
	); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return existingID, nil
}

// GetHospitalMappingTemplate retrieves the saved lab column mapping template.
func GetHospitalMappingTemplate(c *gin.Context) {
	hospitalID, ok := parseIDParam(c, "id")
	if !ok {
		return
	}

	colMappings, found, err := getMappingTemplate(hospitalID, "lab_mapping")
	if err != nil {
		serverError(c, err)
		return
	}
	if !found || colMappings == "" || colMappings == "{}" {
		c.JSON(http.StatusOK, models.Success(nil))
		return
	}

	cfg, err := services.UnmarshalColumnMappingConfig(colMappings)
	if err != nil {
		serverError(c, err)
		return
	}
	c.JSON(http.StatusOK, models.Success(cfg))
}

// SaveHospitalMappingTemplate saves a lab column mapping as a hospital template.
func SaveHospitalMappingTemplate(c *gin.Context) {
	hospitalID, ok := parseIDParam(c, "id")
	if !ok {
		return
	}

	var body struct {
		Name   string                       `json:"name"`
		Config services.ColumnMappingConfig `json:"config"`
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

	cfgJSON, err := services.MarshalColumnMappingConfig(body.Config)
	if err != nil {
		serverError(c, err)
		return
	}
	ruleName := strings.TrimSpace(body.Name)
	if ruleName == "" {
		ruleName = "default"
	}

	id, err := saveMappingTemplate(hospitalID, "lab_mapping", ruleName, cfgJSON)
	if err != nil {
		serverError(c, err)
		return
	}
	services.LogAction("save_mapping_template", "保存检验映射模板", "hospital", hospitalID, nil)
	c.JSON(http.StatusOK, models.Success(gin.H{"id": id}))
}
