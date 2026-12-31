package handlers

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"

	"labtrace/internal/database"
	"labtrace/internal/models"
	"labtrace/internal/services"

	"github.com/gin-gonic/gin"
)

// --- LabReport CRUD ---

func ListReports(c *gin.Context) {
	subjectID, ok := parseQueryID(c, "subject_id", false)
	if !ok {
		return
	}
	hospitalID, ok := parseQueryID(c, "hospital_id", false)
	if !ok {
		return
	}
	ocrStatus := c.Query("ocr_status")
	startDate := c.Query("start_date")
	endDate := c.Query("end_date")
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

	// 列表不回传 ocr_raw_json 大字段（详情接口保留）。
	query := `SELECT lr.id, lr.subject_id, lr.hospital_id, lr.sample_date, lr.file_path, lr.file_md5, lr.ocr_status, COALESCE(lr.whole_report_notes,''), lr.created_at,
		COALESCE(s.name,'') as subject_name,
		COALESCE(h.name,'') as hospital_name,
		COALESCE(lr.categories, '') as categories
		FROM lab_reports lr
		LEFT JOIN subjects s ON s.id = lr.subject_id
		LEFT JOIN hospitals h ON h.id = lr.hospital_id`
	args := []interface{}{}
	conditions := []string{}

	if subjectID > 0 {
		conditions = append(conditions, "lr.subject_id = ?")
		args = append(args, subjectID)
	}
	if hospitalID > 0 {
		conditions = append(conditions, "lr.hospital_id = ?")
		args = append(args, hospitalID)
	}
	if ocrStatus != "" {
		conditions = append(conditions, "lr.ocr_status = ?")
		args = append(args, ocrStatus)
	}
	if startDate != "" {
		conditions = append(conditions, "lr.sample_date >= ?")
		args = append(args, startDate)
	}
	if endDate != "" {
		conditions = append(conditions, "lr.sample_date <= ?")
		args = append(args, endDate)
	}

	if len(conditions) > 0 {
		query += " WHERE " + strings.Join(conditions, " AND ")
	}
	query += ` ORDER BY lr.created_at DESC`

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

	reports := []models.LabReport{}
	for rows.Next() {
		var r models.LabReport
		var hospID sql.NullInt64
		if err := rows.Scan(&r.ID, &r.SubjectID, &hospID, &r.SampleDate, &r.FilePath, &r.FileMD5, &r.OCRStatus, &r.WholeReportNotes, &r.CreatedAt, &r.SubjectName, &r.HospitalName, &r.Categories); err != nil {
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

func GetReport(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}

	var r models.LabReport
	var hospID sql.NullInt64
	err := database.DB.QueryRow(
		`SELECT lr.id, lr.subject_id, lr.hospital_id, lr.sample_date, lr.file_path, lr.file_md5, lr.ocr_status, COALESCE(lr.ocr_raw_json,''), COALESCE(lr.whole_report_notes,''), lr.created_at,
		COALESCE(s.name,'') as subject_name,
		COALESCE(h.name,'') as hospital_name,
		COALESCE(lr.categories, '') as categories
		FROM lab_reports lr
		LEFT JOIN subjects s ON s.id = lr.subject_id
		LEFT JOIN hospitals h ON h.id = lr.hospital_id
		WHERE lr.id = ?`, id,
	).Scan(&r.ID, &r.SubjectID, &hospID, &r.SampleDate, &r.FilePath, &r.FileMD5, &r.OCRStatus, &r.OCRRawJSON, &r.WholeReportNotes, &r.CreatedAt, &r.SubjectName, &r.HospitalName, &r.Categories)
	if errors.Is(err, sql.ErrNoRows) {
		notFound(c, "报告未找到")
		return
	}
	if err != nil {
		serverError(c, err)
		return
	}
	if hospID.Valid {
		r.HospitalID = &hospID.Int64
	}

	// 注意：GetReport 保持只读语义。自动匹配 test_item_id / 参考区间 / flag 的逻辑
	// 统一在 Confirm / Import 阶段执行（写入操作），避免 GET 接口产生副作用。

	items, err := loadReportItems(id)
	if err != nil {
		serverError(c, err)
		return
	}
	r.Items = items

	c.JSON(http.StatusOK, models.Success(r))
}

func loadReportItems(reportID int64) ([]models.ReportItem, error) {
	rows, err := database.DB.Query(
		`SELECT ri.id, ri.report_id, ri.test_item_id, COALESCE(ri.original_value,''), ri.normalized_value, COALESCE(ri.original_unit,''), COALESCE(ri.normalized_unit,''),
		ri.confidence, ri.ref_interval_id, COALESCE(ri.flag,''), COALESCE(ri.row_notes,''), COALESCE(ri.ocr_bbox,''), ri.created_at,
		COALESCE(ri.test_item_name, ti.standard_name, '') as test_item_name,
		COALESCE(
			ri.ref_interval_text,
			CASE WHEN ref.id IS NOT NULL
				THEN CAST(ref.value_min AS TEXT) || '-' || CAST(ref.value_max AS TEXT)
				ELSE '' END,
			''
		) as ref_interval_text,
		COALESCE(ti.category, '') as category
		FROM report_items ri
		LEFT JOIN test_items ti ON ti.id = ri.test_item_id
		LEFT JOIN reference_intervals ref ON ref.id = ri.ref_interval_id
		WHERE ri.report_id = ? ORDER BY ri.id`, reportID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := []models.ReportItem{}
	for rows.Next() {
		var item models.ReportItem
		var testItemID sql.NullInt64
		var refID sql.NullInt64
		var normValue sql.NullFloat64
		if err := rows.Scan(&item.ID, &item.ReportID, &testItemID, &item.OriginalValue, &normValue, &item.OriginalUnit, &item.NormalizedUnit,
			&item.Confidence, &refID, &item.Flag, &item.RowNotes, &item.OCRBBox, &item.CreatedAt,
			&item.TestItemName, &item.RefIntervalText, &item.Category); err != nil {
			return nil, err
		}
		if testItemID.Valid {
			item.TestItemID = &testItemID.Int64
		}
		if refID.Valid {
			item.RefIntervalID = &refID.Int64
		}
		if normValue.Valid {
			item.NormalizedValue = &normValue.Float64
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return items, nil
}

// UpdateReportItem updates a single report item (for manual correction).
// test_item_id semantics: omitted = keep current value; explicit null =
// clear; a number = set. The whole update is one statement, and
// normalized_value/unit are recomputed from the effective value/unit/item.
func UpdateReportItem(c *gin.Context) {
	reportID, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	itemID, ok := parseIDParam(c, "itemId")
	if !ok {
		return
	}

	// 先读原始 JSON 判断 test_item_id 是否出现（区分缺失与显式 null）。
	var raw map[string]json.RawMessage
	if !bindJSON(c, &raw) {
		return
	}
	rawBytes, err := json.Marshal(raw)
	if err != nil {
		serverError(c, err)
		return
	}
	var item models.ReportItem
	if err := json.Unmarshal(rawBytes, &item); err != nil {
		badRequest(c, "请求参数错误")
		return
	}
	_, testItemIDProvided := raw["test_item_id"]

	if item.Confidence < 0 || item.Confidence > 100 {
		badRequest(c, "confidence 必须在 0..100 之间")
		return
	}
	switch item.Flag {
	case "", "H", "L", "阳性", "阴性", "normal":
	default:
		badRequest(c, "flag 参数无效")
		return
	}
	if testItemIDProvided && item.TestItemID != nil {
		if *item.TestItemID <= 0 {
			badRequest(c, "test_item_id 无效")
			return
		}
		if exists, err := rowExists(`SELECT COUNT(*) FROM test_items WHERE id = ?`, *item.TestItemID); err != nil {
			serverError(c, err)
			return
		} else if !exists {
			badRequest(c, "指定的检验项目不存在")
			return
		}
	}

	// 取当前 test_item_id 以计算生效值（缺失时保持不变）。
	var currentTestItemID sql.NullInt64
	err = database.DB.QueryRow(
		`SELECT test_item_id FROM report_items WHERE id = ? AND report_id = ?`, itemID, reportID,
	).Scan(&currentTestItemID)
	if errors.Is(err, sql.ErrNoRows) {
		notFound(c, "报告项未找到")
		return
	}
	if err != nil {
		serverError(c, err)
		return
	}
	effectiveTestItemID := item.TestItemID
	if !testItemIDProvided {
		effectiveTestItemID = nil
		if currentTestItemID.Valid {
			effectiveTestItemID = &currentTestItemID.Int64
		}
	}

	normValue, normUnit := computeNormalized(database.DB, effectiveTestItemID, item.OriginalValue, item.OriginalUnit)

	result, err := database.DB.Exec(
		`UPDATE report_items SET test_item_id=?, test_item_name=?, original_value=?, original_unit=?,
		 normalized_value=?, normalized_unit=?, ref_interval_text=?, flag=?, confidence=?, row_notes=?
		 WHERE id=? AND report_id=?`,
		effectiveTestItemID, item.TestItemName, item.OriginalValue, item.OriginalUnit,
		normValue, normUnit, item.RefIntervalText, item.Flag, item.Confidence, item.RowNotes,
		itemID, reportID,
	)
	if err != nil {
		serverError(c, err)
		return
	}
	if n, _ := result.RowsAffected(); n == 0 {
		notFound(c, "报告项未找到")
		return
	}
	services.LogAction("update", "更新报告项", "lab_report", reportID, gin.H{"item_id": itemID})
	c.JSON(http.StatusOK, models.Success(nil))
}

// CreateReportItem 新增报告条目（映射向导分割出的新行走此接口）。
// 仅允许未入库报告新增；已 imported/processing 的报告返回 409，
// 避免静默改动已确认数据。成功回传新条目 id。
func CreateReportItem(c *gin.Context) {
	reportID, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var item models.ReportItem
	if !bindJSON(c, &item) {
		return
	}
	if strings.TrimSpace(item.TestItemName) == "" {
		badRequest(c, "test_item_name 为必填字段")
		return
	}
	if item.Confidence < 0 || item.Confidence > 100 {
		badRequest(c, "confidence 必须在 0..100 之间")
		return
	}
	switch item.Flag {
	case "", "H", "L", "阳性", "阴性", "normal":
	default:
		badRequest(c, "flag 参数无效")
		return
	}
	if item.TestItemID != nil {
		if *item.TestItemID <= 0 {
			badRequest(c, "test_item_id 无效")
			return
		}
		if exists, err := rowExists(`SELECT COUNT(*) FROM test_items WHERE id = ?`, *item.TestItemID); err != nil {
			serverError(c, err)
			return
		} else if !exists {
			badRequest(c, "指定的检验项目不存在")
			return
		}
	}

	var status string
	err := database.DB.QueryRow(`SELECT ocr_status FROM lab_reports WHERE id = ?`, reportID).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		notFound(c, "报告未找到")
		return
	}
	if err != nil {
		serverError(c, err)
		return
	}
	switch status {
	case "pending", "review", "failed":
	default:
		conflict(c, "报告当前状态不允许新增条目")
		return
	}

	normValue, normUnit := computeNormalized(database.DB, item.TestItemID, item.OriginalValue, item.OriginalUnit)
	result, err := database.DB.Exec(
		`INSERT INTO report_items (report_id, test_item_id, test_item_name, original_value, original_unit,
		 normalized_value, normalized_unit, confidence, ref_interval_text, flag, row_notes, category)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		reportID, item.TestItemID, item.TestItemName, item.OriginalValue, item.OriginalUnit,
		normValue, normUnit, item.Confidence, item.RefIntervalText, item.Flag, item.RowNotes, item.Category,
	)
	if err != nil {
		serverError(c, err)
		return
	}
	newID, err := result.LastInsertId()
	if err != nil {
		serverError(c, err)
		return
	}
	services.LogAction("create", "新增报告项", "lab_report", reportID, gin.H{"item_id": newID})
	c.JSON(http.StatusOK, models.Success(gin.H{"id": newID}))
}

// UpdateReport updates a report's categories.
func UpdateReport(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}

	var body struct {
		Categories *string `json:"categories"`
	}
	if !bindJSON(c, &body) {
		return
	}
	if body.Categories == nil {
		badRequest(c, "categories 为必填字段")
		return
	}

	result, err := database.DB.Exec(`UPDATE lab_reports SET categories = ? WHERE id = ?`, *body.Categories, id)
	if err != nil {
		serverError(c, err)
		return
	}
	if n, _ := result.RowsAffected(); n == 0 {
		notFound(c, "报告未找到")
		return
	}
	services.LogAction("update", "更新报告分类", "lab_report", id, nil)
	c.JSON(http.StatusOK, models.Success(nil))
}

func DeleteReportItem(c *gin.Context) {
	reportID, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	itemID, ok := parseIDParam(c, "itemId")
	if !ok {
		return
	}

	result, err := database.DB.Exec(`DELETE FROM report_items WHERE id=? AND report_id=?`, itemID, reportID)
	if err != nil {
		serverError(c, err)
		return
	}
	if n, _ := result.RowsAffected(); n == 0 {
		notFound(c, "报告项未找到")
		return
	}
	services.LogAction("delete", "删除报告项", "lab_report", reportID, gin.H{"item_id": itemID})
	c.JSON(http.StatusOK, models.Success(nil))
}

// DeleteReport deletes a lab report, its items (cascade) and its file.
// A report still being OCR-processed cannot be deleted yet.
func DeleteReport(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}

	var filePath, status string
	err := database.DB.QueryRow(
		`SELECT file_path, ocr_status FROM lab_reports WHERE id = ?`, id,
	).Scan(&filePath, &status)
	if errors.Is(err, sql.ErrNoRows) {
		notFound(c, "报告未找到")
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

	result, err := database.DB.Exec(`DELETE FROM lab_reports WHERE id = ? AND ocr_status != 'processing'`, id)
	if err != nil {
		serverError(c, err)
		return
	}
	if n, _ := result.RowsAffected(); n == 0 {
		conflict(c, "报告状态已变化，请刷新后重试")
		return
	}
	removeUploadFile(filePath)
	services.LogAction("delete", "删除检验报告", "lab_report", id, nil)
	c.JSON(http.StatusOK, models.Success(nil))
}

// ConfirmReport marks a reviewed report as imported.
// 匹配参考区间/flag、confidence=100、状态更新放在同一个事务里。
//
// 【2026-10-02 修复】执行顺序为「事务外只读 → 事务内只写」：SQLite 连接池
// SetMaxOpenConns(2)，在事务内再用全局 *sql.DB 读会让并发 confirm 互等连接挂死。
func ConfirmReport(c *gin.Context) {
	finalizeLabReport(c, "confirm", "确认检验报告")
}

// ImportReport is the final import step after review; it shares Confirm's
// state guard, content de-duplication and matching, and additionally
// returns calculation-rule warnings.
func ImportReport(c *gin.Context) {
	finalizeLabReport(c, "import", "导入检验报告")
}

func finalizeLabReport(c *gin.Context, action, actionLabel string) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}

	// 状态守卫：只有 review 状态可以确认/入库。
	if _, ok := guardReportState(c, labReportsTable, id, "review"); !ok {
		return
	}

	// 0) 事务外只读准备：受检者信息、报告条目、项目字典索引、年龄
	items, itemIdx, gender, ageAtSample, hospitalID, err := loadMatchContext(id)
	if err != nil {
		serverError(c, err)
		return
	}
	if len(items) == 0 {
		conflict(c, "报告没有检验条目，不能入库")
		return
	}

	// 1) 内容级去重（只读，事务外，fail-closed：任一查询出错都拒绝入库，
	//    绝不静默放行）。文件 MD5 只能拦截字节级重复，这里按
	//    受检者 + 采样日期 + 条目内容指纹 拦截「同一内容、不同字节」。
	//    拦截刻意返回 HTTP 200 + code=1：前端 api.js 对 !res.ok 会 throw，
	//    只有 code!=0 才会走到 alert(r.message)。
	subjectID, sampleDate, _, err := fetchReportSubjectInfo(id)
	if err != nil {
		serverError(c, err)
		return
	}
	sigs, err := services.LoadItemSignatures(id)
	if err != nil {
		serverError(c, err)
		return
	}
	if len(sigs) > 0 {
		dupID, dupErr := services.FindIdenticalReport(subjectID, sampleDate, id, services.ContentSignature(sigs), "imported")
		if dupErr != nil {
			serverError(c, dupErr)
			return
		}
		if dupID > 0 {
			log.Printf("[report] 内容重复拦截: 报告#%d 与已入库报告#%d 条目完全一致", id, dupID)
			c.JSON(http.StatusOK, models.Error(fmt.Sprintf("入库被拦截：该受检者在本采样日期已有内容完全一致的报告（#%d），本次属于重复导入。请直接删除当前这份重复报告。", dupID)))
			return
		}
	}

	// 2) 开事务：只做写操作（匹配落库 + 参考区间 + confidence + 状态）
	tx, err := database.DB.Begin()
	if err != nil {
		serverError(c, err)
		return
	}
	defer tx.Rollback()

	if err := runMatchRefInTx(tx, items, itemIdx, id, gender, ageAtSample, hospitalID); err != nil {
		serverError(c, err)
		return
	}
	if _, err := tx.Exec(`UPDATE report_items SET confidence = 100 WHERE report_id = ?`, id); err != nil {
		serverError(c, err)
		return
	}
	// 状态 CAS：并发下只有一个请求能把 review 改成 imported。
	res, err := tx.Exec(`UPDATE lab_reports SET ocr_status = 'imported' WHERE id = ? AND ocr_status = 'review'`, id)
	if err != nil {
		serverError(c, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		conflict(c, "报告状态已变化，请刷新后重试")
		return
	}
	if err := tx.Commit(); err != nil {
		serverError(c, err)
		return
	}

	services.LogAction(action, actionLabel, "lab_report", id, gin.H{"item_count": len(items)})

	if action == "import" {
		reportItems, err := loadReportItems(id)
		if err != nil {
			// 已入库成功，校验警告拿不到不回滚，只记录。
			log.Printf("[report] 入库后加载条目做计算校验失败: id=%d err=%v", id, err)
			c.JSON(http.StatusOK, models.Success(gin.H{"status": "imported", "warnings": nil}))
			return
		}
		warnings, err := services.ValidateCalculations(reportItems)
		if err != nil {
			log.Printf("[report] 计算规则校验失败: id=%d err=%v", id, err)
			warnings = nil
		}
		c.JSON(http.StatusOK, models.Success(gin.H{
			"status":   "imported",
			"warnings": warnings,
		}))
		return
	}
	c.JSON(http.StatusOK, models.Success(nil))
}

// itemInfo 用于 matchRefAndCalcFlag 的临时结构。
type itemInfo struct {
	ID           int64
	TestItemID   *int64
	TestItemName string
	OrigValue    string
	OrigUnit     string
	Category     string
}

// matchRefAndCalcFlag 自动匹配 test_item_id、参考区间并计算提示符 flag。
// 自开事务版本，供批量导入等场景使用；错误向上返回，不再静默吞掉。
// 只读准备（loadMatchContext）在事务之外，原因见 ConfirmReport 注释。
func matchRefAndCalcFlag(reportID int64) error {
	items, itemIdx, gender, ageAtSample, hospitalID, err := loadMatchContext(reportID)
	if err != nil {
		return err
	}

	tx, err := database.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := runMatchRefInTx(tx, items, itemIdx, reportID, gender, ageAtSample, hospitalID); err != nil {
		return err
	}
	return tx.Commit()
}

// loadMatchContext 在事务之外完成匹配所需的全部只读准备。
func loadMatchContext(reportID int64) (items []itemInfo, itemIdx *services.TestItemIndex, gender string, ageAtSample float64, hospitalID *int64, err error) {
	subjectID, sampleDate, hospitalID, err := fetchReportSubjectInfo(reportID)
	if err != nil {
		return nil, nil, "", 0, nil, fmt.Errorf("fetch report subject: %w", err)
	}

	gender, birthDate, err := fetchSubjectInfo(subjectID)
	if err != nil {
		return nil, nil, "", 0, nil, fmt.Errorf("fetch subject: %w", err)
	}

	items, err = fetchReportItemInfos(reportID)
	if err != nil {
		return nil, nil, "", 0, nil, fmt.Errorf("fetch items: %w", err)
	}

	itemIdx, err = services.LoadTestItemIndexE()
	if err != nil {
		return nil, nil, "", 0, nil, fmt.Errorf("load test item index: %w", err)
	}
	return items, itemIdx, gender, services.CalcAgeYears(birthDate, sampleDate), hospitalID, nil
}

func fetchReportSubjectInfo(reportID int64) (subjectID int64, sampleDate string, hospitalID *int64, err error) {
	var hosp sql.NullInt64
	err = database.DB.QueryRow(
		`SELECT lr.subject_id, lr.sample_date, lr.hospital_id FROM lab_reports lr WHERE lr.id = ?`, reportID,
	).Scan(&subjectID, &sampleDate, &hosp)
	if err == nil && hosp.Valid {
		hospitalID = &hosp.Int64
	}
	return
}

func fetchSubjectInfo(subjectID int64) (gender, birthDate string, err error) {
	err = database.DB.QueryRow(
		`SELECT gender, birth_date FROM subjects WHERE id = ?`, subjectID,
	).Scan(&gender, &birthDate)
	return
}

func fetchReportItemInfos(reportID int64) ([]itemInfo, error) {
	rows, err := database.DB.Query(
		`SELECT ri.id, ri.test_item_id, COALESCE(ri.test_item_name,''), COALESCE(ri.original_value,''), COALESCE(ri.original_unit,''), COALESCE(ri.category,'')
		FROM report_items ri WHERE ri.report_id = ?`, reportID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []itemInfo
	for rows.Next() {
		var it itemInfo
		if err := rows.Scan(&it.ID, &it.TestItemID, &it.TestItemName, &it.OrigValue, &it.OrigUnit, &it.Category); err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return items, nil
}

// runMatchRefInTx 在调用方的事务内完成匹配并落库。所有错误都向上返回，
// 由调用方回滚——绝不出现「一半条目已匹配却整单 commit」的假原子状态。
func runMatchRefInTx(tx *sql.Tx, items []itemInfo, itemIdx *services.TestItemIndex, reportID int64, gender string, ageAtSample float64, hospitalID *int64) error {
	// Auto-match test_item_name → test_item_id, create if not exists
	for i := range items {
		if items[i].TestItemID == nil && items[i].TestItemName != "" {
			matchID := itemIdx.MatchForHospital(items[i].TestItemName, hospitalID)
			if matchID > 0 {
				items[i].TestItemID = &matchID
				if _, err := tx.Exec(`UPDATE report_items SET test_item_id = ? WHERE id = ?`, matchID, items[i].ID); err != nil {
					return fmt.Errorf("update test_item_id: %w", err)
				}
				if items[i].Category != "" {
					// 只在字典分类为空时回填，绝不用单份报告的分类覆盖全局字典。
					if _, err := tx.Exec(
						`UPDATE test_items SET category = ? WHERE id = ? AND COALESCE(category,'') = ''`,
						items[i].Category, matchID,
					); err != nil {
						return fmt.Errorf("backfill test item category: %w", err)
					}
				} else if cat := itemIdx.GetCategory(matchID); cat != "" {
					items[i].Category = cat
					if _, err := tx.Exec(`UPDATE report_items SET category = ? WHERE id = ?`, cat, items[i].ID); err != nil {
						return fmt.Errorf("backfill item category: %w", err)
					}
				}
			} else {
				name := items[i].TestItemName
				code := strings.ReplaceAll(strings.ToUpper(name), " ", "_")
				res, err := tx.Exec(
					`INSERT INTO test_items (code, standard_name, category, default_unit, value_type) VALUES (?, ?, ?, ?, 'numeric')`,
					code, name, items[i].Category, items[i].OrigUnit,
				)
				if err != nil {
					return fmt.Errorf("create test item %q: %w", name, err)
				}
				newID, err := res.LastInsertId()
				if err != nil {
					return err
				}
				items[i].TestItemID = &newID
				if _, err := tx.Exec(`UPDATE report_items SET test_item_id = ? WHERE id = ?`, newID, items[i].ID); err != nil {
					return fmt.Errorf("link new test item: %w", err)
				}
				// itemIdx 是本次匹配的本地索引，事务回滚时随之丢弃，
				// 因此在这里登记候选不会留下幻影项目。
				itemIdx.AddCandidate(newID, name, items[i].Category)
			}
		}
	}

	// 批量加载所有相关参考区间（一次 IN 查询，走 Tx 版本避免连接互等）。
	var testItemIDs []int64
	seen := make(map[int64]bool)
	for _, it := range items {
		if it.TestItemID != nil && !seen[*it.TestItemID] {
			testItemIDs = append(testItemIDs, *it.TestItemID)
			seen[*it.TestItemID] = true
		}
	}
	refMap, err := services.LoadReferenceIntervalsTx(tx, testItemIDs)
	if err != nil {
		return fmt.Errorf("load reference intervals: %w", err)
	}

	// Match reference interval, calculate flag, normalize units — then UPDATE.
	catSet := make(map[string]bool)
	for _, it := range items {
		if it.Category != "" {
			catSet[it.Category] = true
		}
		normValue, normUnit := computeNormalized(tx, it.TestItemID, it.OrigValue, it.OrigUnit)
		if it.TestItemID == nil {
			if _, err := tx.Exec(
				`UPDATE report_items SET normalized_value=?, normalized_unit=? WHERE id=?`,
				normValue, normUnit, it.ID,
			); err != nil {
				return fmt.Errorf("update normalized value: %w", err)
			}
			continue
		}
		candidates := refMap[*it.TestItemID]
		ri := services.MatchBestRef(candidates, gender, ageAtSample)
		// flag 用归一化后的值与默认单位下的参考区间比较。
		flagValue := it.OrigValue
		if normValue != nil {
			flagValue = fmt.Sprintf("%v", *normValue)
		}
		flag := services.CalculateFlag(flagValue, ri)
		var refID interface{} = nil
		if ri != nil {
			refID = ri.ID
		}
		if _, err := tx.Exec(
			`UPDATE report_items SET ref_interval_id=?, flag=?, normalized_value=?, normalized_unit=? WHERE id=?`,
			refID, flag, normValue, normUnit, it.ID,
		); err != nil {
			return fmt.Errorf("update flag: %w", err)
		}
	}

	// 收集所有项目的分类，去重后更新 lab_reports.categories（无分类则清空旧值）。
	cats := make([]string, 0, len(catSet))
	for cat := range catSet {
		cats = append(cats, cat)
	}
	sort.Strings(cats)
	if _, err := tx.Exec(`UPDATE lab_reports SET categories = ? WHERE id = ?`, strings.Join(cats, ","), reportID); err != nil {
		return fmt.Errorf("update categories: %w", err)
	}

	return nil
}
