package services

import (
	"log"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var (
	englishAbbrevs = map[string]bool{
		"ALT": true, "AST": true, "GGT": true, "ALP": true, "LDH": true,
		"CK": true, "CK-MB": true, "LD": true, "HBDH": true,
		"BUN": true, "CRE": true, "UA": true, "CYS-C": true,
		"TC": true, "TG": true, "HDL-C": true, "LDL-C": true,
		"APOA": true, "APOB": true, "LPA": true,
		"FBG": true, "HBA1C": true, "FPG": true,
		"TSH": true, "FT3": true, "FT4": true, "T3": true, "T4": true,
		"CRP": true, "ESR": true, "PCT": true, "IL-6": true,
		"WBC": true, "RBC": true, "HGB": true, "HCT": true,
		"MCV": true, "MCH": true, "MCHC": true, "RDW": true,
		"PLT": true, "MPV": true, "PDW": true,
		"NEUT": true, "LYMPH": true, "MONO": true, "EO": true, "BASO": true,
		"CR": true, "GLU": true, "HDL": true, "LDL": true,
		"DD": true, "D-D": true, "D-DIMER": true,
	}
	// exactNoise 整词噪声：此前用子串匹配，"葡萄糖测定"含"测定"、
	// "血浆葡萄糖"含"血浆"都被误杀。表头词只在整词出现时才是噪声。
	exactNoise = map[string]bool{
		"实验项目": true, "项目": true, "检验项目": true, "结果": true,
		"参考区间": true, "参考范围": true, "单位": true, "序号": true,
		"编号": true, "备注": true, "姓名": true, "年龄": true,
		"性别": true, "科室": true, "诊断": true, "标本": true,
		"样本": true, "样本类型": true, "标本类型": true, "开单医生": true,
		"检验者": true, "审核者": true, "采集时间": true, "接收时间": true,
		"报告时间": true, "地址": true, "电话": true, "病历号": true,
		"就诊卡号": true, "报告单": true, "检验报告单": true, "急诊": true,
		"血浆": true, "测定": true, "提示": true, "方法": true,
	}
	// labelNoisePrefixes 页眉标签：文本以标签开头且后跟冒号/值时为噪声。
	labelNoisePrefixes = []string{
		"姓名", "年龄", "性别", "样本类型", "标本类型", "科室", "临床诊断",
		"开单医生", "送检医生", "申请医生", "检验者", "审核者", "采集时间",
		"接收时间", "报告时间", "地址", "电话", "病历号", "就诊卡号",
		"就诊卡", "样本号", "标本号", "床号", "住院号", "门诊号", "条码号",
		"报告单号", "备注", "诊断",
	}
	// containsNoise 页脚长句特征词（子串匹配，仅限不易出现在项目名中的词）
	containsNoise = []string{
		"检验报告单", "仅对所检测", "如有疑问", "请结合临床", "并不提示",
		"静脉血栓", "血栓栓塞", "概率可排除", "附属", "医院", "报告单",
		"就诊卡号", "病历号", "标本负责", "结果仅供", "NO.",
	}
	knownUnits = []string{
		"×10^9/L", "10^9/L", "×10^12/L", "10^12/L", "×10^6/L", "10^6/L",
		"μmol/L", "umol/L", "mmol/L", "mol/L", "nmol/L", "pmol/L", "fmol/L",
		"mg/dL", "μg/dL", "ug/dL", "ng/dL", "mg/L", "μg/L", "ug/L", "ng/L",
		"ng/mL", "pg/mL", "μg/mL", "ug/mL", "mg/mL", "g/L", "g/dL", "kg/L",
		"mU/L", "IU/L", "kU/L", "U/L", "U/mL", "mU/mL", "IU/mL", "kIU/L",
		"mIU/L", "μIU/mL", "uIU/mL", "mIU/mL", "μIU/L", "uIU/L",
		"AU/mL", "COI", "S/CO", "mmol/mol", "mg/24h", "g/24h", "mmol/24h",
		"mL/min/1.73m2", "mL/min", "L/min", "mL/s", "L/s",
		"fl", "fL", "pg", "mm/h", "mmHg", "kPa", "cm", "mm", "kg/m2",
		"ug/L FEU", "μg/L FEU", "mg/L FEU", "FEU", "DDU",
		"cells/μL", "cells/uL", "copies/mL", "IU/mL", "log10 IU/mL",
		"s", "sec", "min", "秒", "分钟", "次/分", "次/min",
		"Ratio", "%", "％", "‰", "℃", "°C",
	}
	labSuffixes = []string{
		"计数", "比率", "蛋白", "测定", "定量", "体积", "宽度", "分布",
		"酶", "激酶", "转氨酶", "脱氢酶", "同工酶", "肌酸", "磷酸",
		"红细胞", "白细胞", "血小板", "血红蛋白", "葡萄糖", "尿酸",
		"肌酐", "尿素", "胆固醇", "甘油三酯", "高密度", "低密度",
		"脂蛋白", "载脂蛋白", "纤维蛋白", "凝血", "活化", "胆红素",
		"甲胎", "癌胚", "糖类", "神经元", "细胞", "抗原", "抗体",
		"前列腺", "游离", "直接", "间接", "淀粉酶", "脂肪酶",
		"铁蛋白", "转铁蛋白", "铜蓝蛋白", "C反应", "降钙素", "免疫",
		"球蛋白", "补体", "类风湿", "因子", "抗核", "DNA",
	}
	familyNames = "王李张刘陈杨赵黄周吴徐孙胡朱高林何郭马罗"
	// defaultUnitMap 仅用于名称本身已明确单位的项目。
	// 注意 PCT 不在此表：PCT 既是血小板压积(%)也是降钙素原(ng/mL)，
	// 此前写死 % 会把降钙素原单位捏造错。
	defaultUnitMap = map[string]string{
		"平均红细胞体积": "fl", "MCV": "fl",
		"平均血红蛋白含量": "pg", "MCH": "pg",
		"平均血红蛋白浓度": "g/L", "MCHC": "g/L",
		"红细胞分布宽度": "%", "RDW": "%", "RDW-CV": "%", "RDW-SD": "fl",
		"血小板分布宽度": "fl", "PDW": "fl",
		"平均血小板体积": "fl", "MPV": "fl",
		"血小板压积": "%",
	}
)

var (
	reRangeStr         = regexp.MustCompile(`^[-+]?\d+(?:\.\d+)?\s*[-~～—–]\s*[-+]?\d+(?:\.\d+)?$`)
	rePureNumeric      = regexp.MustCompile(`^[-+]?(?:\d+\.?\d*|\.\d+)$`)
	reExtractNumeric   = regexp.MustCompile(`[-+]?\d*\.?\d+`)
	reExtractRange1    = regexp.MustCompile(`[-+]?\d+(?:\.\d+)?\s*[-~～—–]\s*[-+]?\d+(?:\.\d+)?`)
	reExtractRange2    = regexp.MustCompile(`[<>≤≥]\s*\d+(?:\.\d+)?`)
	reInt              = regexp.MustCompile(`^\d+$`)
	reIntDot           = regexp.MustCompile(`^\d+\.$`)
	reDotDec           = regexp.MustCompile(`^\.\d+$`)
	reDatePattern1     = regexp.MustCompile(`^\d{2,4}[-/年]\d{1,2}[-/月]\d{1,2}`)
	reDatePattern2     = regexp.MustCompile(`^\d{4}\d{2}\d{2}\d{2}[：:]\d{2}`)
	reItemNumber       = regexp.MustCompile(`^\d{1,2}[.．、,，]$`)
	re10PowUnit        = regexp.MustCompile(`^[×x]?10\^\d+/[Ll]$`)
	reEnglishAbbrevPat = regexp.MustCompile(`^[A-Za-z]+\d[A-Za-z0-9]*$`)
	reUnitLike         = regexp.MustCompile(`^[A-Za-zμµ]+(?:/[A-Za-z0-9μµ.^]+)+$`)
	reTiter            = regexp.MustCompile(`^\d+\s*[:：]\s*\d+$`)
	reThousands        = regexp.MustCompile(`^[-+]?\d{1,3}(?:,\d{3})+(?:\.\d+)?[↑↓]?$`)
	reArrowValue       = regexp.MustCompile(`^[-+]?(?:\d+\.?\d*|\.\d+)[↑↓]$`)
	rePercentValue     = regexp.MustCompile(`^[-+]?(?:\d+\.?\d*|\.\d+)%$`)
	reNumUnitAttached  = regexp.MustCompile(`^([<>≤≥]?\s*[-+]?(?:\d+\.?\d*|\.\d+))\s*([A-Za-zμµ][A-Za-z0-9μµ/^]*)$`)
)

// ParsedLabItem represents one parsed laboratory test item from OCR results.
type ParsedLabItem struct {
	Name       string `json:"name"`
	Value      string `json:"value"`
	Unit       string `json:"unit"`
	Range      string `json:"range"`
	Category   string `json:"category,omitempty"`
	Confidence int    `json:"confidence"` // 0 = 未知
	BBox       string `json:"bbox"`
	RowText    string `json:"row_text"`
}

// ParseLabResults converts raw OCRResult slice into structured ParsedLabItem list.
// 结构化与线性两条路径都跑，取条目更多者（此前结构化只要有 1 条就返回，
// 其余行丢失静默发生）；条目数相同时优先结构化（行分组更可信）。
func ParseLabResults(results []OCRResult) []ParsedLabItem {
	if len(results) == 0 {
		return nil
	}
	structured := parseStructured(results)
	linear := parseLinear(results)
	if len(linear) > len(structured) {
		log.Printf("[ocr_parser] linear path produced %d items (structured %d), using linear", len(linear), len(structured))
		return linear
	}
	if len(structured) > 0 {
		log.Printf("[ocr_parser] parsed %d items from structured blocks", len(structured))
		return structured
	}
	if len(linear) > 0 {
		log.Printf("[ocr_parser] parsed %d items from linear block parsing", len(linear))
		return linear
	}
	texts := collectTexts(results)
	items := parseContentText(strings.Join(texts, "\n"))
	log.Printf("[ocr_parser] content-level parsing produced %d items", len(items))
	return items
}

func collectTexts(results []OCRResult) []string {
	out := make([]string, 0, len(results))
	for _, r := range results {
		if r.Text != "" {
			out = append(out, r.Text)
		}
	}
	return out
}

// trackedText 是合并小数后的文本，携带来源块的置信度与 bbox，
// 避免此前文本与原始块按下标硬对齐导致的置信度/bbox 整体错位。
type trackedText struct {
	text string
	conf float64
	bbox string
}

func mergeSplitDecimalsTracked(blocks []OCRResult) []trackedText {
	var texts []trackedText
	for _, b := range blocks {
		t := strings.TrimSpace(b.Text)
		if t == "" {
			continue
		}
		texts = append(texts, trackedText{
			text: t,
			conf: b.Confidence,
			bbox: bboxJSON(b.Left, b.Top, b.Width, b.Height, b.PageIndex),
		})
	}
	var merged []trackedText
	for i := 0; i < len(texts); i++ {
		if i+1 < len(texts) {
			cur, next := texts[i].text, texts[i+1].text
			if (reInt.MatchString(cur) && reDotDec.MatchString(next)) ||
				(reIntDot.MatchString(cur) && reInt.MatchString(next) && len(next) <= 3) {
				merged = append(merged, trackedText{
					text: cur + next,
					conf: minKnownConf(texts[i].conf, texts[i+1].conf),
					bbox: texts[i].bbox,
				})
				i++
				continue
			}
		}
		merged = append(merged, texts[i])
	}
	return merged
}

// mergeSplitDecimals merges OCR-split decimal numbers (string-only wrapper).
func mergeSplitDecimals(texts []string) []string {
	blocks := make([]OCRResult, len(texts))
	for i, t := range texts {
		blocks[i] = OCRResult{Text: t}
	}
	tracked := mergeSplitDecimalsTracked(blocks)
	out := make([]string, len(tracked))
	for i, t := range tracked {
		out[i] = t.text
	}
	return out
}

// minKnownConf 取已知置信度中的较小者；0 表示未知，不参与。
func minKnownConf(a, b float64) float64 {
	if a <= 0 {
		return b
	}
	if b <= 0 {
		return a
	}
	if a < b {
		return a
	}
	return b
}

// ----------------------------------------------------------------------------
// Path 1: structured parsing by Row
// ----------------------------------------------------------------------------

func parseStructured(results []OCRResult) []ParsedLabItem {
	hasCoords := false
	rowSet := make(map[int]bool)
	for _, r := range results {
		if r.Left != 0 || r.Top != 0 {
			hasCoords = true
		}
		rowSet[r.Row] = true
	}
	if !hasCoords && len(rowSet) <= 1 {
		return nil
	}

	rowMap := make(map[int][]OCRResult)
	var rowOrder []int
	for _, r := range results {
		if _, exists := rowMap[r.Row]; !exists {
			rowOrder = append(rowOrder, r.Row)
		}
		rowMap[r.Row] = append(rowMap[r.Row], r)
	}
	sort.Ints(rowOrder)

	var items []ParsedLabItem
	for _, rowIdx := range rowOrder {
		blocks := rowMap[rowIdx]
		sortByX(blocks)
		tracked := mergeSplitDecimalsTracked(blocks)
		fields := classifyTracked(tracked)
		// 双栏版式一行两个项目：groupIntoItems 全部解析，不再只取第一个
		items = append(items, groupIntoItems(fields)...)
	}
	return items
}

type classifiedField struct {
	text string
	kind string // "name", "value", "range", "unit", "noise"
	conf float64
	bbox string
}

// classifyTracked 分类并展开复合值（5.2mmol/L → value+unit）。
func classifyTracked(tracked []trackedText) []classifiedField {
	var fields []classifiedField
	for _, t := range tracked {
		kind := classifyText(t.text)
		if kind == "noise" {
			continue
		}
		if kind == "value" {
			if value, unit, ok := splitCompositeValue(t.text); ok {
				fields = append(fields, classifiedField{text: value, kind: "value", conf: t.conf, bbox: t.bbox})
				if unit != "" {
					fields = append(fields, classifiedField{text: unit, kind: "unit", conf: t.conf, bbox: t.bbox})
				}
				continue
			}
		}
		fields = append(fields, classifiedField{text: t.text, kind: kind, conf: t.conf, bbox: t.bbox})
	}
	return fields
}

func classifyFields(texts []string) []classifiedField {
	tracked := make([]trackedText, len(texts))
	for i, t := range texts {
		tracked[i] = trackedText{text: strings.TrimSpace(t)}
	}
	return classifyTracked(tracked)
}

// groupIntoItems 把一行字段组装为一个或多个项目（双栏）。
func groupIntoItems(fields []classifiedField) []ParsedLabItem {
	var items []ParsedLabItem
	var cur *ParsedLabItem
	var nameConf, valueConf float64

	flush := func() {
		if cur != nil && cur.Name != "" && cur.Value != "" {
			cur.Confidence = int(minKnownConf(nameConf, valueConf))
			if cur.Unit == "" {
				if du, ok := defaultUnitMap[cur.Name]; ok {
					cur.Unit = du
				}
			}
			items = append(items, *cur)
		}
		cur = nil
		nameConf, valueConf = 0, 0
	}

	for _, f := range fields {
		switch f.kind {
		case "name":
			if cur != nil && cur.Value != "" {
				flush()
			}
			if cur == nil {
				cur = &ParsedLabItem{Name: f.text, BBox: f.bbox}
				nameConf = f.conf
			} else {
				// 名称被拆成多个块：拼接
				cur.Name += f.text
				nameConf = minKnownConf(nameConf, f.conf)
			}
		case "value":
			if cur == nil {
				continue // 无主数值（序号等）丢弃，不挂到下一个项目
			}
			if cur.Value == "" {
				cur.Value = f.text
				valueConf = f.conf
			} else if cur.Range == "" {
				// 第二个值视为参考区间（如 <220 结果、<500 区间）
				cur.Range = f.text
			}
		case "range":
			if cur != nil && cur.Range == "" {
				cur.Range = f.text
			}
		case "unit":
			if cur != nil && cur.Unit == "" {
				cur.Unit = f.text
			}
		}
		if cur != nil {
			if cur.RowText != "" {
				cur.RowText += " | "
			}
			cur.RowText += f.text
		}
	}
	flush()
	return items
}

// groupIntoItem 兼容旧调用：返回第一个项目。
func groupIntoItem(fields []classifiedField, blocks []OCRResult) *ParsedLabItem {
	// 若字段无置信度信息，从 blocks 按文本匹配补（仅名称/数值块）
	for i := range fields {
		if fields[i].conf == 0 {
			for _, b := range blocks {
				if b.Text == fields[i].text {
					fields[i].conf = b.Confidence
					if fields[i].bbox == "" {
						fields[i].bbox = bboxJSON(b.Left, b.Top, b.Width, b.Height, b.PageIndex)
					}
					break
				}
			}
		}
	}
	items := groupIntoItems(fields)
	if len(items) == 0 {
		return nil
	}
	return &items[0]
}

func sortByX(blocks []OCRResult) {
	sort.SliceStable(blocks, func(i, j int) bool {
		return blockCenterX(blocks[i]) < blockCenterX(blocks[j])
	})
}

// blockCenterX 按坐标格式取块中心 X。
func blockCenterX(b OCRResult) int {
	if b.HasPosition {
		return b.Left + b.Width/2
	}
	return b.Left
}

func blockCenterY(b OCRResult) int {
	if b.HasPosition {
		return b.Top + b.Height/2
	}
	return b.Top
}

// ----------------------------------------------------------------------------
// Path 2: linear parsing (no row grouping)
// ----------------------------------------------------------------------------

func parseLinear(results []OCRResult) []ParsedLabItem {
	tracked := mergeSplitDecimalsTracked(results)
	fields := classifyTracked(tracked)
	// 线性流与行内组装规则一致：无主数值丢弃、不跨项目继承单位、
	// 新项目开始时清空上一项的 value/unit/range（groupIntoItems 保证）。
	return groupIntoItems(fields)
}

// ----------------------------------------------------------------------------
// Path 3: content-level parsing (whole lines)
// ----------------------------------------------------------------------------

func parseContentText(content string) []ParsedLabItem {
	if content == "" {
		return nil
	}
	var allItems []ParsedLabItem
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		tokens := strings.Fields(line)
		if len(tokens) < 2 {
			continue
		}
		fields := classifyFields(tokens)
		allItems = append(allItems, groupIntoItems(fields)...)
	}
	return allItems
}

// ----------------------------------------------------------------------------
// Text classification
// ----------------------------------------------------------------------------

// classifyText determines the type of an OCR text block.
// 顺序要点：定性值与复合值在名称判断之前（此前「阴性」被判为项目名）；
// 短整数不再判噪声（此前 1-99 的结果如 ALT 42 被整行丢弃），
// 序号由组装阶段「无主数值丢弃」处理。
func classifyText(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "noise"
	}
	if isHeaderFooterNoise(s) {
		return "noise"
	}
	if qualitativeClass(s) != "" {
		return "value"
	}
	if isKnownUnitStr(s) {
		return "unit"
	}
	if isRangeStr(s) {
		return "range"
	}
	if _, _, ok := splitCompositeValue(s); ok {
		return "value"
	}
	if isBoundValue(s) || isPureNumeric(s) {
		return "value"
	}
	if isEnglishAbbrev(s) {
		return "name"
	}
	if isUnitLikeStr(s) {
		return "unit"
	}
	if isNameLikeStr(s) {
		return "name"
	}
	if containsChinese(s) {
		return "name"
	}
	if len(s) >= 2 && len(s) <= 8 && isAllLetters(s) {
		return "name"
	}
	return "noise"
}

// splitCompositeValue 拆复合值：滴度 1:80、5.2%、5.2mmol/L、1,234、5.2↑、<0.5ng/mL。
// 返回 (数值文本, 单位, 是否复合值)。
func splitCompositeValue(s string) (string, string, bool) {
	s = strings.TrimSpace(s)
	if reTiter.MatchString(s) {
		return strings.ReplaceAll(s, "：", ":"), "", true
	}
	if rePercentValue.MatchString(s) {
		return strings.TrimSuffix(s, "%"), "%", true
	}
	if reThousands.MatchString(s) {
		v := strings.ReplaceAll(s, ",", "")
		v = strings.TrimSuffix(strings.TrimSuffix(v, "↑"), "↓")
		return v, "", true
	}
	if reArrowValue.MatchString(s) {
		return strings.TrimSuffix(strings.TrimSuffix(s, "↑"), "↓"), "", true
	}
	// 数值+单位粘连：找最长已知单位后缀
	lower := strings.ToLower(strings.ReplaceAll(s, "μ", "u"))
	bestUnit := ""
	for _, u := range knownUnits {
		ul := strings.ToLower(strings.ReplaceAll(u, "μ", "u"))
		if ul == "%" || len(ul) < 2 {
			continue
		}
		if strings.HasSuffix(lower, ul) && len(ul) > len(bestUnit) {
			bestUnit = u
		}
	}
	if bestUnit != "" {
		// 按字节长度切（μ 与 u 字节数不同，用 rune 对齐）
		sRunes := []rune(s)
		uRunes := []rune(bestUnit)
		if len(sRunes) > len(uRunes) {
			numPart := strings.TrimSpace(string(sRunes[:len(sRunes)-len(uRunes)]))
			if isBoundValue(numPart) || isPureNumeric(numPart) {
				return numPart, bestUnit, true
			}
		}
	}
	// 通用数值+单位形态：5.2mg/dL、86g/L（单位含斜杠或纯字母）
	if m := reNumUnitAttached.FindStringSubmatch(s); m != nil {
		if isUnitLikeStr(m[2]) || isKnownUnitStr(m[2]) {
			return strings.TrimSpace(m[1]), m[2], true
		}
	}
	return "", "", false
}

func isBoundValue(s string) bool {
	_, censored, ok := parseCensoredValue(strings.TrimSpace(s))
	return ok && censored != ""
}

func isQualitativeValue(s string) bool {
	return qualitativeClass(s) != ""
}

func isEnglishAbbrev(s string) bool {
	if englishAbbrevs[strings.ToUpper(s)] {
		return true
	}
	return reEnglishAbbrevPat.MatchString(s)
}

func isAllLetters(s string) bool {
	for _, r := range s {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '-' || r == '/') {
			return false
		}
	}
	return len(s) > 0
}

// isHeaderFooterNoise 判断页眉页脚噪声。整词/标签/长句特征匹配，
// 不再子串误杀真实项目名，也不再把短整数与长项目名判噪声。
func isHeaderFooterNoise(s string) bool {
	trimmed := strings.TrimSpace(s)
	if exactNoise[trimmed] {
		return true
	}
	// 【...】章节标题行
	if strings.HasPrefix(trimmed, "【") && strings.Contains(trimmed, "】") {
		return true
	}
	if strings.HasPrefix(trimmed, "※") {
		return true
	}
	// 标签行：姓名：X、年龄44岁、性别男 等
	for _, label := range labelNoisePrefixes {
		if !strings.HasPrefix(trimmed, label) {
			continue
		}
		rest := strings.TrimSpace(strings.TrimPrefix(trimmed, label))
		if rest == "" || strings.HasPrefix(rest, "：") || strings.HasPrefix(rest, ":") {
			return true
		}
		if len(rest) > 0 && rest[0] >= '0' && rest[0] <= '9' {
			return true
		}
		if (label == "姓名" || label == "性别") && len([]rune(rest)) <= 4 {
			return true
		}
	}
	for _, p := range containsNoise {
		if strings.Contains(trimmed, p) {
			return true
		}
	}
	if reDatePattern1.MatchString(trimmed) || reDatePattern2.MatchString(trimmed) {
		return true
	}
	if reItemNumber.MatchString(trimmed) {
		return true
	}
	// 长句（含句号等）为页脚说明；长项目名（如活化部分凝血活酶时间测定）无句读，保留
	chineseCount := 0
	for _, r := range trimmed {
		if r >= 0x4E00 && r <= 0x9FFF {
			chineseCount++
		}
	}
	if chineseCount > 20 && strings.ContainsAny(trimmed, "。！？；") {
		return true
	}
	if isPersonNameLike(trimmed) {
		return true
	}
	return false
}

func isPersonNameLike(s string) bool {
	if !containsChinese(s) {
		return false
	}
	allChinese := true
	chineseCount := 0
	for _, r := range s {
		if r >= 0x4E00 && r <= 0x9FFF {
			chineseCount++
		} else {
			allChinese = false
			break
		}
	}
	if !allChinese || chineseCount < 2 || chineseCount > 3 {
		return false
	}
	for _, suffix := range labSuffixes {
		if strings.Contains(s, suffix) {
			return false
		}
	}
	runes := []rune(s)
	if len(runes) >= 1 {
		for _, fn := range familyNames {
			if runes[0] == fn {
				return true
			}
		}
	}
	return false
}

func normalizeUnitForCompare(s string) string {
	s = strings.ReplaceAll(strings.TrimSpace(s), "μ", "u")
	s = strings.ReplaceAll(s, "µ", "u")
	s = strings.ReplaceAll(s, " ", "")
	return strings.ToLower(s)
}

func isKnownUnitStr(s string) bool {
	ns := normalizeUnitForCompare(s)
	for _, u := range knownUnits {
		if ns == normalizeUnitForCompare(u) {
			return true
		}
	}
	return re10PowUnit.MatchString(strings.TrimSpace(s))
}

// isUnitLikeStr 通用单位形态（字母/斜杠组合），兜底未知单位，
// 避免 pg/mL 这类被判为英文缩写项目名捏造条目。
func isUnitLikeStr(s string) bool {
	s = strings.TrimSpace(s)
	if re10PowUnit.MatchString(s) {
		return true
	}
	return reUnitLike.MatchString(s)
}

func isRangeStr(s string) bool {
	return reRangeStr.MatchString(strings.TrimSpace(s))
}

func isPureNumeric(s string) bool {
	return rePureNumeric.MatchString(strings.TrimSpace(s))
}

func isNameLikeStr(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" || !containsChinese(s) {
		return false
	}
	// *尿酸 等带装饰字符的真实项目名保留（匹配层 cleanDecorations 处理）
	return !isHeaderFooterNoise(s)
}

func containsChinese(s string) bool {
	for _, r := range s {
		if r >= 0x4E00 && r <= 0x9FFF {
			return true
		}
	}
	return false
}

// ----------------------------------------------------------------------------
// Extraction helpers (kept for compatibility)
// ----------------------------------------------------------------------------

func extractNumericValueStr(s string) string {
	matches := reExtractNumeric.FindAllString(s, -1)
	if len(matches) > 0 {
		val := matches[0]
		if strings.HasPrefix(val, ".") {
			val = "0" + val
		}
		return val
	}
	return ""
}

func extractNormalRangeStr(s string) string {
	if match := reExtractRange1.FindString(s); match != "" {
		return strings.TrimSpace(match)
	}
	if match := reExtractRange2.FindString(s); match != "" {
		return strings.TrimSpace(match)
	}
	return ""
}

func bboxJSON(left, top, width, height, page int) string {
	return `{"x":` + strconv.Itoa(left) + `,"y":` + strconv.Itoa(top) + `,"w":` + strconv.Itoa(width) + `,"h":` + strconv.Itoa(height) + `,"page":` + strconv.Itoa(page) + `}`
}

func maxConf(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}
