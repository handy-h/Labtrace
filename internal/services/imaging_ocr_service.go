package services

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"labtrace/internal/models"
)

var reExtractDate = regexp.MustCompile(`(\d{4})[-/.年](\d{1,2})[-/.月](\d{1,2})`)

// imagingLabels 影像报告字段标签（长标签优先匹配）。
// 只在文本以标签开头时才切换字段——此前用 Contains，正文中出现
// 「所见/诊断意见」等词会误触发切换并截断描述。
var imagingLabels = []struct {
	label string
	field string
}{
	{"检查部位", "exam_site"},
	{"诊断结论", "diagnosis_result"},
	{"印象诊断", "diagnosis_result"},
	{"诊断意见", "diagnosis_result"},
	{"影像表现", "exam_description"},
	{"检查所见", "exam_description"},
	{"检查项目", "exam_item_name"},
	{"检查名称", "exam_item_name"},
	{"报告编号", "inspect_no"},
	{"检查日期", "sample_date"},
	{"报告日期", "sample_date"},
	{"检查号", "inspect_no"},
	{"所见", "exam_description"},
	{"印象", "diagnosis_result"},
	{"描述", "exam_description"},
	{"部位", "exam_site"},
	{"日期", "sample_date"},
}

// matchImagingLabel 判断文本是否以字段标签开头，返回字段名与标签后内容。
// 标签后须跟冒号/空格或文本恰为标签本身，避免正文句首恰含标签词误判。
func matchImagingLabel(text string) (field, rest string, ok bool) {
	trimmed := strings.TrimLeft(text, "【[（( 　")
	for _, l := range imagingLabels {
		if !strings.HasPrefix(trimmed, l.label) {
			continue
		}
		after := strings.TrimSpace(strings.TrimPrefix(trimmed, l.label))
		if after == "" {
			return l.field, "", true
		}
		if strings.HasPrefix(after, "：") || strings.HasPrefix(after, ":") {
			return l.field, extractAfterColon(after), true
		}
		// 标签后直接跟空格分隔的内容（如「检查部位 胸部」）
		rawAfter := trimmed[len(l.label):]
		if strings.HasPrefix(rawAfter, " ") || strings.HasPrefix(rawAfter, "　") {
			return l.field, after, true
		}
		// 标签后紧跟其他汉字（如「所见双肺纹理增粗」）：仅对长标签放行，
		// 短标签（所见/印象/描述/部位/日期）要求冒号或空格，避免误切正文。
		if len([]rune(l.label)) >= 4 {
			return l.field, after, true
		}
	}
	return "", "", false
}

func ParseImagingReport(ocrResults []OCRResult) *models.ImagingParsedResult {
	result := &models.ImagingParsedResult{}

	// 按页、行、坐标排序，避免多页块按 Top 交错插入
	blocks := make([]OCRResult, len(ocrResults))
	copy(blocks, ocrResults)
	sort.SliceStable(blocks, func(i, j int) bool {
		if blocks[i].PageIndex != blocks[j].PageIndex {
			return blocks[i].PageIndex < blocks[j].PageIndex
		}
		if blocks[i].HasPosition && blocks[j].HasPosition {
			if blocks[i].Top != blocks[j].Top {
				return blocks[i].Top < blocks[j].Top
			}
			return blocks[i].Left < blocks[j].Left
		}
		return blocks[i].Row < blocks[j].Row
	})

	var currentField string
	var sb strings.Builder
	flush := func() {
		if currentField != "" {
			saveCurrentField(result, currentField, sb.String())
		}
		sb.Reset()
	}

	for _, block := range blocks {
		text := strings.TrimSpace(block.Text)
		if text == "" {
			continue
		}
		if field, rest, ok := matchImagingLabel(text); ok {
			flush()
			currentField = field
			if rest != "" {
				sb.WriteString(rest)
			}
			continue
		}
		// 正文：只要已进入某字段就追加——此前要求 sb 非空，
		// 「诊断结论：」单独一行、正文在下一行时整段结论被丢弃。
		if currentField != "" {
			if sb.Len() > 0 {
				sb.WriteString("\n")
			}
			sb.WriteString(text)
		}
	}
	flush()

	// 日期字段统一校验合法性
	if result.SampleDate != "" {
		result.SampleDate = extractDateOnly(result.SampleDate)
	}
	return result
}

// saveCurrentField 保存字段；重复出现时拼接而非静默覆盖（保留全部信息）。
func saveCurrentField(result *models.ImagingParsedResult, field, value string) {
	value = strings.TrimSpace(value)
	if value == "" {
		return
	}
	merge := func(existing string) string {
		if existing == "" {
			return value
		}
		if strings.Contains(existing, value) {
			return existing
		}
		return existing + "\n" + value
	}
	switch field {
	case "exam_item_name":
		result.ExamItemName = merge(result.ExamItemName)
	case "inspect_no":
		result.InspectNo = merge(result.InspectNo)
	case "sample_date":
		if d := extractDateOnly(value); d != "" && result.SampleDate == "" {
			result.SampleDate = d
		}
	case "exam_site":
		result.ExamSite = merge(result.ExamSite)
	case "exam_description":
		result.ExamDescription = merge(result.ExamDescription)
	case "diagnosis_result":
		result.DiagnosisResult = merge(result.DiagnosisResult)
	}
}

// extractAfterColon 取冒号后内容，按 rune 切分全角冒号（3 字节），
// 此前 idx+1 切进 UTF-8 字符中间，每个全角冒号后都带乱码前缀。
func extractAfterColon(text string) string {
	for i, r := range text {
		if r == '：' || r == ':' {
			return strings.TrimSpace(text[i+utf8.RuneLen(r):])
		}
	}
	return strings.TrimSpace(text)
}

// extractDateOnly 从 OCR 文本提取合法日期（YYYY-MM-DD），非法日期
// （2026-13-45、2026-02-30）返回空字符串，不再原样入库。
func extractDateOnly(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	m := reExtractDate.FindStringSubmatch(raw)
	if len(m) < 4 {
		return ""
	}
	year, _ := strconv.Atoi(m[1])
	month, _ := strconv.Atoi(m[2])
	day, _ := strconv.Atoi(m[3])
	t := time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
	if t.Year() != year || int(t.Month()) != month || t.Day() != day {
		return ""
	}
	return t.Format("2006-01-02")
}

// ParseImagingReportWithMapping 根据用户定义的映射配置解析影像报告。
func ParseImagingReportWithMapping(blocks []OCRResult, cfg models.ImagingMappingConfig) *models.ImagingParsedResult {
	result := &models.ImagingParsedResult{}

	fieldSetters := map[string]func(string){
		"exam_item_name":   func(v string) { result.ExamItemName = v },
		"inspect_no":       func(v string) { result.InspectNo = v },
		"sample_date":      func(v string) { result.SampleDate = extractDateOnly(v) },
		"exam_site":        func(v string) { result.ExamSite = v },
		"exam_description": func(v string) { result.ExamDescription = v },
		"diagnosis_result": func(v string) { result.DiagnosisResult = v },
	}

	for fieldName, indices := range cfg.FieldMappings {
		setter, ok := fieldSetters[fieldName]
		if !ok {
			continue
		}
		seen := make(map[int]bool)
		var fieldBlocks []OCRResult
		for _, idx := range indices {
			if idx >= 0 && idx < len(blocks) && !seen[idx] {
				seen[idx] = true
				fieldBlocks = append(fieldBlocks, blocks[idx])
			}
		}
		// 按页、Y、X 排序保持阅读顺序（此前只按 Top，多页会串页）
		sort.SliceStable(fieldBlocks, func(i, j int) bool {
			if fieldBlocks[i].PageIndex != fieldBlocks[j].PageIndex {
				return fieldBlocks[i].PageIndex < fieldBlocks[j].PageIndex
			}
			if fieldBlocks[i].Top != fieldBlocks[j].Top {
				return fieldBlocks[i].Top < fieldBlocks[j].Top
			}
			return fieldBlocks[i].Left < fieldBlocks[j].Left
		})
		var texts []string
		for _, block := range fieldBlocks {
			if t := strings.TrimSpace(block.Text); t != "" {
				texts = append(texts, t)
			}
		}
		if len(texts) > 0 {
			joined := strings.Join(texts, "\n")
			// 映射块常含标签本身（如「检查日期：2026-01-02」），日期走提取；
			// 其他字段去掉与字段对应的标签前缀。
			if fieldName == "sample_date" {
				setter(joined)
			} else if _, rest, ok := matchImagingLabel(texts[0]); ok && rest != "" {
				texts[0] = rest
				setter(strings.Join(texts, "\n"))
			} else {
				setter(joined)
			}
		}
	}

	for fieldName, value := range cfg.FieldValues {
		setter, ok := fieldSetters[fieldName]
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		setter(value)
	}

	return result
}
