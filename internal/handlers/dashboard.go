package handlers

import (
	"net/http"
	"strconv"

	"labtrace/internal/appconst"
	"labtrace/internal/database"
	"labtrace/internal/models"

	"github.com/gin-gonic/gin"
)

// DashboardSummary returns statistics for the dashboard.
func DashboardSummary(c *gin.Context) {
	var subjectCount, pendingCount, anomalyCount, hospitalCount int

	err := database.DB.QueryRow(`
		SELECT
			(SELECT COUNT(*) FROM subjects),
			(SELECT COUNT(*) FROM lab_reports WHERE ocr_status = 'review'),
			(SELECT COUNT(*) FROM report_items WHERE flag != '' AND flag != 'normal'),
			(SELECT COUNT(DISTINCT hospital_id) FROM lab_reports WHERE hospital_id IS NOT NULL)
	`).Scan(&subjectCount, &pendingCount, &anomalyCount, &hospitalCount)
	if err != nil {
		serverError(c, err)
		return
	}

	c.JSON(http.StatusOK, models.Success(gin.H{
		"subjects":  subjectCount,
		"pending":   pendingCount,
		"anomalies": anomalyCount,
		"hospitals": hospitalCount,
	}))
}

// DashboardAnomalies returns a filtered list of anomalous report items.
func DashboardAnomalies(c *gin.Context) {
	hospital := c.Query("hospital")
	confidence := c.Query("confidence") // "high"(>=95), "medium"(80-94), "low"(<80)
	flag := c.Query("flag")             // H, L, 阳性, 阴性

	// 非法过滤值直接 400，而不是静默忽略后返回未过滤数据误导用户。
	switch confidence {
	case "", "high", "medium", "low":
	default:
		badRequest(c, "confidence 参数无效")
		return
	}
	switch flag {
	case "", "H", "L", "阳性", "阴性":
	default:
		badRequest(c, "flag 参数无效")
		return
	}

	page, err1 := strconv.Atoi(c.DefaultQuery("page", strconv.Itoa(appconst.DefaultPage)))
	pageSize, err2 := strconv.Atoi(c.DefaultQuery("page_size", strconv.Itoa(appconst.DefaultPageSize)))
	if err1 != nil || page < 1 || page > appconst.MaxPage {
		badRequest(c, "page 参数无效")
		return
	}
	if err2 != nil || pageSize < 1 {
		badRequest(c, "page_size 参数无效")
		return
	}
	if pageSize > appconst.MaxPageSize {
		pageSize = appconst.MaxPageSize
	}

	query := `SELECT ri.id, COALESCE(s.name,''), lr.sample_date, COALESCE(ti.standard_name, ''),
		ri.original_value, COALESCE(h.name, ''), ri.confidence, ri.flag
		FROM report_items ri
		JOIN lab_reports lr ON lr.id = ri.report_id
		LEFT JOIN subjects s ON s.id = lr.subject_id
		LEFT JOIN hospitals h ON h.id = lr.hospital_id
		LEFT JOIN test_items ti ON ti.id = ri.test_item_id
		WHERE ri.flag != '' AND ri.flag != 'normal'`
	args := []interface{}{}

	if hospital != "" {
		query += ` AND h.name = ?`
		args = append(args, hospital)
	}
	if flag != "" {
		query += ` AND ri.flag = ?`
		args = append(args, flag)
	}
	switch confidence {
	case "high":
		query += ` AND ri.confidence >= ?`
		args = append(args, appconst.ConfidenceHigh)
	case "medium":
		query += ` AND ri.confidence >= ? AND ri.confidence < ?`
		args = append(args, appconst.ConfidenceMed, appconst.ConfidenceHigh)
	case "low":
		query += ` AND ri.confidence < ?`
		args = append(args, appconst.ConfidenceMed)
	}

	// Count total (safe: query is built from static fragments + ? placeholders only)
	countQuery := "WITH _filtered AS (" + query + ") SELECT COUNT(*) FROM _filtered"
	var total int64
	if err := database.DB.QueryRow(countQuery, args...).Scan(&total); err != nil {
		serverError(c, err)
		return
	}

	query += ` ORDER BY lr.sample_date DESC LIMIT ? OFFSET ?`
	args = append(args, pageSize, int64(page-1)*int64(pageSize))

	rows, err := database.DB.Query(query, args...)
	if err != nil {
		serverError(c, err)
		return
	}
	defer rows.Close()

	type AnomalyItem struct {
		ID           int64  `json:"id"`
		SubjectName  string `json:"subject_name"`
		SampleDate   string `json:"sample_date"`
		TestItemName string `json:"test_item_name"`
		Value        string `json:"value"`
		HospitalName string `json:"hospital_name"`
		Confidence   int    `json:"confidence"`
		Flag         string `json:"flag"`
	}

	items := []AnomalyItem{}
	for rows.Next() {
		var it AnomalyItem
		if err := rows.Scan(&it.ID, &it.SubjectName, &it.SampleDate, &it.TestItemName,
			&it.Value, &it.HospitalName, &it.Confidence, &it.Flag); err != nil {
			serverError(c, err)
			return
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		serverError(c, err)
		return
	}

	c.JSON(http.StatusOK, models.Success(models.PaginatedResponse{
		Data:     items,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	}))
}
