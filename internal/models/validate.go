package models

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// 基础校验方法：供 handlers 在落库前调用（此前完全依赖 DB CHECK 约束，
// 非法值要到 INSERT 时才以 500 形式暴露）。不加 binding 标签，避免
// 改变既有 ShouldBindJSON 的绑定行为；调用方显式 Validate()。

func validDate(s string) bool {
	s = strings.TrimSpace(s)
	for _, f := range []string{"2006-01-02", "2006/01/02", "2006.01.02"} {
		if _, err := time.Parse(f, s); err == nil {
			return true
		}
	}
	return false
}

func (s Subject) Validate() error {
	if strings.TrimSpace(s.Name) == "" {
		return fmt.Errorf("name is required")
	}
	if s.Gender != "男" && s.Gender != "女" {
		return fmt.Errorf("gender must be 男 or 女")
	}
	if !validDate(s.BirthDate) {
		return fmt.Errorf("birth_date must be a valid date (YYYY-MM-DD)")
	}
	return nil
}

func (t TestItem) Validate() error {
	if strings.TrimSpace(t.StandardName) == "" {
		return fmt.Errorf("standard_name is required")
	}
	switch t.ValueType {
	case "", "numeric", "titer", "qualitative":
	default:
		return fmt.Errorf("value_type must be numeric, titer or qualitative")
	}
	return nil
}

func (r ReferenceInterval) Validate() error {
	switch r.Gender {
	case "", "男", "女", "不限":
	default:
		return fmt.Errorf("gender must be 男, 女 or 不限")
	}
	switch r.AgeUnit {
	case "", "岁", "月", "天":
	default:
		return fmt.Errorf("age_unit must be 岁, 月 or 天")
	}
	if r.AgeMin != nil && (*r.AgeMin < 0 || math.IsNaN(*r.AgeMin)) {
		return fmt.Errorf("age_min must be >= 0")
	}
	if r.AgeMax != nil && (*r.AgeMax < 0 || math.IsNaN(*r.AgeMax)) {
		return fmt.Errorf("age_max must be >= 0")
	}
	if r.AgeMin != nil && r.AgeMax != nil && *r.AgeMin > *r.AgeMax {
		return fmt.Errorf("age_min must be <= age_max")
	}
	if r.ValueMin != nil && r.ValueMax != nil && *r.ValueMin > *r.ValueMax {
		return fmt.Errorf("value_min must be <= value_max")
	}
	switch r.ValueType {
	case "", "numeric", "titer", "qualitative":
	default:
		return fmt.Errorf("value_type must be numeric, titer or qualitative")
	}
	return nil
}

func (c CalculationRule) Validate() error {
	if strings.TrimSpace(c.Formula) == "" {
		return fmt.Errorf("formula is required")
	}
	if c.Threshold < 0 || math.IsNaN(c.Threshold) || math.IsInf(c.Threshold, 0) {
		return fmt.Errorf("threshold must be >= 0")
	}
	return nil
}

func (u UnitConversion) Validate() error {
	if strings.TrimSpace(u.SourceUnit) == "" || strings.TrimSpace(u.TargetUnit) == "" {
		return fmt.Errorf("source_unit and target_unit are required")
	}
	if strings.TrimSpace(u.Formula) == "" {
		return fmt.Errorf("formula is required")
	}
	return nil
}
