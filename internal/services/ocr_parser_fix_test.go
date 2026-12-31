package services

import "testing"

func TestClassifyShortIntegerAndQualitative(t *testing.T) {
	cases := []struct{ in, want string }{
		{"42", "value"}, {"86", "value"}, {"7", "value"}, {"99", "value"},
		{"阴性", "value"}, {"阳性", "value"}, {"弱阳性", "value"},
		{"未检出", "value"}, {"±", "value"}, {"++", "value"},
		{"葡萄糖测定", "name"}, {"血浆葡萄糖", "name"},
		{"活化部分凝血活酶时间测定", "name"}, {"*尿酸", "name"},
		{"pg/mL", "unit"}, {"AU/mL", "unit"}, {"COI", "unit"},
		{"mIU/L", "unit"}, {"μIU/mL", "unit"}, {"mmol/mol", "unit"},
		{"×10^6/L", "unit"}, {"mg/24h", "unit"}, {"mL/min/1.73m2", "unit"},
		{"1:80", "value"}, {"5.2%", "value"}, {"5.2mmol/L", "value"},
		{"1,234", "value"}, {"5.2↑", "value"},
		{"实验项目", "noise"}, {"姓名：张三", "noise"},
	}
	for _, c := range cases {
		if got := classifyText(c.in); got != c.want {
			t.Errorf("classifyText(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestParseShortIntegerResultNotDropped(t *testing.T) {
	results := []OCRResult{
		{Text: "丙氨酸氨基转移酶", Confidence: 99, Row: 0},
		{Text: "42", Confidence: 98, Row: 0},
		{Text: "9-50", Confidence: 99, Row: 0},
		{Text: "U/L", Confidence: 99, Row: 0},
		{Text: "血小板计数", Confidence: 99, Row: 1},
		{Text: "86", Confidence: 99, Row: 1},
		{Text: "125-350", Confidence: 99, Row: 1},
		{Text: "10^9/L", Confidence: 99, Row: 1},
	}
	items := ParseLabResults(results)
	if len(items) != 2 {
		t.Fatalf("got %d items: %+v", len(items), items)
	}
	if items[0].Value != "42" || items[1].Value != "86" {
		t.Errorf("short integer values dropped/misaligned: %+v", items)
	}
	if items[0].Confidence != 98 {
		t.Errorf("confidence should be min(name,value)=98, got %d", items[0].Confidence)
	}
}

func TestParseQualitativeRow(t *testing.T) {
	results := []OCRResult{
		{Text: "尿蛋白", Confidence: 99, Row: 0},
		{Text: "阴性", Confidence: 99, Row: 0},
		{Text: "尿潜血", Confidence: 99, Row: 1},
		{Text: "弱阳性", Confidence: 99, Row: 1},
	}
	items := ParseLabResults(results)
	if len(items) != 2 || items[0].Value != "阴性" || items[1].Value != "弱阳性" {
		t.Fatalf("qualitative rows wrong: %+v", items)
	}
}

func TestParseDoubleColumnRow(t *testing.T) {
	// 一行两个项目（双栏版式）都应解析
	results := []OCRResult{
		{Text: "白细胞计数", Confidence: 99, Row: 0, Left: 0, HasPosition: true},
		{Text: "5.2", Confidence: 99, Row: 0, Left: 100, HasPosition: true},
		{Text: "红细胞计数", Confidence: 99, Row: 0, Left: 300, HasPosition: true},
		{Text: "4.8", Confidence: 99, Row: 0, Left: 400, HasPosition: true},
		{Text: "血红蛋白", Confidence: 99, Row: 1, Left: 0, HasPosition: true},
		{Text: "145", Confidence: 99, Row: 1, Left: 100, HasPosition: true},
	}
	items := ParseLabResults(results)
	if len(items) != 3 {
		t.Fatalf("double column: got %d items %+v", len(items), items)
	}
}

func TestParseCompositeValues(t *testing.T) {
	results := []OCRResult{
		{Text: "葡萄糖", Confidence: 99, Row: 0},
		{Text: "5.2mmol/L", Confidence: 99, Row: 0},
		{Text: "糖化血红蛋白", Confidence: 99, Row: 1},
		{Text: "6.5%", Confidence: 99, Row: 1},
		{Text: "抗核抗体", Confidence: 99, Row: 2},
		{Text: "1:80", Confidence: 99, Row: 2},
	}
	items := ParseLabResults(results)
	if len(items) != 3 {
		t.Fatalf("got %d items %+v", len(items), items)
	}
	if items[0].Value != "5.2" || items[0].Unit != "mmol/L" {
		t.Errorf("composite unit split wrong: %+v", items[0])
	}
	if items[1].Value != "6.5" || items[1].Unit != "%" {
		t.Errorf("percent split wrong: %+v", items[1])
	}
	if items[2].Value != "1:80" {
		t.Errorf("titer wrong: %+v", items[2])
	}
}

func TestLinearOrphanValueNotAttached(t *testing.T) {
	// 序号在项目名前不应被当作结果值
	results := []OCRResult{
		{Text: "1", Confidence: 99},
		{Text: "尿酸", Confidence: 99},
		{Text: "384", Confidence: 99},
		{Text: "μmol/L", Confidence: 99},
	}
	items := ParseLabResults(results)
	if len(items) != 1 || items[0].Value != "384" {
		t.Fatalf("orphan sequence number polluted item: %+v", items)
	}
}

func TestContainsMatchNewKeywords(t *testing.T) {
	cases := []struct {
		input, std string
		want       bool
	}{
		{"高密度脂蛋白胆固醇", "胆固醇", false},
		{"低密度脂蛋白胆固醇", "胆固醇", false},
		{"直接胆红素", "胆红素", false},
		{"间接胆红素", "胆红素", false},
		{"肌酐清除率", "肌酐", false},
		{"中性粒细胞百分比", "中性粒细胞", false},
		{"总钙", "钙", true},
	}
	for _, c := range cases {
		if got := containsMatchAllowed(c.input, c.std); got != c.want {
			t.Errorf("containsMatchAllowed(%q,%q)=%v want %v", c.input, c.std, got, c.want)
		}
	}
	// 百分比与 % 归一化等价、与绝对计数不等价
	if normalizeName("中性粒细胞百分比") != normalizeName("中性粒细胞%") {
		t.Error("百分比 and % should normalize equal")
	}
	if normalizeName("中性粒细胞百分比") == normalizeName("中性粒细胞") {
		t.Error("percentage must differ from absolute count")
	}
}

func TestAliasHospitalFiltering(t *testing.T) {
	hosp1 := int64(1)
	hosp2 := int64(2)
	idx := &TestItemIndex{
		Candidates: []TestItemCandidate{
			{ID: 10, Name: "尿白细胞"},
			{ID: 20, Name: "白细胞计数"},
		},
		aliases: map[string][]aliasEntry{
			"白细胞": {{testItemID: 10, hospitalID: &hosp1}},
			"比重":  {{testItemID: 10, hospitalID: nil}},
		},
		categoryByID: map[int64]string{},
	}
	if got := idx.MatchForHospital("白细胞", &hosp1); got != 10 {
		t.Errorf("hospital alias should apply in its hospital, got %d", got)
	}
	if got := idx.MatchForHospital("白细胞", &hosp2); got != 20 {
		t.Errorf("other hospital alias must not apply; want contains match 20, got %d", got)
	}
	if got := idx.MatchForHospital("比重", &hosp2); got != 10 {
		t.Errorf("global alias should apply everywhere, got %d", got)
	}
}
