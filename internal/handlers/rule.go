package handlers

import (
	"encoding/json"
	"net/http"
	"strings"

	"labtrace/internal/database"
	"labtrace/internal/models"
	"labtrace/internal/services"

	"github.com/gin-gonic/gin"
)

// --- HospitalRule CRUD ---

func validateHospitalRule(c *gin.Context, r *models.HospitalRule) bool {
	r.RuleName = strings.TrimSpace(r.RuleName)
	if r.HospitalID <= 0 {
		badRequest(c, "hospital_id 无效")
		return false
	}
	if strings.TrimSpace(r.ColumnMappings) == "" {
		r.ColumnMappings = "{}"
	}
	if !json.Valid([]byte(r.ColumnMappings)) {
		badRequest(c, "column_mappings 必须为合法 JSON")
		return false
	}
	// 必须是 JSON 对象，而不是数组/标量。
	var obj map[string]interface{}
	if err := json.Unmarshal([]byte(r.ColumnMappings), &obj); err != nil {
		badRequest(c, "column_mappings 必须为 JSON 对象")
		return false
	}
	return true
}

func ListHospitalRules(c *gin.Context) {
	hospitalID, ok := parseQueryID(c, "hospital_id", false)
	if !ok {
		return
	}
	page, pageSize, paginated, ok := parsePagination(c)
	if !ok {
		return
	}

	query := `SELECT id, hospital_id, rule_name, column_mappings, created_at, updated_at FROM hospital_rules`
	args := []interface{}{}

	if hospitalID > 0 {
		query += ` WHERE hospital_id = ?`
		args = append(args, hospitalID)
	}
	query += ` ORDER BY updated_at DESC`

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

	rules := []models.HospitalRule{}
	for rows.Next() {
		var r models.HospitalRule
		if err := rows.Scan(&r.ID, &r.HospitalID, &r.RuleName, &r.ColumnMappings, &r.CreatedAt, &r.UpdatedAt); err != nil {
			serverError(c, err)
			return
		}
		rules = append(rules, r)
	}
	if err := rows.Err(); err != nil {
		serverError(c, err)
		return
	}
	respondList(c, rules, total, page, pageSize, paginated)
}

func CreateHospitalRule(c *gin.Context) {
	var r models.HospitalRule
	if !bindJSON(c, &r) || !validateHospitalRule(c, &r) {
		return
	}
	if exists, err := hospitalExists(r.HospitalID); err != nil {
		serverError(c, err)
		return
	} else if !exists {
		badRequest(c, "指定的医院不存在")
		return
	}
	result, err := database.DB.Exec(
		`INSERT INTO hospital_rules (hospital_id, rule_name, column_mappings) VALUES (?, ?, ?)`,
		r.HospitalID, r.RuleName, r.ColumnMappings,
	)
	if err != nil {
		serverError(c, err)
		return
	}
	id, _ := result.LastInsertId()
	r.ID = id
	services.LogAction("create", "创建医院规则", "hospital_rule", id, nil)
	c.JSON(http.StatusCreated, models.Success(r))
}

func UpdateHospitalRule(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var r models.HospitalRule
	if !bindJSON(c, &r) || !validateHospitalRule(c, &r) {
		return
	}
	if exists, err := hospitalExists(r.HospitalID); err != nil {
		serverError(c, err)
		return
	} else if !exists {
		badRequest(c, "指定的医院不存在")
		return
	}
	result, err := database.DB.Exec(
		`UPDATE hospital_rules SET hospital_id=?, rule_name=?, column_mappings=?, updated_at=datetime('now') WHERE id=?`,
		r.HospitalID, r.RuleName, r.ColumnMappings, id,
	)
	if err != nil {
		serverError(c, err)
		return
	}
	if n, _ := result.RowsAffected(); n == 0 {
		notFound(c, "医院规则未找到")
		return
	}
	services.LogAction("update", "更新医院规则", "hospital_rule", id, nil)
	c.JSON(http.StatusOK, models.Success(nil))
}

func DeleteHospitalRule(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	result, err := database.DB.Exec(`DELETE FROM hospital_rules WHERE id=?`, id)
	if err != nil {
		serverError(c, err)
		return
	}
	if n, _ := result.RowsAffected(); n == 0 {
		notFound(c, "医院规则未找到")
		return
	}
	services.LogAction("delete", "删除医院规则", "hospital_rule", id, nil)
	c.JSON(http.StatusOK, models.Success(nil))
}
