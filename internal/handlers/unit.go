package handlers

import (
	"math"
	"net/http"
	"strings"

	"labtrace/internal/database"
	"labtrace/internal/models"
	"labtrace/internal/services"

	"github.com/gin-gonic/gin"
)

// --- UnitConversion CRUD ---

func ListUnitConversions(c *gin.Context) {
	itemID, ok := parseQueryID(c, "test_item_id", false)
	if !ok {
		return
	}
	page, pageSize, paginated, ok := parsePagination(c)
	if !ok {
		return
	}

	query := `SELECT id, test_item_id, source_unit, target_unit, formula, example_input, example_output, created_at FROM unit_conversions`
	args := []interface{}{}

	if itemID > 0 {
		query += ` WHERE test_item_id = ?`
		args = append(args, itemID)
	}
	query += ` ORDER BY id`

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

	convs := []models.UnitConversion{}
	for rows.Next() {
		var uc models.UnitConversion
		if err := rows.Scan(&uc.ID, &uc.TestItemID, &uc.SourceUnit, &uc.TargetUnit, &uc.Formula, &uc.ExampleInput, &uc.ExampleOutput, &uc.CreatedAt); err != nil {
			serverError(c, err)
			return
		}
		convs = append(convs, uc)
	}
	if err := rows.Err(); err != nil {
		serverError(c, err)
		return
	}
	respondList(c, convs, total, page, pageSize, paginated)
}

// validateUnitConversion checks fields and the worked example.
// It returns a non-fatal warning string (magnitude deviation) on success.
func validateUnitConversion(c *gin.Context, uc *models.UnitConversion) (string, bool) {
	uc.SourceUnit = strings.TrimSpace(uc.SourceUnit)
	uc.TargetUnit = strings.TrimSpace(uc.TargetUnit)
	uc.Formula = strings.TrimSpace(uc.Formula)
	if uc.TestItemID <= 0 {
		badRequest(c, "test_item_id 无效")
		return "", false
	}
	if uc.SourceUnit == "" || uc.TargetUnit == "" {
		badRequest(c, "source_unit 与 target_unit 不能为空")
		return "", false
	}
	if strings.EqualFold(uc.SourceUnit, uc.TargetUnit) {
		badRequest(c, "source_unit 与 target_unit 不能相同")
		return "", false
	}
	for _, v := range []float64{uc.ExampleInput, uc.ExampleOutput} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			badRequest(c, "示例数值无效")
			return "", false
		}
	}
	if uc.ExampleInput == 0 {
		// x=0 的示例验证不了系数（x*0 与 x*18 都得 0），必须用非零示例。
		badRequest(c, "example_input 不能为 0，否则无法验证换算系数")
		return "", false
	}

	result, err := services.EvalSimpleExpr(uc.Formula, uc.ExampleInput)
	if err != nil {
		badRequest(c, "公式解析失败，仅支持 x*系数、x/系数、系数*x 等形式")
		return "", false
	}
	if math.IsNaN(result) || math.IsInf(result, 0) {
		badRequest(c, "公式计算结果无效")
		return "", false
	}

	// 相对容差 1%，不给小数值留绝对容差后门：
	// 旧实现 max(|result|,1)*1% 在 result 很小时放行明显错误的公式。
	tolerance := 0.01 * math.Abs(result)
	if result == 0 {
		tolerance = 0.01 * math.Abs(uc.ExampleOutput)
	}
	if math.Abs(result-uc.ExampleOutput) > tolerance {
		badRequest(c, "示例验证失败：公式计算结果与预期输出不匹配")
		return "", false
	}

	warning := ""
	if math.Abs(result/uc.ExampleInput) > 100 || math.Abs(result/uc.ExampleInput) < 0.01 {
		warning = "量级偏差超过100倍，请确认公式正确"
	}
	return warning, true
}

func CreateUnitConversion(c *gin.Context) {
	var uc models.UnitConversion
	if !bindJSON(c, &uc) {
		return
	}
	warning, ok := validateUnitConversion(c, &uc)
	if !ok {
		return
	}
	if exists, err := rowExists(`SELECT COUNT(*) FROM test_items WHERE id = ?`, uc.TestItemID); err != nil {
		serverError(c, err)
		return
	} else if !exists {
		badRequest(c, "指定的检验项目不存在")
		return
	}

	res, err := database.DB.Exec(
		`INSERT INTO unit_conversions (test_item_id, source_unit, target_unit, formula, example_input, example_output) VALUES (?, ?, ?, ?, ?, ?)`,
		uc.TestItemID, uc.SourceUnit, uc.TargetUnit, uc.Formula, uc.ExampleInput, uc.ExampleOutput,
	)
	if err != nil {
		serverError(c, err)
		return
	}
	id, _ := res.LastInsertId()
	uc.ID = id
	services.LogAction("create", "创建单位换算", "unit_conversion", id, nil)

	resp := models.Success(uc)
	if warning != "" {
		resp.Message = warning
	}
	c.JSON(http.StatusCreated, resp)
}

func UpdateUnitConversion(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var uc models.UnitConversion
	if !bindJSON(c, &uc) {
		return
	}
	warning, ok := validateUnitConversion(c, &uc)
	if !ok {
		return
	}
	if exists, err := rowExists(`SELECT COUNT(*) FROM test_items WHERE id = ?`, uc.TestItemID); err != nil {
		serverError(c, err)
		return
	} else if !exists {
		badRequest(c, "指定的检验项目不存在")
		return
	}

	result, err := database.DB.Exec(
		`UPDATE unit_conversions SET test_item_id=?, source_unit=?, target_unit=?, formula=?, example_input=?, example_output=? WHERE id=?`,
		uc.TestItemID, uc.SourceUnit, uc.TargetUnit, uc.Formula, uc.ExampleInput, uc.ExampleOutput, id,
	)
	if err != nil {
		serverError(c, err)
		return
	}
	if n, _ := result.RowsAffected(); n == 0 {
		notFound(c, "单位换算未找到")
		return
	}
	services.LogAction("update", "更新单位换算", "unit_conversion", id, nil)

	resp := models.Success(nil)
	if warning != "" {
		resp.Message = warning
	}
	c.JSON(http.StatusOK, resp)
}

func DeleteUnitConversion(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	result, err := database.DB.Exec(`DELETE FROM unit_conversions WHERE id=?`, id)
	if err != nil {
		serverError(c, err)
		return
	}
	if n, _ := result.RowsAffected(); n == 0 {
		notFound(c, "单位换算未找到")
		return
	}
	services.LogAction("delete", "删除单位换算", "unit_conversion", id, nil)
	c.JSON(http.StatusOK, models.Success(nil))
}
