package handlers

import (
	"encoding/json"
	"math"
	"net/http"
	"regexp"
	"strings"

	"labtrace/internal/database"
	"labtrace/internal/models"
	"labtrace/internal/services"

	"github.com/gin-gonic/gin"
)

// --- CalculationRule CRUD ---

// calcFormulaPattern mirrors the grammar services.ValidateCalculations can
// evaluate: CODE=CODE+CODE+... where codes are [A-Za-z0-9_-] and there is
// no whitespace (the evaluator rejects it).
var calcFormulaPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+=[A-Za-z0-9_-]+(\+[A-Za-z0-9_-]+)*$`)

func validateCalcRule(c *gin.Context, r *models.CalculationRule) bool {
	r.Name = strings.TrimSpace(r.Name)
	r.Formula = strings.TrimSpace(r.Formula)
	if r.Name == "" {
		badRequest(c, "规则名称不能为空")
		return false
	}
	if len(r.Formula) > 500 || !calcFormulaPattern.MatchString(r.Formula) {
		badRequest(c, "公式格式无效，应形如 TP=ALB+GLOB")
		return false
	}
	if math.IsNaN(r.Threshold) || math.IsInf(r.Threshold, 0) || r.Threshold < 0 {
		badRequest(c, "threshold 必须为非负数")
		return false
	}
	if strings.TrimSpace(r.TestItemIDs) == "" {
		r.TestItemIDs = "[]"
	}
	var ids []int64
	if err := json.Unmarshal([]byte(r.TestItemIDs), &ids); err != nil {
		badRequest(c, "test_item_ids 必须为 JSON 整数数组")
		return false
	}
	for _, id := range ids {
		if id <= 0 {
			badRequest(c, "test_item_ids 必须为正整数")
			return false
		}
	}
	return true
}

func ListCalcRules(c *gin.Context) {
	page, pageSize, paginated, ok := parsePagination(c)
	if !ok {
		return
	}
	query := `SELECT id, name, formula, threshold, test_item_ids, created_at FROM calculation_rules ORDER BY id`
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

	rules := []models.CalculationRule{}
	for rows.Next() {
		var r models.CalculationRule
		if err := rows.Scan(&r.ID, &r.Name, &r.Formula, &r.Threshold, &r.TestItemIDs, &r.CreatedAt); err != nil {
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

func CreateCalcRule(c *gin.Context) {
	var r models.CalculationRule
	if !bindJSON(c, &r) || !validateCalcRule(c, &r) {
		return
	}

	result, err := database.DB.Exec(
		`INSERT INTO calculation_rules (name, formula, threshold, test_item_ids) VALUES (?, ?, ?, ?)`,
		r.Name, r.Formula, r.Threshold, r.TestItemIDs,
	)
	if err != nil {
		serverError(c, err)
		return
	}
	id, _ := result.LastInsertId()
	r.ID = id
	services.LogAction("create", "创建计算规则", "calculation_rule", id, nil)
	c.JSON(http.StatusCreated, models.Success(r))
}

func UpdateCalcRule(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var r models.CalculationRule
	if !bindJSON(c, &r) || !validateCalcRule(c, &r) {
		return
	}
	result, err := database.DB.Exec(
		`UPDATE calculation_rules SET name=?, formula=?, threshold=?, test_item_ids=? WHERE id=?`,
		r.Name, r.Formula, r.Threshold, r.TestItemIDs, id,
	)
	if err != nil {
		serverError(c, err)
		return
	}
	if n, _ := result.RowsAffected(); n == 0 {
		notFound(c, "计算规则未找到")
		return
	}
	services.LogAction("update", "更新计算规则", "calculation_rule", id, nil)
	c.JSON(http.StatusOK, models.Success(nil))
}

func DeleteCalcRule(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	result, err := database.DB.Exec(`DELETE FROM calculation_rules WHERE id=?`, id)
	if err != nil {
		serverError(c, err)
		return
	}
	if n, _ := result.RowsAffected(); n == 0 {
		notFound(c, "计算规则未找到")
		return
	}
	services.LogAction("delete", "删除计算规则", "calculation_rule", id, nil)
	c.JSON(http.StatusOK, models.Success(nil))
}
