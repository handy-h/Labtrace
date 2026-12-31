package handlers

import (
	"database/sql"
	"math"
	"net/http"
	"strings"

	"labtrace/internal/database"
	"labtrace/internal/models"
	"labtrace/internal/services"

	"github.com/gin-gonic/gin"
)

// --- TestItem CRUD ---

func validateTestItem(c *gin.Context, it *models.TestItem) bool {
	it.StandardName = strings.TrimSpace(it.StandardName)
	it.Code = strings.TrimSpace(it.Code)
	if it.StandardName == "" {
		badRequest(c, "项目标准名不能为空")
		return false
	}
	if it.Code == "" {
		// 前端表单允许不填编码：按项目名生成，避免空编码唯一约束冲突。
		it.Code = strings.ReplaceAll(strings.ToUpper(it.StandardName), " ", "_")
	}
	if it.ValueType == "" {
		it.ValueType = "numeric"
	}
	switch it.ValueType {
	case "numeric", "titer", "qualitative":
	default:
		badRequest(c, "value_type 必须为 numeric、titer 或 qualitative")
		return false
	}
	return true
}

func ListTestItems(c *gin.Context) {
	category := c.Query("category")
	page, pageSize, paginated, ok := parsePagination(c)
	if !ok {
		return
	}

	query := `SELECT id, code, standard_name, COALESCE(category,''), COALESCE(default_unit,''), value_type, created_at FROM test_items`
	args := []interface{}{}

	if category != "" {
		query += ` WHERE category = ?`
		args = append(args, category)
	}
	query += ` ORDER BY code`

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

	items := []models.TestItem{}
	for rows.Next() {
		var it models.TestItem
		if err := rows.Scan(&it.ID, &it.Code, &it.StandardName, &it.Category, &it.DefaultUnit, &it.ValueType, &it.CreatedAt); err != nil {
			serverError(c, err)
			return
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		serverError(c, err)
		return
	}
	respondList(c, items, total, page, pageSize, paginated)
}

func CreateTestItem(c *gin.Context) {
	var it models.TestItem
	if !bindJSON(c, &it) || !validateTestItem(c, &it) {
		return
	}

	result, err := database.DB.Exec(
		`INSERT INTO test_items (code, standard_name, category, default_unit, value_type) VALUES (?, ?, ?, ?, ?)`,
		it.Code, it.StandardName, it.Category, it.DefaultUnit, it.ValueType,
	)
	if err != nil {
		serverError(c, err)
		return
	}
	id, _ := result.LastInsertId()
	it.ID = id
	services.LogAction("create", "创建检验项目", "test_item", id, nil)
	c.JSON(http.StatusCreated, models.Success(it))
}

func UpdateTestItem(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var it models.TestItem
	if !bindJSON(c, &it) || !validateTestItem(c, &it) {
		return
	}
	result, err := database.DB.Exec(
		`UPDATE test_items SET code=?, standard_name=?, category=?, default_unit=?, value_type=? WHERE id=?`,
		it.Code, it.StandardName, it.Category, it.DefaultUnit, it.ValueType, id,
	)
	if err != nil {
		serverError(c, err)
		return
	}
	if n, _ := result.RowsAffected(); n == 0 {
		notFound(c, "检验项目未找到")
		return
	}
	services.LogAction("update", "更新检验项目", "test_item", id, nil)
	c.JSON(http.StatusOK, models.Success(nil))
}

// DeleteTestItem removes a test item; aliases/reference intervals/unit
// conversions cascade, report items keep existing with test_item_id NULL.
func DeleteTestItem(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	result, err := database.DB.Exec(`DELETE FROM test_items WHERE id=?`, id)
	if err != nil {
		serverError(c, err)
		return
	}
	if n, _ := result.RowsAffected(); n == 0 {
		notFound(c, "检验项目未找到")
		return
	}
	services.LogAction("delete", "删除检验项目", "test_item", id, nil)
	c.JSON(http.StatusOK, models.Success(nil))
}

// --- TestItemAlias CRUD ---

func ListAliases(c *gin.Context) {
	itemID, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	page, pageSize, paginated, ok := parsePagination(c)
	if !ok {
		return
	}

	query := `SELECT id, test_item_id, hospital_id, alias_name, created_at FROM test_item_aliases WHERE test_item_id = ? ORDER BY alias_name`
	args := []interface{}{itemID}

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

	aliases := []models.TestItemAlias{}
	for rows.Next() {
		var a models.TestItemAlias
		var hospID sql.NullInt64
		if err := rows.Scan(&a.ID, &a.TestItemID, &hospID, &a.AliasName, &a.CreatedAt); err != nil {
			serverError(c, err)
			return
		}
		if hospID.Valid {
			a.HospitalID = &hospID.Int64
		}
		aliases = append(aliases, a)
	}
	if err := rows.Err(); err != nil {
		serverError(c, err)
		return
	}
	respondList(c, aliases, total, page, pageSize, paginated)
}

func CreateAlias(c *gin.Context) {
	itemID, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var a models.TestItemAlias
	if !bindJSON(c, &a) {
		return
	}
	a.AliasName = strings.TrimSpace(a.AliasName)
	if a.AliasName == "" {
		badRequest(c, "别名不能为空")
		return
	}
	if exists, err := rowExists(`SELECT COUNT(*) FROM test_items WHERE id = ?`, itemID); err != nil {
		serverError(c, err)
		return
	} else if !exists {
		notFound(c, "检验项目未找到")
		return
	}
	if a.HospitalID != nil {
		if *a.HospitalID <= 0 {
			a.HospitalID = nil
		} else if exists, err := hospitalExists(*a.HospitalID); err != nil {
			serverError(c, err)
			return
		} else if !exists {
			badRequest(c, "指定的医院不存在")
			return
		}
	}

	result, err := database.DB.Exec(
		`INSERT INTO test_item_aliases (test_item_id, hospital_id, alias_name) VALUES (?, ?, ?)`,
		itemID, a.HospitalID, a.AliasName,
	)
	if err != nil {
		serverError(c, err)
		return
	}
	id, _ := result.LastInsertId()
	a.ID = id
	a.TestItemID = itemID
	services.LogAction("create", "创建项目别名", "test_item_alias", id, nil)
	c.JSON(http.StatusCreated, models.Success(a))
}

func DeleteAlias(c *gin.Context) {
	id, ok := parseIDParam(c, "aliasId")
	if !ok {
		return
	}
	result, err := database.DB.Exec(`DELETE FROM test_item_aliases WHERE id=?`, id)
	if err != nil {
		serverError(c, err)
		return
	}
	if n, _ := result.RowsAffected(); n == 0 {
		notFound(c, "别名未找到")
		return
	}
	services.LogAction("delete", "删除项目别名", "test_item_alias", id, nil)
	c.JSON(http.StatusOK, models.Success(nil))
}

// --- ReferenceInterval CRUD ---

func validateRefInterval(c *gin.Context, ri *models.ReferenceInterval) bool {
	if ri.Gender == "" {
		ri.Gender = "不限"
	}
	switch ri.Gender {
	case "男", "女", "不限":
	default:
		badRequest(c, "gender 必须为男、女或不限")
		return false
	}
	if ri.AgeUnit == "" {
		ri.AgeUnit = "岁"
	}
	if ri.AgeUnit != "岁" && ri.AgeUnit != "月" && ri.AgeUnit != "天" {
		badRequest(c, "age_unit 必须为岁、月或天")
		return false
	}
	if ri.ValueType == "" {
		ri.ValueType = "numeric"
	}
	switch ri.ValueType {
	case "numeric", "titer", "qualitative":
	default:
		badRequest(c, "value_type 必须为 numeric、titer 或 qualitative")
		return false
	}
	for _, p := range []*float64{ri.AgeMin, ri.AgeMax, ri.ValueMin, ri.ValueMax} {
		if p != nil && (math.IsNaN(*p) || math.IsInf(*p, 0)) {
			badRequest(c, "区间数值无效")
			return false
		}
	}
	if ri.AgeMin != nil && *ri.AgeMin < 0 {
		badRequest(c, "age_min 不能为负数")
		return false
	}
	if ri.AgeMax != nil && *ri.AgeMax < 0 {
		badRequest(c, "age_max 不能为负数")
		return false
	}
	if ri.AgeMin != nil && ri.AgeMax != nil && *ri.AgeMin > *ri.AgeMax {
		badRequest(c, "age_min 不能大于 age_max")
		return false
	}
	if ri.ValueMin != nil && ri.ValueMax != nil && *ri.ValueMin > *ri.ValueMax {
		badRequest(c, "value_min 不能大于 value_max")
		return false
	}
	return true
}

func ListRefIntervals(c *gin.Context) {
	itemID, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	page, pageSize, paginated, ok := parsePagination(c)
	if !ok {
		return
	}

	query := `SELECT id, test_item_id, gender, age_min, age_max, age_unit, value_min, value_max, value_type, COALESCE(qualitative_value,''), created_at
		FROM reference_intervals WHERE test_item_id = ? ORDER BY gender, age_min`
	args := []interface{}{itemID}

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

	intervals := []models.ReferenceInterval{}
	for rows.Next() {
		var ri models.ReferenceInterval
		var ageMin, ageMax, valMin, valMax sql.NullFloat64
		if err := rows.Scan(&ri.ID, &ri.TestItemID, &ri.Gender, &ageMin, &ageMax, &ri.AgeUnit, &valMin, &valMax, &ri.ValueType, &ri.QualitativeValue, &ri.CreatedAt); err != nil {
			serverError(c, err)
			return
		}
		if ageMin.Valid {
			ri.AgeMin = &ageMin.Float64
		}
		if ageMax.Valid {
			ri.AgeMax = &ageMax.Float64
		}
		if valMin.Valid {
			ri.ValueMin = &valMin.Float64
		}
		if valMax.Valid {
			ri.ValueMax = &valMax.Float64
		}
		intervals = append(intervals, ri)
	}
	if err := rows.Err(); err != nil {
		serverError(c, err)
		return
	}
	respondList(c, intervals, total, page, pageSize, paginated)
}

func CreateRefInterval(c *gin.Context) {
	itemID, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var ri models.ReferenceInterval
	if !bindJSON(c, &ri) || !validateRefInterval(c, &ri) {
		return
	}
	if exists, err := rowExists(`SELECT COUNT(*) FROM test_items WHERE id = ?`, itemID); err != nil {
		serverError(c, err)
		return
	} else if !exists {
		notFound(c, "检验项目未找到")
		return
	}

	result, err := database.DB.Exec(
		`INSERT INTO reference_intervals (test_item_id, gender, age_min, age_max, age_unit, value_min, value_max, value_type, qualitative_value)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		itemID, ri.Gender, ri.AgeMin, ri.AgeMax, ri.AgeUnit, ri.ValueMin, ri.ValueMax, ri.ValueType, ri.QualitativeValue,
	)
	if err != nil {
		serverError(c, err)
		return
	}
	id, _ := result.LastInsertId()
	ri.ID = id
	ri.TestItemID = itemID // 以路径参数为准，不回显请求体里的值
	services.LogAction("create", "创建参考区间", "reference_interval", id, nil)
	c.JSON(http.StatusCreated, models.Success(ri))
}

func UpdateRefInterval(c *gin.Context) {
	id, ok := parseIDParam(c, "refId")
	if !ok {
		return
	}
	var ri models.ReferenceInterval
	if !bindJSON(c, &ri) || !validateRefInterval(c, &ri) {
		return
	}
	result, err := database.DB.Exec(
		`UPDATE reference_intervals SET gender=?, age_min=?, age_max=?, age_unit=?, value_min=?, value_max=?, value_type=?, qualitative_value=? WHERE id=?`,
		ri.Gender, ri.AgeMin, ri.AgeMax, ri.AgeUnit, ri.ValueMin, ri.ValueMax, ri.ValueType, ri.QualitativeValue, id,
	)
	if err != nil {
		serverError(c, err)
		return
	}
	if n, _ := result.RowsAffected(); n == 0 {
		notFound(c, "参考区间未找到")
		return
	}
	services.LogAction("update", "更新参考区间", "reference_interval", id, nil)
	c.JSON(http.StatusOK, models.Success(nil))
}

func DeleteRefInterval(c *gin.Context) {
	id, ok := parseIDParam(c, "refId")
	if !ok {
		return
	}
	result, err := database.DB.Exec(`DELETE FROM reference_intervals WHERE id=?`, id)
	if err != nil {
		serverError(c, err)
		return
	}
	if n, _ := result.RowsAffected(); n == 0 {
		notFound(c, "参考区间未找到")
		return
	}
	services.LogAction("delete", "删除参考区间", "reference_interval", id, nil)
	c.JSON(http.StatusOK, models.Success(nil))
}
