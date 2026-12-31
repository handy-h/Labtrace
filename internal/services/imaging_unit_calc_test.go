package services

import (
	"strings"
	"testing"

	"labtrace/internal/models"
)

func TestParseImagingFullWidthColonAndEmptyLabel(t *testing.T) {
	blocks := []OCRResult{
		{Text: "检查部位：胸部", Row: 0},
		{Text: "影像表现：双肺纹理增粗，所见结节影。", Row: 1},
		{Text: "诊断结论：", Row: 2},
		{Text: "双肺纹理增粗，请结合临床。", Row: 3},
		{Text: "检查日期：2026-02-30", Row: 4},
	}
	r := ParseImagingReport(blocks)
	if r.ExamSite != "胸部" {
		t.Errorf("ExamSite = %q, want 胸部 (full-width colon garble?)", r.ExamSite)
	}
	if !strings.Contains(r.ExamDescription, "所见结节影") {
		t.Errorf("description truncated by keyword in body: %q", r.ExamDescription)
	}
	if !strings.Contains(r.DiagnosisResult, "双肺纹理增粗") {
		t.Errorf("diagnosis body after empty label lost: %q", r.DiagnosisResult)
	}
	if r.SampleDate != "" {
		t.Errorf("invalid date 2026-02-30 should be rejected, got %q", r.SampleDate)
	}
}

func TestExtractAfterColonAndDate(t *testing.T) {
	if got := extractAfterColon("诊断结论：正常"); got != "正常" {
		t.Errorf("extractAfterColon full-width = %q", got)
	}
	if got := extractDateOnly("2026年1月2日 08:30"); got != "2026-01-02" {
		t.Errorf("extractDateOnly = %q", got)
	}
	if got := extractDateOnly("2026-13-01"); got != "" {
		t.Errorf("invalid month should be empty, got %q", got)
	}
}

func TestEvalSimpleExprVariants(t *testing.T) {
	cases := []struct {
		formula string
		x       float64
		want    float64
		wantErr bool
	}{
		{"x*18", 5, 90, false},
		{"x * 18", 5, 90, false},
		{"x*1.8e1", 5, 90, false},
		{"x*-2", 5, -10, false},
		{"-2*x", 5, -10, false},
		{"x/0", 5, 0, true},
		{"x*1e308", 10, 0, true}, // Inf
		{"y*2", 5, 0, true},
		{"x", 5, 5, false},
	}
	for _, c := range cases {
		got, err := EvalSimpleExpr(c.formula, c.x)
		if c.wantErr {
			if err == nil {
				t.Errorf("EvalSimpleExpr(%q,%v) should error, got %v", c.formula, c.x, got)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("EvalSimpleExpr(%q,%v) = %v,%v want %v", c.formula, c.x, got, err, c.want)
		}
	}
}

func TestCheckRuleCodeAndNameMatching(t *testing.T) {
	tpID, albID, globID := int64(1), int64(2), int64(3)
	codeToID := map[string]int64{"TP": tpID, "ALB": albID, "GLOB": globID}
	nameToID := map[string]int64{"总蛋白": tpID, "白蛋白": albID, "球蛋白": globID}
	items := []models.ReportItem{
		{TestItemID: &tpID, TestItemName: "总蛋白", OriginalValue: "70"},
		{TestItemID: &albID, TestItemName: "白蛋白", OriginalValue: "40"},
		{TestItemID: &globID, TestItemName: "球蛋白", OriginalValue: "25"},
	}
	// 代码公式 + 空格容忍，偏差 5 > 阈值 1 应告警
	w, err := checkRule(models.CalculationRule{Name: "TP校验", Formula: "TP = ALB + GLOB", Threshold: 1},
		items, codeToID, nameToID)
	if err != nil || w == nil {
		t.Fatalf("code formula should warn: w=%+v err=%v", w, err)
	}
	// 名称公式
	w, err = checkRule(models.CalculationRule{Name: "名称", Formula: "总蛋白=白蛋白+球蛋白", Threshold: 10},
		items, codeToID, nameToID)
	if err != nil || w != nil {
		t.Fatalf("name formula within threshold should not warn: w=%+v err=%v", w, err)
	}
	// 空右端拒绝、负阈值拒绝
	if _, err := checkRule(models.CalculationRule{Formula: "TP=", Threshold: 1}, items, codeToID, nameToID); err == nil {
		t.Error("empty RHS should error")
	}
	if _, err := checkRule(models.CalculationRule{Formula: "TP=ALB", Threshold: -1}, items, codeToID, nameToID); err == nil {
		t.Error("negative threshold should error")
	}
	// 未检项目返回 itemNotFound（调用方跳过）
	_, err = checkRule(models.CalculationRule{Formula: "TP=ALB+XXX", Threshold: 1}, items, codeToID, nameToID)
	if !isItemNotFound(err) {
		t.Errorf("missing item should be itemNotFound, got %v", err)
	}
}
