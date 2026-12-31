package services

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"labtrace/internal/database"
	"labtrace/internal/models"
)

// 单位换算公式：x 为原始值，支持 x*系数、x/系数、x+系数、x-系数、系数*x、系数/x。
// 系数支持空格、负数、科学计数法（如 x * 1.8e1、x*-2、-0.5*x）。
var (
	reUnitNum   = `[-+]?(?:\d+\.?\d*|\.\d+)(?:[eE][-+]?\d+)?`
	reUnitExpr1 = regexp.MustCompile(`^x\s*([*/+\-])\s*(` + reUnitNum + `)$`)
	reUnitExpr2 = regexp.MustCompile(`^(` + reUnitNum + `)\s*([*/])\s*x$`)
)

// EvalSimpleExpr evaluates a simple formula like "x*18.0", "x / 18", "x+5", "x-3", "-2*x".
func EvalSimpleExpr(formula string, x float64) (float64, error) {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return 0, fmt.Errorf("invalid input value: %v", x)
	}
	f := strings.TrimSpace(formula)
	// 容忍一层外括号：(x*18)
	if strings.HasPrefix(f, "(") && strings.HasSuffix(f, ")") {
		f = strings.TrimSpace(f[1 : len(f)-1])
	}
	if f == "x" || f == "X" {
		return x, nil
	}
	f = strings.ReplaceAll(f, "X", "x")

	var result float64
	if m := reUnitExpr1.FindStringSubmatch(f); m != nil {
		num, err := strconv.ParseFloat(m[2], 64)
		if err != nil {
			return 0, fmt.Errorf("invalid number: %s", m[2])
		}
		switch m[1] {
		case "*":
			result = x * num
		case "/":
			if num == 0 {
				return 0, fmt.Errorf("division by zero")
			}
			result = x / num
		case "+":
			result = x + num
		case "-":
			result = x - num
		}
	} else if m := reUnitExpr2.FindStringSubmatch(f); m != nil {
		num, err := strconv.ParseFloat(m[1], 64)
		if err != nil {
			return 0, fmt.Errorf("invalid number: %s", m[1])
		}
		switch m[2] {
		case "*":
			result = num * x
		case "/":
			if x == 0 {
				return 0, fmt.Errorf("division by zero")
			}
			result = num / x
		}
	} else {
		return 0, fmt.Errorf("unsupported formula format: %s (supported: x*coeff, x/coeff, x+coeff, x-coeff, coeff*x)", formula)
	}

	if math.IsNaN(result) || math.IsInf(result, 0) {
		return 0, fmt.Errorf("formula result is not finite: %s with x=%v", formula, x)
	}
	return result, nil
}

// normalizeUnitKey 归一化单位以便比较：去空白、μ/µ 统一为 u、转小写。
func normalizeUnitKey(u string) string {
	u = strings.TrimSpace(u)
	u = strings.ReplaceAll(u, "μ", "u")
	u = strings.ReplaceAll(u, "µ", "u")
	u = strings.ReplaceAll(u, " ", "")
	return strings.ToLower(u)
}

// ConvertToNormalized 把原始结果按 unit_conversions 配置换算为标准化值。
// 此前全仓没有任何地方写 normalized_value，换算配置配了也白配，
// flag/趋势只能拿原始值与默认单位区间比较。handlers 入库/编辑条目时
// 应调用本函数（或 NormalizeReportItem）填充 normalized_value/unit。
//
// 返回 (标准化值, 标准化单位, 是否找到换算规则, error)。
// 未找到规则时返回 (nil, "", false, nil)，调用方保留原始值即可。
func ConvertToNormalized(testItemID int64, originalValue, originalUnit string) (*float64, string, bool, error) {
	if testItemID <= 0 || strings.TrimSpace(originalUnit) == "" {
		return nil, "", false, nil
	}
	v, censored, ok := parseCensoredValue(originalValue)
	if !ok || censored != "" {
		// 定性/删失值不做数值换算
		return nil, "", false, nil
	}
	if database.DB == nil {
		return nil, "", false, fmt.Errorf("database not open")
	}
	rows, err := database.DB.Query(
		`SELECT source_unit, target_unit, formula FROM unit_conversions WHERE test_item_id = ? ORDER BY id`,
		testItemID,
	)
	if err != nil {
		return nil, "", false, err
	}
	defer rows.Close()

	want := normalizeUnitKey(originalUnit)
	for rows.Next() {
		var src, dst, formula string
		if err := rows.Scan(&src, &dst, &formula); err != nil {
			return nil, "", false, err
		}
		if normalizeUnitKey(src) != want {
			continue
		}
		converted, err := EvalSimpleExpr(formula, v)
		if err != nil {
			return nil, "", false, fmt.Errorf("unit conversion %s->%s formula %q: %w", src, dst, formula, err)
		}
		return &converted, dst, true, nil
	}
	if err := rows.Err(); err != nil {
		return nil, "", false, err
	}
	return nil, "", false, nil
}

// NormalizeReportItem 就地填充条目的 NormalizedValue/NormalizedUnit。
// 无换算规则时清空标准化字段（避免编辑后残留旧值），返回是否已换算。
func NormalizeReportItem(item *models.ReportItem) (bool, error) {
	if item == nil || item.TestItemID == nil {
		return false, nil
	}
	converted, unit, found, err := ConvertToNormalized(*item.TestItemID, item.OriginalValue, item.OriginalUnit)
	if err != nil {
		return false, err
	}
	if !found {
		item.NormalizedValue = nil
		item.NormalizedUnit = ""
		return false, nil
	}
	item.NormalizedValue = converted
	item.NormalizedUnit = unit
	return true, nil
}
