package services

import (
	"testing"

	"labtrace/internal/models"
)

func f64(v float64) *float64 { return &v }

func TestCalculateFlagQualitative(t *testing.T) {
	negRI := &models.ReferenceInterval{ValueType: "qualitative", QualitativeValue: "阴性"}
	cases := []struct{ value, want string }{
		{"阴性", "阴性"}, {"-", "阴性"}, {"未检出", "阴性"}, {"Neg", "阴性"},
		{"阳性", "阳性"}, {"弱阳性", "阳性"}, {"±", "阳性"}, {"++", "阳性"},
		{"2+", "阳性"}, {"＋", "阳性"}, {"POSITIVE", "阳性"}, {"1:80", "阳性"},
		{"未知结果", ""}, {"", ""},
	}
	for _, c := range cases {
		if got := CalculateFlag(c.value, negRI); got != c.want {
			t.Errorf("CalculateFlag(%q, qualitative) = %q, want %q", c.value, got, c.want)
		}
	}
	// 定性区间无期望值时以阴性为基线
	ri := &models.ReferenceInterval{ValueType: "qualitative"}
	if got := CalculateFlag("阳性", ri); got != "阳性" {
		t.Errorf("qualitative without expected: got %q, want 阳性", got)
	}
}

func TestCalculateFlagNumericAndCensored(t *testing.T) {
	ri := &models.ReferenceInterval{ValueType: "numeric", ValueMin: f64(3.5), ValueMax: f64(9.5)}
	cases := []struct{ value, want string }{
		{"5.2", "normal"}, {"2.0", "L"}, {"12", "H"},
		{"<3.0", "L"}, // 确定低于下限
		{"<0.5", "L"},
		{"<5.0", ""}, // 无法确定，不误标
		{">10", "H"},
		{">5.0", ""},
		{"阴性", ""},     // 数值区间+定性文本不默认阴性
		{"1,234", "H"}, // 千分位
		{"5.2↑", "normal"},
	}
	for _, c := range cases {
		if got := CalculateFlag(c.value, ri); got != c.want {
			t.Errorf("CalculateFlag(%q) = %q, want %q", c.value, got, c.want)
		}
	}
}

func TestMatchBestRefAgeUnitAndSingleSided(t *testing.T) {
	// 新生儿区间按天配置：0-28天；成人区间 >=18岁单边
	newborn := models.ReferenceInterval{ID: 1, Gender: "不限", AgeMin: f64(0), AgeMax: f64(28), AgeUnit: "天"}
	adult := models.ReferenceInterval{ID: 2, Gender: "不限", AgeMin: f64(18), AgeUnit: "岁"}
	child := models.ReferenceInterval{ID: 3, Gender: "不限", AgeMax: f64(18), AgeUnit: "岁"}
	cands := []models.ReferenceInterval{newborn, adult, child}

	if got := MatchBestRef(cands, "男", 10.0/365.25); got == nil || got.ID != 1 {
		t.Errorf("10天新生儿应匹配按天区间, got %+v", got)
	}
	if got := MatchBestRef(cands, "男", 30); got == nil || got.ID != 2 {
		t.Errorf("30岁应匹配单边成人区间, got %+v", got)
	}
	if got := MatchBestRef(cands, "男", 10); got == nil || got.ID != 3 {
		t.Errorf("10岁应匹配单边儿童区间, got %+v", got)
	}
	// 年龄未知（-1）：带界限区间都不匹配
	if got := MatchBestRef(cands, "男", -1); got != nil {
		t.Errorf("年龄未知不应匹配带界限区间, got %+v", got)
	}
	// 同分更窄优先
	wide := models.ReferenceInterval{ID: 4, Gender: "男", AgeMin: f64(18), AgeMax: f64(60), AgeUnit: "岁"}
	narrow := models.ReferenceInterval{ID: 5, Gender: "男", AgeMin: f64(20), AgeMax: f64(30), AgeUnit: "岁"}
	if got := MatchBestRef([]models.ReferenceInterval{wide, narrow}, "男", 25); got == nil || got.ID != 5 {
		t.Errorf("同分应取更窄区间, got %+v", got)
	}
	if got := MatchBestRef([]models.ReferenceInterval{narrow, wide}, "男", 25); got == nil || got.ID != 5 {
		t.Errorf("顺序无关, got %+v", got)
	}
}

func TestCalcAgeYearsCalendar(t *testing.T) {
	// 生日当天整岁
	age, err := CalcAgeYearsE("2000-06-15", "2026-06-15")
	if err != nil || age != 26 {
		t.Errorf("birthday age = %v, %v; want 26", age, err)
	}
	// 生日前一天不足整岁
	age, err = CalcAgeYearsE("2000-06-15", "2026-06-14")
	if err != nil || age >= 26 || age < 25.9 {
		t.Errorf("day before birthday age = %v, %v; want ~25.997", age, err)
	}
	// 带时间日期
	if _, err := CalcAgeYearsE("2000-06-15", "2026-06-15 08:30:00"); err != nil {
		t.Errorf("datetime sample date should parse: %v", err)
	}
	// 无效日期报错，CalcAgeYears 返回 -1 而非 0
	if _, err := CalcAgeYearsE("2000-02-30", "2026-01-01"); err == nil {
		t.Error("invalid birth date should error")
	}
	if got := CalcAgeYears("bad", "2026-01-01"); got != -1 {
		t.Errorf("CalcAgeYears invalid = %v, want -1", got)
	}
	if _, err := CalcAgeYearsE("2026-01-02", "2026-01-01"); err == nil {
		t.Error("sample before birth should error")
	}
}

func TestParseRefRangePtr(t *testing.T) {
	cases := []struct {
		in      string
		wantMin *float64
		wantMax *float64
		wantOK  bool
	}{
		{"3.5-9.5", f64(3.5), f64(9.5), true},
		{"-5--1", f64(-5), f64(-1), true},
		{"3.5～9.5", f64(3.5), f64(9.5), true},
		{"≤5", nil, f64(5), true},
		{"<0.5", nil, f64(0.5), true},
		{"≥10", f64(10), nil, true},
		{"abc", nil, nil, false},
		{"", nil, nil, false},
	}
	for _, c := range cases {
		min, max, ok := parseRefRangePtr(c.in)
		if ok != c.wantOK {
			t.Errorf("parseRefRangePtr(%q) ok=%v want %v", c.in, ok, c.wantOK)
			continue
		}
		if (min == nil) != (c.wantMin == nil) || (min != nil && *min != *c.wantMin) {
			t.Errorf("parseRefRangePtr(%q) min=%v want %v", c.in, min, c.wantMin)
		}
		if (max == nil) != (c.wantMax == nil) || (max != nil && *max != *c.wantMax) {
			t.Errorf("parseRefRangePtr(%q) max=%v want %v", c.in, max, c.wantMax)
		}
	}
}
