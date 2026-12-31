package services

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"labtrace/internal/database"
)

// TrendDataPoint represents a single data point in a trend chart.
//
// 【契约变更】ConvertedValue 改为 *float64：定性/不可解析/删失值时为
// nil（JSON null），前端应跳过这些点而不是画成 0。此前 float64 零值
// 使「阳性」等结果在趋势图上假跌到零。Censored/CensorBound 标注
// <0.5 这类删失值，ValueKnown 表示是否有可绘制的精确数值。
type TrendDataPoint struct {
	ReportID        int64    `json:"report_id"`
	ReportItemID    int64    `json:"report_item_id"`
	TestItemID      int64    `json:"test_item_id"`
	TestItemName    string   `json:"test_item_name"`
	SampleDate      string   `json:"sample_date"`
	HospitalName    string   `json:"hospital_name"`
	OriginalValue   string   `json:"original_value"`
	ConvertedValue  *float64 `json:"converted_value"`
	ValueKnown      bool     `json:"value_known"`
	Censored        string   `json:"censored,omitempty"`     // "<" | ">" | "≤" | "≥"
	CensorBound     *float64 `json:"censor_bound,omitempty"` // 删失界限值
	Unit            string   `json:"unit"`                   // ConvertedValue 对应的单位
	OriginalUnit    string   `json:"original_unit"`
	UnitConverted   bool     `json:"unit_converted,omitempty"`
	Flag            string   `json:"flag"`
	RefMin          *float64 `json:"ref_min,omitempty"`
	RefMax          *float64 `json:"ref_max,omitempty"`
	RefIntervalText string   `json:"ref_interval_text"`
	AgeAtSample     float64  `json:"age_at_sample"` // -1 表示未知
	AgeKnown        bool     `json:"age_known"`
}

// GetTrendData retrieves trend data for a subject and test item across all reports.
// If testItemID is 0, returns all test items for the subject.
func GetTrendData(subjectID, testItemID int64, dateFrom, dateTo string) ([]TrendDataPoint, error) {
	if database.DB == nil {
		return nil, fmt.Errorf("database not open")
	}
	query := `
		SELECT lr.id, ri.id, COALESCE(ri.test_item_id, 0), COALESCE(NULLIF(ri.test_item_name, ''), ti.standard_name, ''),
			lr.sample_date, COALESCE(h.name, ''),
			ri.original_value, ri.normalized_value,
			COALESCE(ri.original_unit, ''), COALESCE(ri.normalized_unit, ''),
			COALESCE(ti.default_unit, ''),
			ri.flag,
			ri.ref_interval_text,
			ref.value_min, ref.value_max,
			s.birth_date
		FROM report_items ri
		JOIN lab_reports lr ON lr.id = ri.report_id
		LEFT JOIN hospitals h ON h.id = lr.hospital_id
		JOIN subjects s ON s.id = lr.subject_id
		LEFT JOIN test_items ti ON ti.id = ri.test_item_id
		LEFT JOIN reference_intervals ref ON ref.id = ri.ref_interval_id
		WHERE lr.subject_id = ? AND lr.ocr_status = 'imported'
	`
	args := []interface{}{subjectID}

	if testItemID > 0 {
		query += ` AND ri.test_item_id = ?`
		args = append(args, testItemID)
	}
	if dateFrom != "" {
		query += ` AND lr.sample_date >= ?`
		args = append(args, dateFrom)
	}
	if dateTo != "" {
		query += ` AND lr.sample_date <= ?`
		args = append(args, dateTo)
	}
	query += ` ORDER BY lr.sample_date ASC, ri.test_item_id ASC, ri.id ASC`

	// 预加载单位换算表：主查询 rows 打开期间再查 DB 会占第二个连接，
	// MaxOpenConns=2 下两个并发趋势请求可能互相等连接而死锁。
	conversions := loadUnitConversions()

	rows, err := database.DB.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	points := []TrendDataPoint{}
	for rows.Next() {
		var p TrendDataPoint
		var normValue, refMin, refMax sql.NullFloat64
		var normalizedUnit, defaultUnit, birthDate string

		if err := rows.Scan(&p.ReportID, &p.ReportItemID, &p.TestItemID, &p.TestItemName,
			&p.SampleDate, &p.HospitalName,
			&p.OriginalValue, &normValue,
			&p.OriginalUnit, &normalizedUnit, &defaultUnit,
			&p.Flag, &p.RefIntervalText,
			&refMin, &refMax,
			&birthDate); err != nil {
			return nil, fmt.Errorf("scan trend row: %w", err)
		}

		p.OriginalUnit = strings.TrimRight(p.OriginalUnit, "/")
		if refMin.Valid {
			v := refMin.Float64
			p.RefMin = &v
		}
		if refMax.Valid {
			v := refMax.Float64
			p.RefMax = &v
		}

		if age, err := CalcAgeYearsE(birthDate, p.SampleDate); err == nil {
			p.AgeAtSample = age
			p.AgeKnown = true
		} else {
			p.AgeAtSample = -1
		}

		// 数值与单位：优先已入库的 normalized；否则解析原始值，
		// 单位与默认单位不同时尝试按 unit_conversions 换算，避免混单位画一条线。
		switch {
		case normValue.Valid:
			v := normValue.Float64
			p.ConvertedValue = &v
			p.ValueKnown = true
			p.Unit = normalizedUnit
			if p.Unit == "" {
				p.Unit = defaultUnit
			}
			p.UnitConverted = normalizeUnitKey(p.Unit) != normalizeUnitKey(p.OriginalUnit)
		default:
			if v, censored, ok := parseCensoredValue(p.OriginalValue); ok && censored != "" {
				// 删失值不冒充精确值：不给 ConvertedValue，只标注界限
				p.Censored = censored
				bound := v
				p.CensorBound = &bound
				p.Unit = p.OriginalUnit
			} else if ok {
				p.Unit = p.OriginalUnit
				converted := v
				if p.TestItemID > 0 && defaultUnit != "" &&
					normalizeUnitKey(p.OriginalUnit) != normalizeUnitKey(defaultUnit) {
					if cv, cu, found := convertWithConversions(conversions, p.TestItemID, v, p.OriginalUnit); found {
						converted = cv
						p.Unit = cu
						p.UnitConverted = true
					}
					// 换算失败/无规则：保留原始值与原始单位，由 Unit 字段明示，
					// 前端不应把不同 Unit 的点连成同一序列。
				}
				p.ConvertedValue = &converted
				p.ValueKnown = true
			} else {
				// 定性/不可解析：ConvertedValue 保持 nil，绝不画成 0
				p.Unit = p.OriginalUnit
			}
		}
		p.Unit = strings.TrimRight(p.Unit, "/")

		// OCR 参考区间文本只在「无数据库区间」且「值未换算（仍在原始单位）」
		// 时使用：此前无条件覆盖数据库区间，且换算后量纲不一致导致参考带全错。
		if p.RefMin == nil && p.RefMax == nil && !p.UnitConverted && p.RefIntervalText != "" {
			if min, max, ok := parseRefRangePtr(p.RefIntervalText); ok {
				p.RefMin = min
				p.RefMax = max
			}
		}

		// flag 缺失时按参考区间补算（仅精确数值；单边区间也可判定）
		if p.Flag == "" && p.ConvertedValue != nil && (p.RefMin != nil || p.RefMax != nil) {
			switch {
			case p.RefMin != nil && *p.ConvertedValue < *p.RefMin:
				p.Flag = "L"
			case p.RefMax != nil && *p.ConvertedValue > *p.RefMax:
				p.Flag = "H"
			default:
				p.Flag = "normal"
			}
		}

		points = append(points, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return points, nil
}

// CalcAgeYears 计算采样时的年龄（岁）。
// 【行为变更】日期无效或采样早于出生时返回 -1（未知），不再返回 0——
// 此前无效日期与新生儿不可区分，会误套婴儿参考区间。
// 新代码应优先用 CalcAgeYearsE 显式处理错误。
func CalcAgeYears(birthDate, sampleDate string) float64 {
	age, err := CalcAgeYearsE(birthDate, sampleDate)
	if err != nil {
		return -1
	}
	return age
}

// CalcAgeYearsE 计算采样时年龄（岁，含小数部分），按日历年龄计算：
// 整岁 + 距上个生日的天数 / 本岁年天数，生日临界点不差天。
// 支持带时间的日期（2006-01-02 15:04:05、RFC3339、2026年1月2日等）。
func CalcAgeYearsE(birthDate, sampleDate string) (float64, error) {
	birth, err := parseDateStr(birthDate)
	if err != nil {
		return 0, fmt.Errorf("invalid birth date %q: %w", birthDate, err)
	}
	sample, err := parseDateStr(sampleDate)
	if err != nil {
		return 0, fmt.Errorf("invalid sample date %q: %w", sampleDate, err)
	}
	// 只按日期比较，忽略时分秒
	birth = time.Date(birth.Year(), birth.Month(), birth.Day(), 0, 0, 0, 0, time.UTC)
	sample = time.Date(sample.Year(), sample.Month(), sample.Day(), 0, 0, 0, 0, time.UTC)
	if sample.Before(birth) {
		return 0, fmt.Errorf("sample date %s before birth date %s", sampleDate, birthDate)
	}
	years := sample.Year() - birth.Year()
	anniv := time.Date(sample.Year(), birth.Month(), birth.Day(), 0, 0, 0, 0, time.UTC)
	if sample.Before(anniv) {
		years--
		anniv = time.Date(sample.Year()-1, birth.Month(), birth.Day(), 0, 0, 0, 0, time.UTC)
	}
	nextAnniv := time.Date(anniv.Year()+1, birth.Month(), birth.Day(), 0, 0, 0, 0, time.UTC)
	frac := float64(sample.Sub(anniv)) / float64(nextAnniv.Sub(anniv))
	return float64(years) + frac, nil
}

func parseDateStr(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, errors.New("empty date")
	}
	formats := []string{
		"2006-01-02", "2006/01/02", "2006.01.02",
		"2006-01-02 15:04:05", "2006-01-02 15:04",
		"2006/01/02 15:04:05", "2006/01/02 15:04",
		"2006-1-2", "2006/1/2",
		time.RFC3339, "2006-01-02T15:04:05",
		"2006年01月02日", "2006年1月2日",
	}
	for _, f := range formats {
		if t, err := time.Parse(f, s); err == nil {
			return t, nil
		}
	}
	// 带时间但格式未覆盖时，截取日期部分再试
	if len(s) > 10 {
		if t, err := time.Parse("2006-01-02", s[:10]); err == nil {
			return t, nil
		}
	}
	return time.Time{}, errors.New("invalid date format")
}

// parseRefRangePtr 解析参考区间文本，支持负数、单边（≤5、<5、≥10）、
// 全角 ～、—、– 分隔符。返回的指针为 nil 表示该侧无界。
func parseRefRangePtr(s string) (min, max *float64, ok bool) {
	s = strings.TrimSpace(normalizeFullWidthDigits(s))
	s = strings.ReplaceAll(s, ",", "")
	if s == "" {
		return nil, nil, false
	}
	// 单边：≤5 / <5 / ≥10 / >10
	for _, p := range []string{"≤", "<=", "<"} {
		if strings.HasPrefix(s, p) {
			if v, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimPrefix(s, p)), 64); err == nil {
				return nil, &v, true
			}
			return nil, nil, false
		}
	}
	for _, p := range []string{"≥", ">=", ">"} {
		if strings.HasPrefix(s, p) {
			if v, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimPrefix(s, p)), 64); err == nil {
				return &v, nil, true
			}
			return nil, nil, false
		}
	}
	// 双边：找分隔符。负数下限以 - 开头，分隔符是中间的 -/~/～/—/–。
	// 从第二个字符起查找，避免把负号当分隔符。
	runes := []rune(s)
	for i := 1; i < len(runes); i++ {
		switch runes[i] {
		case '~', '～', '—', '–':
			a, err1 := strconv.ParseFloat(strings.TrimSpace(string(runes[:i])), 64)
			b, err2 := strconv.ParseFloat(strings.TrimSpace(string(runes[i+1:])), 64)
			if err1 == nil && err2 == nil {
				return &a, &b, true
			}
			return nil, nil, false
		case '-':
			// 形如 -5--1 或 3.5-9.5：分隔符后的负号属于上限
			a, err1 := strconv.ParseFloat(strings.TrimSpace(string(runes[:i])), 64)
			b, err2 := strconv.ParseFloat(strings.TrimSpace(string(runes[i+1:])), 64)
			if err1 == nil && err2 == nil {
				return &a, &b, true
			}
			// 可能是科学计数法中的负号等，继续找下一个分隔符
		}
	}
	return nil, nil, false
}

// parseRefRange 兼容旧签名：仅双边区间返回 ok。
func parseRefRange(s string) (min, max float64, ok bool) {
	lo, hi, ok := parseRefRangePtr(s)
	if !ok || lo == nil || hi == nil {
		return 0, 0, false
	}
	return *lo, *hi, true
}

type unitConversionRule struct {
	sourceUnit string
	targetUnit string
	formula    string
}

// loadUnitConversions 一次性加载全部单位换算规则（量小），失败返回空表。
func loadUnitConversions() map[int64][]unitConversionRule {
	out := make(map[int64][]unitConversionRule)
	rows, err := database.DB.Query(
		`SELECT test_item_id, source_unit, target_unit, formula FROM unit_conversions ORDER BY id`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var r unitConversionRule
		if err := rows.Scan(&id, &r.sourceUnit, &r.targetUnit, &r.formula); err != nil {
			return out
		}
		out[id] = append(out[id], r)
	}
	if err := rows.Err(); err != nil {
		log.Printf("[trend] 加载单位换算表失败: %v", err)
		return make(map[int64][]unitConversionRule)
	}
	return out
}

func convertWithConversions(conversions map[int64][]unitConversionRule, testItemID int64, v float64, originalUnit string) (float64, string, bool) {
	want := normalizeUnitKey(originalUnit)
	for _, r := range conversions[testItemID] {
		if normalizeUnitKey(r.sourceUnit) != want {
			continue
		}
		converted, err := EvalSimpleExpr(r.formula, v)
		if err != nil {
			return 0, "", false
		}
		return converted, r.targetUnit, true
	}
	return 0, "", false
}
