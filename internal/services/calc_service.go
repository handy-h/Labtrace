package services

import (
	"fmt"
	"log"
	"math"
	"strconv"
	"strings"

	"labtrace/internal/database"
	"labtrace/internal/models"
)

// CalcWarning represents a calculation validation warning.
type CalcWarning struct {
	RuleName  string  `json:"rule_name"`
	Formula   string  `json:"formula"`
	Expected  float64 `json:"expected"`
	Actual    float64 `json:"actual"`
	Deviation float64 `json:"deviation"`
	Threshold float64 `json:"threshold"`
}

// ValidateCalculations checks all calculation rules against the given report items.
// 公式中的标识符可以是项目代码（TP=ALB+GLOB）、标准名或报告中的原始名称——
// 此前只拿代码去和 TestItemName 比对，代码与名称对不上时规则永远不触发。
// 规则求值错误不再静默吞掉：记日志并汇总返回 error（warnings 仍返回已算出的部分）。
// 但「报告里没有该项目」属正常情况（本次未检），不算错误。
func ValidateCalculations(items []models.ReportItem) ([]CalcWarning, error) {
	if database.DB == nil {
		return nil, fmt.Errorf("database not open")
	}
	// 代码/标准名 → test_item_id 映射，供公式标识符解析
	codeToID, nameToID, err := loadTestItemCodeMaps()
	if err != nil {
		return nil, err
	}

	rows, err := database.DB.Query(`SELECT id, name, formula, threshold, test_item_ids FROM calculation_rules ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var rules []models.CalculationRule
	for rows.Next() {
		var rule models.CalculationRule
		if err := rows.Scan(&rule.ID, &rule.Name, &rule.Formula, &rule.Threshold, &rule.TestItemIDs); err != nil {
			return nil, err
		}
		rules = append(rules, rule)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()

	var warnings []CalcWarning
	var ruleErrs []string
	for _, rule := range rules {
		warning, err := checkRule(rule, items, codeToID, nameToID)
		if err != nil {
			if isItemNotFound(err) {
				continue // 本次报告未检该项目，规则不适用
			}
			log.Printf("[calc] 规则 %q (%s) 求值失败: %v", rule.Name, rule.Formula, err)
			ruleErrs = append(ruleErrs, fmt.Sprintf("rule %q: %v", rule.Name, err))
			continue
		}
		if warning != nil {
			warnings = append(warnings, *warning)
		}
	}
	if len(ruleErrs) > 0 {
		return warnings, fmt.Errorf("calculation rule errors: %s", strings.Join(ruleErrs, "; "))
	}
	return warnings, nil
}

func loadTestItemCodeMaps() (codeToID, nameToID map[string]int64, err error) {
	codeToID = make(map[string]int64)
	nameToID = make(map[string]int64)
	rows, err := database.DB.Query(`SELECT id, code, standard_name FROM test_items ORDER BY id`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var code, name string
		if err := rows.Scan(&id, &code, &name); err != nil {
			return nil, nil, err
		}
		if code != "" {
			if _, exists := codeToID[strings.ToUpper(code)]; !exists {
				codeToID[strings.ToUpper(code)] = id
			}
		}
		if name != "" {
			if _, exists := nameToID[name]; !exists {
				nameToID[name] = id
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	return codeToID, nameToID, nil
}

type itemNotFoundError struct{ token string }

func (e itemNotFoundError) Error() string { return fmt.Sprintf("item %s not found", e.token) }

func isItemNotFound(err error) bool {
	_, ok := err.(itemNotFoundError)
	return ok
}

// checkRule evaluates a single calculation rule against report items.
// Supported format: "LHS=RHS" where RHS is a sum/difference of item
// codes or names, spaces tolerated (e.g., "TP = ALB + GLOB").
func checkRule(rule models.CalculationRule, items []models.ReportItem, codeToID, nameToID map[string]int64) (*CalcWarning, error) {
	if rule.Threshold < 0 || math.IsNaN(rule.Threshold) {
		return nil, fmt.Errorf("invalid threshold %v", rule.Threshold)
	}
	if len(rule.Formula) > 500 {
		return nil, fmt.Errorf("formula too long: %d characters", len(rule.Formula))
	}
	parts := strings.SplitN(rule.Formula, "=", 2)
	if len(parts) != 2 {
		return nil, fmt.Errorf("invalid formula: %s", rule.Formula)
	}
	lhsToken := strings.TrimSpace(parts[0])
	rhsExpr := strings.TrimSpace(parts[1])
	if lhsToken == "" {
		return nil, fmt.Errorf("empty LHS in formula: %s", rule.Formula)
	}
	if rhsExpr == "" {
		return nil, fmt.Errorf("empty RHS in formula: %s", rule.Formula)
	}

	lhsValue, err := findItemValue(lhsToken, items, codeToID, nameToID)
	if err != nil {
		return nil, err
	}
	rhsValue, err := evalSumExpr(rhsExpr, items, codeToID, nameToID)
	if err != nil {
		return nil, err
	}

	deviation := math.Abs(lhsValue - rhsValue)
	if deviation > rule.Threshold {
		return &CalcWarning{
			RuleName:  rule.Name,
			Formula:   rule.Formula,
			Expected:  rhsValue,
			Actual:    lhsValue,
			Deviation: deviation,
			Threshold: rule.Threshold,
		}, nil
	}
	return nil, nil
}

// findItemValue 按代码、标准名或报告原始名称查找条目数值。
// 优先 normalized_value，其次解析 original_value（容忍删失/箭头/千分位）。
func findItemValue(token string, items []models.ReportItem, codeToID, nameToID map[string]int64) (float64, error) {
	token = strings.TrimSpace(token)
	// 数值常量项（如 TP=ALB+5）直接返回
	if v, err := strconv.ParseFloat(token, 64); err == nil {
		return v, nil
	}
	wantID := int64(0)
	if id, ok := codeToID[strings.ToUpper(token)]; ok {
		wantID = id
	} else if id, ok := nameToID[token]; ok {
		wantID = id
	}
	for _, item := range items {
		matched := item.TestItemName == token ||
			(wantID > 0 && item.TestItemID != nil && *item.TestItemID == wantID)
		if !matched {
			continue
		}
		if item.NormalizedValue != nil {
			return *item.NormalizedValue, nil
		}
		if v, censored, ok := parseCensoredValue(item.OriginalValue); ok && censored == "" {
			return v, nil
		}
		return 0, fmt.Errorf("item %s value %q is not numeric", token, item.OriginalValue)
	}
	return 0, itemNotFoundError{token: token}
}

// evalSumExpr evaluates "ALB+GLOB", "ALB + GLOB - XXX" 等加减表达式。
func evalSumExpr(expr string, items []models.ReportItem, codeToID, nameToID map[string]int64) (float64, error) {
	// 按 + / - 切分并保留符号；标识符本身可含 -（如 CK-MB），
	// 因此只把「两侧有空格或位于项首」的 - 视为减号，紧贴字母的 - 视为名称一部分。
	type term struct {
		sign  float64
		token string
	}
	var terms []term
	sign := 1.0
	start := 0
	runes := []rune(expr)
	flush := func(end int) {
		tok := strings.TrimSpace(string(runes[start:end]))
		if tok != "" {
			terms = append(terms, term{sign: sign, token: tok})
		}
	}
	for i, r := range runes {
		if r == '+' {
			flush(i)
			sign = 1
			start = i + 1
		} else if r == '-' && i > start {
			// 前一字符是空格或数字/字母且后一字符是空格时才作减号，
			// 避免把 CK-MB、D-二聚体 这类名称切开。
			prevSpace := runes[i-1] == ' '
			nextSpace := i+1 < len(runes) && runes[i+1] == ' '
			if prevSpace || nextSpace {
				flush(i)
				sign = -1
				start = i + 1
			}
		}
	}
	flush(len(runes))

	if len(terms) == 0 {
		return 0, fmt.Errorf("empty expression: %s", expr)
	}
	if len(terms) > 20 {
		return 0, fmt.Errorf("too many terms in expression: %d", len(terms))
	}
	total := 0.0
	for _, t := range terms {
		val, err := findItemValue(t.token, items, codeToID, nameToID)
		if err != nil {
			return 0, err
		}
		total += t.sign * val
	}
	return total, nil
}
