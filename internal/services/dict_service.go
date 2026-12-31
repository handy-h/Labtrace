package services

import "strings"

// qualitativeDict maps non-standard qualitative expressions to standard values.
// 键为归一化后的形式（去空白、全角＋/－转半角、英文小写）。
var qualitativeDict = map[string]string{
	// 阴性 variants
	"neg":      "阴性(-)",
	"negative": "阴性(-)",
	"(-)":      "阴性(-)",
	"阴":        "阴性(-)",
	"阴性":       "阴性(-)",
	"阴性(-)":    "阴性(-)",
	"未检出":      "阴性(-)",
	"未检测到":     "阴性(-)",
	"-":        "阴性(-)",

	// 阳性 variants
	"pos":      "阳性(+)",
	"positive": "阳性(+)",
	"(+)":      "阳性(+)",
	"阳":        "阳性(+)",
	"阳性":       "阳性(+)",
	"阳性(+)":    "阳性(+)",
	"检出":       "阳性(+)",
	"+":        "阳性(+)",

	// 弱阳性
	"(±)":    "弱阳性(±)",
	"±":      "弱阳性(±)",
	"弱阳性":    "弱阳性(±)",
	"弱阳性(±)": "弱阳性(±)",
	"可疑":     "弱阳性(±)",
	"+-":     "弱阳性(±)",
	"-+":     "弱阳性(±)",

	// 半定量
	"1+":   "1+",
	"2+":   "2+",
	"3+":   "3+",
	"4+":   "4+",
	"++":   "2+",
	"+++":  "3+",
	"++++": "4+",
}

// normalizeQualitativeKey 把定性表达归一化为查表键：去空白、
// 全角符号转半角、英文转小写。
func normalizeQualitativeKey(value string) string {
	s := strings.TrimSpace(value)
	s = strings.Map(func(r rune) rune {
		switch r {
		case '＋':
			return '+'
		case '－', '−':
			return '-'
		case '（':
			return '('
		case '）':
			return ')'
		case ' ', '\t', '　':
			return -1
		}
		return r
	}, s)
	return strings.ToLower(s)
}

// NormalizeQualitative maps a non-standard qualitative expression to its standard value.
// Returns the original value if no mapping exists.
func NormalizeQualitative(value string) string {
	if std, ok := qualitativeDict[normalizeQualitativeKey(value)]; ok {
		return std
	}
	return value
}

// qualitativeClass 把定性值归类为 "neg" / "pos" / "weak"，无法识别返回 ""。
// 滴度形式（如 1:80）视为阳性（检出抗体）。
func qualitativeClass(value string) string {
	std := NormalizeQualitative(value)
	switch std {
	case "阴性(-)":
		return "neg"
	case "阳性(+)", "1+", "2+", "3+", "4+":
		return "pos"
	case "弱阳性(±)":
		return "weak"
	}
	if isTiterValue(strings.TrimSpace(value)) {
		return "pos"
	}
	return ""
}

// isTiterValue 判断是否为滴度写法，如 1:80、1：160。
func isTiterValue(s string) bool {
	s = strings.ReplaceAll(s, "：", ":")
	parts := strings.Split(s, ":")
	if len(parts) != 2 {
		return false
	}
	return isAllDigits(parts[0]) && isAllDigits(parts[1])
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
