package services

import (
	"database/sql"
	"fmt"
	"log"
	"math"
	"strconv"
	"strings"

	"labtrace/internal/database"
	"labtrace/internal/models"
)

const refIntervalColumns = `id, test_item_id, gender, age_min, age_max, age_unit, value_min, value_max, value_type, qualitative_value, created_at`

// MatchReference finds the best matching reference interval for a test item
// given the subject's gender and age at sample time (in years).
// ageAtSample < 0 表示年龄未知：只匹配无年龄界限的区间。
func MatchReference(testItemID int64, gender string, ageAtSample float64) (*models.ReferenceInterval, error) {
	if database.DB == nil {
		return nil, fmt.Errorf("database not open")
	}
	candidates, err := loadReferenceIntervals(database.DB,
		`SELECT `+refIntervalColumns+` FROM reference_intervals WHERE test_item_id = ? ORDER BY id`, testItemID)
	if err != nil {
		return nil, err
	}
	return MatchBestRef(candidates, gender, ageAtSample), nil
}

// rowQueryer 让同一段只读查询逻辑同时适配 *sql.DB 与 *sql.Tx。
// MaxOpenConns=2 时，若在持有写事务时再用全局 *sql.DB 查询，
// 两个并发请求会各占一个连接后互相等待 → 永久阻塞。
// 因此凡是「已在事务中」的调用方都必须走 Tx 版本查询。
type rowQueryer interface {
	Query(query string, args ...interface{}) (*sql.Rows, error)
}

// LoadReferenceIntervals 批量加载多个 test_item 的参考区间，返回按 test_item_id 分组的 map。
func LoadReferenceIntervals(testItemIDs []int64) (map[int64][]models.ReferenceInterval, error) {
	if database.DB == nil {
		return nil, fmt.Errorf("database not open")
	}
	return loadReferenceIntervalsByIDs(database.DB, testItemIDs)
}

// LoadReferenceIntervalsTx 与 LoadReferenceIntervals 等价，但在指定事务内执行查询。
func LoadReferenceIntervalsTx(tx *sql.Tx, testItemIDs []int64) (map[int64][]models.ReferenceInterval, error) {
	return loadReferenceIntervalsByIDs(tx, testItemIDs)
}

func loadReferenceIntervalsByIDs(q rowQueryer, testItemIDs []int64) (map[int64][]models.ReferenceInterval, error) {
	result := make(map[int64][]models.ReferenceInterval, len(testItemIDs))
	if len(testItemIDs) == 0 {
		return result, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(testItemIDs)), ",")
	args := make([]interface{}, len(testItemIDs))
	for i, id := range testItemIDs {
		args[i] = id
	}
	list, err := loadReferenceIntervals(q,
		fmt.Sprintf(`SELECT `+refIntervalColumns+` FROM reference_intervals WHERE test_item_id IN (%s) ORDER BY id`, placeholders),
		args...)
	if err != nil {
		return nil, err
	}
	for _, ri := range list {
		result[ri.TestItemID] = append(result[ri.TestItemID], ri)
	}
	return result, nil
}

func loadReferenceIntervals(q rowQueryer, query string, args ...interface{}) ([]models.ReferenceInterval, error) {
	rows, err := q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []models.ReferenceInterval
	for rows.Next() {
		var ri models.ReferenceInterval
		var ageMin, ageMax, valMin, valMax interface{}
		var gender, ageUnit, valueType, qualValue, createdAt sql.NullString
		if err := rows.Scan(&ri.ID, &ri.TestItemID, &gender, &ageMin, &ageMax, &ageUnit, &valMin, &valMax, &valueType, &qualValue, &createdAt); err != nil {
			return nil, err
		}
		ri.Gender = gender.String
		ri.AgeUnit = ageUnit.String
		ri.ValueType = valueType.String
		ri.QualitativeValue = qualValue.String
		ri.CreatedAt = createdAt.String
		ri.AgeMin = float64Ptr(ageMin)
		ri.AgeMax = float64Ptr(ageMax)
		ri.ValueMin = float64Ptr(valMin)
		ri.ValueMax = float64Ptr(valMax)
		list = append(list, ri)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return list, nil
}

// MatchBestRef 从已加载的候选列表中选出最佳参考区间（内存操作，不查 DB）。
// 规则：性别精确 > 不限；年龄界限越具体越优先；同分时年龄区间更窄者优先，
// 再同分取 id 最小者——结果完全确定，不随查询顺序漂移。
func MatchBestRef(candidates []models.ReferenceInterval, gender string, ageAtSample float64) *models.ReferenceInterval {
	var best *models.ReferenceInterval
	bestScore := -1
	bestWidth := math.Inf(1)
	for i := range candidates {
		score, width, ok := scoreRefInterval(&candidates[i], gender, ageAtSample)
		if !ok {
			continue
		}
		if score > bestScore ||
			(score == bestScore && width < bestWidth) ||
			(score == bestScore && width == bestWidth && best != nil && candidates[i].ID < best.ID) {
			bestScore = score
			bestWidth = width
			best = &candidates[i]
		}
	}
	return best
}

// ageInUnit 把以岁计的年龄换算到区间配置的年龄单位。
func ageInUnit(ageYears float64, unit string) float64 {
	switch unit {
	case "天":
		return ageYears * 365.25
	case "月":
		return ageYears * 12
	default: // 岁 或空
		return ageYears
	}
}

// scoreRefInterval 返回 (分数, 年龄区间宽度[岁], 是否匹配)。
// 修复：此前完全忽略 AgeUnit（新生儿按天配置的区间拿去和岁比较）、
// 单边年龄界限不生效、同分取无序第一条。
func scoreRefInterval(ri *models.ReferenceInterval, gender string, ageAtSample float64) (int, float64, bool) {
	score := 0
	if ri.Gender == gender {
		score += 10
	} else if ri.Gender == "不限" || ri.Gender == "" {
		score += 5
	} else {
		return 0, 0, false
	}

	hasMin := ri.AgeMin != nil
	hasMax := ri.AgeMax != nil
	if !hasMin && !hasMax {
		return score + 2, math.Inf(1), true
	}
	if ageAtSample < 0 {
		// 年龄未知：带年龄界限的区间不匹配，避免误套婴儿/成人区间
		return 0, 0, false
	}
	age := ageInUnit(ageAtSample, ri.AgeUnit)
	if hasMin && age < *ri.AgeMin {
		return 0, 0, false
	}
	if hasMax && age > *ri.AgeMax {
		return 0, 0, false
	}
	// 宽度换算回岁，用于同分时更窄优先；单边界限宽度视为无穷大
	width := math.Inf(1)
	if hasMin && hasMax {
		width = widthInYears(*ri.AgeMax-*ri.AgeMin, ri.AgeUnit)
		score += 10
	} else {
		score += 7
	}
	return score, width, true
}

// widthInYears 把区间配置单位下的年龄宽度换算回岁。
func widthInYears(width float64, unit string) float64 {
	switch unit {
	case "天":
		return width / 365.25
	case "月":
		return width / 12
	default:
		return width
	}
}

func float64Ptr(v interface{}) *float64 {
	if v == nil {
		return nil
	}
	switch val := v.(type) {
	case float64:
		return &val
	case float32:
		f := float64(val)
		return &f
	case int64:
		f := float64(val)
		return &f
	case int:
		f := float64(val)
		return &f
	case []byte:
		return parseFloatPtr(string(val))
	case string:
		return parseFloatPtr(val)
	default:
		log.Printf("[reference] 警告：无法解析的数值类型 %T (%v)，参考区间界限被忽略", v, v)
		return nil
	}
}

// parseFloatPtr 解析以 TEXT 存储的数值（导入/手工改库时可能出现），
// 此前静默返回 nil 使区间变无界、flag 误判正常。
func parseFloatPtr(s string) *float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		log.Printf("[reference] 警告：参考区间数值 %q 无法解析，界限被忽略", s)
		return nil
	}
	return &f
}
