package handlers

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"labtrace/internal/appconst"
	"labtrace/internal/config"
	"labtrace/internal/database"
	"labtrace/internal/models"
	"labtrace/internal/services"

	"github.com/gin-gonic/gin"
)

// ReOCR re-processes an existing lab report through OCR again.
// Imported reports are protected (their confirmed items must not be
// destroyed); the delete+insert of items happens in one transaction,
// only after OCR succeeded and produced items.
func ReOCR(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}

	// 同一报告的 re-ocr 串行执行，避免并发互踩。
	unlock := lockReport(labReportsTable, id)
	defer unlock()

	if _, ok := guardReportState(c, labReportsTable, id, "review", "failed", "pending"); !ok {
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
	if !validateFilePath(filePath) {
		c.JSON(http.StatusForbidden, models.Error("非法文件路径"))
		return
	}

	info, err := os.Stat(filePath)
	if err != nil || info.IsDir() || info.Size() > appconst.MaxUploadSize {
		badRequest(c, "原始文件不存在或超过大小上限")
		return
	}
	f, err := os.Open(filePath)
	if err != nil {
		serverError(c, err)
		return
	}
	fileBytes, err := readLimited(f, appconst.MaxUploadSize)
	f.Close()
	if err != nil {
		serverError(c, err)
		return
	}

	cfg, err := config.Load()
	if err != nil {
		serverError(c, err)
		return
	}

	if !AcquireOCRSlot(30 * time.Second) {
		c.JSON(http.StatusServiceUnavailable, models.Error("OCR 任务繁忙，请稍后再试"))
		return
	}
	defer ReleaseOCRSlot()

	reserved, err := reserveOCRQuota()
	if err != nil {
		serverError(c, err)
		return
	}
	if !reserved {
		c.JSON(http.StatusTooManyRequests, models.Error("本月 OCR 配额已用完"))
		return
	}

	// 状态 CAS 置 processing，防止与确认/删除等操作竞态。
	res, err := database.DB.Exec(
		`UPDATE lab_reports SET ocr_status = 'processing' WHERE id = ? AND ocr_status IN ('review','failed','pending')`, id,
	)
	if err != nil {
		finishOCRQuota(false)
		serverError(c, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		finishOCRQuota(false)
		conflict(c, "报告状态已变化，请刷新后重试")
		return
	}

	fail := func(status int, msg string) {
		_, _ = database.DB.Exec(
			`UPDATE lab_reports SET ocr_status = 'failed' WHERE id = ? AND ocr_status = 'processing'`, id)
		c.JSON(status, models.Error(msg))
	}

	ocrResults, err := services.Recognize(fileBytes, cfg)
	finishOCRQuota(err == nil)
	if err != nil {
		log.Printf("[reocr] 识别失败: reportID=%d err=%v", id, err)
		fail(http.StatusBadGateway, "OCR识别失败")
		return
	}
	if len(ocrResults) == 0 {
		fail(http.StatusBadGateway, "OCR未识别到任何文字内容")
		return
	}

	ocrJSON, err := json.Marshal(ocrResults)
	if err != nil {
		serverError(c, err)
		_, _ = database.DB.Exec(
			`UPDATE lab_reports SET ocr_status = 'failed' WHERE id = ? AND ocr_status = 'processing'`, id)
		return
	}

	parsedItems := services.ParseLabResults(ocrResults)

	// 删旧插新 + 原始 JSON + 分类 + 状态，全部在一个事务里；
	// 任一步失败回滚，旧条目保持完整。
	tx, err := database.DB.Begin()
	if err != nil {
		fail(http.StatusInternalServerError, "重新识别失败")
		return
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`DELETE FROM report_items WHERE report_id = ?`, id); err != nil {
		tx.Rollback()
		log.Printf("[reocr] 删除旧条目失败: reportID=%d err=%v", id, err)
		fail(http.StatusInternalServerError, "重新识别失败")
		return
	}

	inserted := 0
	if len(parsedItems) > 0 {
		for _, item := range parsedItems {
			value := services.NormalizeQualitative(item.Value)
			normValue, normUnit := computeNormalized(tx, nil, value, item.Unit)
			if _, err := tx.Exec(
				`INSERT INTO report_items (report_id, test_item_name, original_value, original_unit, normalized_value, normalized_unit, confidence, ocr_bbox, ref_interval_text, row_notes, category) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				id, item.Name, value, item.Unit, normValue, normUnit, item.Confidence, item.BBox, item.Range, item.RowText, item.Category,
			); err != nil {
				tx.Rollback()
				log.Printf("[reocr] 插入条目失败: reportID=%d err=%v", id, err)
				fail(http.StatusInternalServerError, "重新识别失败")
				return
			}
			inserted++
		}
	} else {
		for _, r := range ocrResults {
			value := services.NormalizeQualitative(r.Text)
			if _, err := tx.Exec(
				`INSERT INTO report_items (report_id, original_value, confidence, ocr_bbox) VALUES (?, ?, ?, ?)`,
				id, value, int(r.Confidence), fmt.Sprintf(`{"x":%d,"y":%d,"w":%d,"h":%d}`, r.Left, r.Top, r.Width, r.Height),
			); err != nil {
				tx.Rollback()
				log.Printf("[reocr] 插入条目失败: reportID=%d err=%v", id, err)
				fail(http.StatusInternalServerError, "重新识别失败")
				return
			}
			inserted++
		}
	}
	if inserted == 0 {
		// 回滚删旧操作，报告回到 review 前先置 failed 提示用户。
		tx.Rollback()
		fail(http.StatusBadGateway, "OCR未解析出任何条目")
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
		string(ocrJSON), strings.Join(cats, ","), id,
	); err != nil {
		tx.Rollback()
		log.Printf("[reocr] 更新报告失败: reportID=%d err=%v", id, err)
		fail(http.StatusInternalServerError, "重新识别失败")
		return
	}
	if err := tx.Commit(); err != nil {
		log.Printf("[reocr] 提交事务失败: reportID=%d err=%v", id, err)
		fail(http.StatusInternalServerError, "重新识别失败")
		return
	}

	services.LogAction("re_ocr", "重新识别", "lab_report", id, gin.H{"item_count": inserted})
	c.JSON(http.StatusOK, models.Success(gin.H{"status": "review"}))
}

// GetOCRQuota returns the current month's OCR usage statistics.
// services.GetOCRQuota is read-only: no row is created for an unused month.
func GetOCRQuota(c *gin.Context) {
	quota, err := services.GetOCRQuota()
	if err != nil {
		serverError(c, err)
		return
	}
	c.JSON(http.StatusOK, models.Success(quota))
}

// UpdateOCRQuota allows manual calibration of the monthly OCR usage count.
func UpdateOCRQuota(c *gin.Context) {
	var req struct {
		YearMonth string `json:"year_month"`
		UsedCount int    `json:"used_count"`
	}
	if !bindJSON(c, &req) {
		return
	}
	if !isValidYearMonth(req.YearMonth) {
		badRequest(c, "year_month 必须为 YYYY-MM 格式")
		return
	}
	if req.UsedCount < 0 || req.UsedCount > 1000000 {
		badRequest(c, "used_count 超出允许范围")
		return
	}

	if err := services.UpdateOCRQuota(req.YearMonth, req.UsedCount); err != nil {
		serverError(c, err)
		return
	}
	services.LogAction("update", "校准OCR配额", "ocr_quota", 0,
		gin.H{"year_month": req.YearMonth, "used_count": req.UsedCount})
	c.JSON(http.StatusOK, models.Success(nil))
}
