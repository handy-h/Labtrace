package services

import (
	"strconv"
	"strings"

	"labtrace/internal/models"
)

// CalculateFlag 根据参考区间计算异常标记（H/L/normal/阳性/阴性）。
//
// 修复要点（原实现的问题）：
//   - 定性/滴度区间此前直接返回空，阳性结果永远没有提示；现在按
//     定性类别判定，弱阳性/±/++/全角/大小写变体均可识别。
//   - 未知定性值返回空（不判定），不再默认标「阴性」——把异常标成
//     正常是医疗场景最危险的假阴性。
//   - 删失值（<0.5、>100）只在能确定越界时才标 H/L，无法确定返回空。
func CalculateFlag(valueStr string, ri *models.ReferenceInterval) string {
	if ri == nil {
		return ""
	}
	valueStr = strings.TrimSpace(valueStr)
	if valueStr == "" {
		return ""
	}

	// 定性/滴度区间，或区间带定性期望值：走定性判定
	if ri.ValueType == "qualitative" || ri.ValueType == "titer" || ri.QualitativeValue != "" {
		return checkQualitative(valueStr, ri)
	}

	// 数值区间
	if v, censored, ok := parseCensoredValue(valueStr); ok {
		if censored == "" {
			if ri.ValueMin != nil && v < *ri.ValueMin {
				return "L"
			}
			if ri.ValueMax != nil && v > *ri.ValueMax {
				return "H"
			}
			if ri.ValueMin == nil && ri.ValueMax == nil {
				return ""
			}
			return "normal"
		}
		// 删失值：<v 表示真值在 v 以下，>v 表示真值在 v 以上。
		// 只有能确定越界时才判定，否则返回空（不冒充精确判定）。
		switch censored {
		case "<", "≤":
			// 真值 <= v：若 v 已低于下限，则确定偏低
			if ri.ValueMin != nil && v < *ri.ValueMin {
				return "L"
			}
			// 若 v 不超过上限且无下限约束，可确定不偏高，但仍可能偏低，
			// 无法给出 normal，返回空。
			return ""
		case ">", "≥":
			if ri.ValueMax != nil && v > *ri.ValueMax {
				return "H"
			}
			return ""
		}
		return ""
	}

	// 数值区间但结果是定性文本：不做默认判定（原实现会默认「阴性」）
	return ""
}

// parseCensoredValue 解析数值结果，返回数值、删失符号（</>/≤/≥ 或空）、是否成功。
// 容忍千分位逗号、百分号、↑↓ 箭头、全角数字。
func parseCensoredValue(s string) (float64, string, bool) {
	s = strings.TrimSpace(s)
	s = strings.TrimSuffix(s, "↑")
	s = strings.TrimSuffix(s, "↓")
	s = strings.TrimSpace(s)
	censored := ""
	for _, p := range []string{"<", ">", "≤", "≥"} {
		if strings.HasPrefix(s, p) {
			censored = p
			s = strings.TrimSpace(strings.TrimPrefix(s, p))
			break
		}
	}
	s = strings.TrimSuffix(s, "%")
	s = strings.ReplaceAll(s, ",", "")
	s = normalizeFullWidthDigits(s)
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, "", false
	}
	return v, censored, true
}

// normalizeFullWidthDigits 把全角数字/小数点/负号转半角。
func normalizeFullWidthDigits(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= '０' && r <= '９':
			return '0' + (r - '０')
		case r == '．':
			return '.'
		case r == '－' || r == '−':
			return '-'
		case r == '＋':
			return '+'
		case r == '％':
			return '%'
		}
		return r
	}, s)
}

func checkQualitative(value string, ri *models.ReferenceInterval) string {
	actual := qualitativeClass(value)
	if actual == "" {
		// 未知定性值：不判定，绝不默认阴性
		return ""
	}
	expected := qualitativeClass(ri.QualitativeValue)
	if expected == "" {
		// 区间未给出期望定性值：以阴性为正常基线（多数定性项目如此）
		expected = "neg"
	}
	if expected == "neg" {
		if actual == "neg" {
			return "阴性"
		}
		return "阳性" // 含弱阳性
	}
	// 期望阳性（如疫苗抗体）：检出为阳性，未检出为阴性
	if actual == "neg" {
		return "阴性"
	}
	return "阳性"
}
