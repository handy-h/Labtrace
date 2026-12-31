package services

import (
	"crypto/md5"
	"encoding/hex"
	"sort"
	"strconv"
	"strings"

	"labtrace/internal/database"
)

// ItemSignature 用于报告内容级去重的条目签名（名称+结果+单位）。
type ItemSignature struct {
	Name  string
	Value string
	Unit  string
}

// normalizeSigPart 归一化签名的单个字段，消除 OCR 输出的无意义差异：
// 去空白、全角转半角、μ/µ 与 u 等价、英文转小写。
func normalizeSigPart(s string) string {
	s = normalizeFullWidthDigits(s)
	s = strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\n', '\r', '\u00a0', '\u3000':
			return -1
		case 'μ', 'µ':
			return 'u'
		case '（':
			return '('
		case '）':
			return ')'
		}
		return r
	}, s)
	return strings.ToLower(s)
}

// normalizeSigValue 归一化结果值：数值等价写法统一（1.5 == 1.50、
// 1,234 == 1234），删失符号保留（<0.5 != 0.5），定性值走标准形
// （阴性 == 阴性(-)）。
func normalizeSigValue(s string) string {
	s = normalizeSigPart(s)
	if s == "" {
		return ""
	}
	if cls := qualitativeClass(s); cls != "" {
		return NormalizeQualitative(s)
	}
	if v, censored, ok := parseCensoredValue(s); ok {
		return censored + strconv.FormatFloat(v, 'g', -1, 64)
	}
	return s
}

// meaningfulSignatures 过滤全空白噪声条目，返回参与指纹的条目数。
func meaningfulSignatures(items []ItemSignature) []string {
	parts := make([]string, 0, len(items))
	for _, it := range items {
		name := normalizeSigPart(it.Name)
		value := normalizeSigValue(it.Value)
		unit := normalizeSigPart(it.Unit)
		if name == "" && value == "" && unit == "" {
			continue
		}
		parts = append(parts, name+"|"+value+"|"+unit)
	}
	return parts
}

// ContentSignature 计算条目集合的内容指纹，与条目顺序无关。
// 空集合（或全空白噪声）返回空字符串——此前返回空串的 MD5，
// 空报告之间会互相误判重复；调用方应把空指纹视为「不判重」。
func ContentSignature(items []ItemSignature) string {
	parts := meaningfulSignatures(items)
	if len(parts) == 0 {
		return ""
	}
	sort.Strings(parts)
	sum := md5.Sum([]byte(strings.Join(parts, "\n")))
	return hex.EncodeToString(sum[:])
}

// LoadItemSignatures 从 report_items 表加载指定报告的条目签名集合。
func LoadItemSignatures(reportID int64) ([]ItemSignature, error) {
	rows, err := database.DB.Query(
		`SELECT test_item_name, original_value, original_unit FROM report_items WHERE report_id = ?`, reportID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var sigs []ItemSignature
	for rows.Next() {
		var s ItemSignature
		if err := rows.Scan(&s.Name, &s.Value, &s.Unit); err != nil {
			return nil, err
		}
		sigs = append(sigs, s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return sigs, nil
}

// FindIdenticalReport 在同一受检者 + 同一采样日期下，查找内容指纹完全一致的报告。
//
// 同日复查保护：条目数 <= 1 的报告不判重——单项报告同日复查数值相同
// 完全正常，此前会被误拦入库。空指纹同样不判重。
// 注意：判重检查与入库不在同一事务内时仍有并发窗口，调用方应在
// 入库事务内复查或接受极小概率重复（见报告说明）。
func FindIdenticalReport(subjectID int64, sampleDate string, excludeID int64, sig string, statuses ...string) (int64, error) {
	if sig == "" || len(statuses) == 0 {
		return 0, nil
	}

	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(statuses)), ",")
	args := make([]interface{}, 0, len(statuses)+3)
	args = append(args, subjectID, sampleDate, excludeID)
	for _, st := range statuses {
		args = append(args, st)
	}

	rows, err := database.DB.Query(
		`SELECT id FROM lab_reports
		 WHERE subject_id = ? AND sample_date = ? AND id != ? AND ocr_status IN (`+placeholders+`)
		 ORDER BY id`,
		args...,
	)
	if err != nil {
		return 0, err
	}
	defer rows.Close()

	var candidateIDs []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return 0, err
		}
		candidateIDs = append(candidateIDs, id)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	rows.Close()

	for _, cid := range candidateIDs {
		sigs, err := LoadItemSignatures(cid)
		if err != nil {
			return 0, err
		}
		if len(meaningfulSignatures(sigs)) <= 1 {
			continue // 单项/空报告不判重，避免误拦同日复查
		}
		if ContentSignature(sigs) == sig {
			return cid, nil
		}
	}
	return 0, nil
}
