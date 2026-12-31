package services

import (
	"database/sql"
	"fmt"
	"regexp"
	"sync/atomic"
	"time"

	"labtrace/internal/appconst"
	"labtrace/internal/database"
)

// ocrQuotaMonthly is the monthly quota limit, set from config at startup.
var ocrQuotaMonthly int32 = appconst.OCRQuotaDefault

// SetOCRQuotaMonthly sets the monthly OCR quota from config.
func SetOCRQuotaMonthly(n int) {
	if n > 0 {
		atomic.StoreInt32(&ocrQuotaMonthly, int32(n))
	}
}

// OCRQuota represents monthly OCR usage statistics.
type OCRQuota struct {
	YearMonth    string `json:"year_month"`
	TotalQuota   int    `json:"total_quota"`
	UsedCount    int    `json:"used_count"`
	SuccessCount int    `json:"success_count"`
	FailCount    int    `json:"fail_count"`
}

// CheckOCRQuota 在调用付费 OCR 前检查本月配额是否还有余量。
// 此前配额只记账从不拦截，阿里云账单无上限保护。
// 注意：Check + 事后 RecordOCRCall 之间有竞态窗口（并发请求可能同时
// 通过检查）；要求严格不超额时应改用 TryReserveOCRQuota 原子预留，
// 调用完成后再用 RecordOCRCallResult 记录成败（不要再调 RecordOCRCall，
// 否则 used_count 会重复计数）。
func CheckOCRQuota() (bool, error) {
	q, err := GetOCRQuota()
	if err != nil {
		return false, err
	}
	return q.UsedCount < q.TotalQuota, nil
}

// TryReserveOCRQuota 原子地预留一次 OCR 调用额度：used_count 自增，
// 达到上限时返回 (false, nil) 且不计数。调用完成后用
// RecordOCRCallResult(success) 记录成败（只动 success/fail 计数）。
func TryReserveOCRQuota() (bool, error) {
	ym := currentYearMonth()
	if err := ensureQuotaRow(ym); err != nil {
		return false, err
	}
	res, err := database.DB.Exec(
		`UPDATE ocr_quotas SET used_count = used_count + 1, total_quota = ?, updated_at = datetime('now')
		 WHERE year_month = ? AND used_count < ?`,
		int(atomic.LoadInt32(&ocrQuotaMonthly)), ym, int(atomic.LoadInt32(&ocrQuotaMonthly)),
	)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// RecordOCRCallResult 记录一次已预留（TryReserveOCRQuota）调用的成败，
// 只更新 success_count/fail_count，不再动 used_count。
func RecordOCRCallResult(success bool) error {
	ym := currentYearMonth()
	col := "fail_count"
	if success {
		col = "success_count"
	}
	_, err := database.DB.Exec(
		`UPDATE ocr_quotas SET `+col+` = `+col+` + 1, updated_at = datetime('now') WHERE year_month = ?`, ym,
	)
	return err
}

// RecordOCRCall records a single OCR API call in the current month's quota.
// 与 TryReserveOCRQuota 二选一：直接调用本函数时 used/success/fail 一并计数。
func RecordOCRCall(success bool) error {
	ym := currentYearMonth()
	successInc, failInc := 0, 1
	if success {
		successInc, failInc = 1, 0
	}
	// 单条 upsert 原子计数，避免先 ensure 再 update 的两步竞态
	_, err := database.DB.Exec(
		`INSERT INTO ocr_quotas (year_month, total_quota, used_count, success_count, fail_count)
		 VALUES (?, ?, 1, ?, ?)
		 ON CONFLICT(year_month) DO UPDATE SET
		   used_count = used_count + 1,
		   success_count = success_count + excluded.success_count,
		   fail_count = fail_count + excluded.fail_count,
		   total_quota = excluded.total_quota,
		   updated_at = datetime('now')`,
		ym, int(atomic.LoadInt32(&ocrQuotaMonthly)), successInc, failInc,
	)
	return err
}

// GetOCRQuota returns the current month's OCR quota info.
// 只读：本月尚无记录时返回零值，不写库（GET 不应有副作用）。
func GetOCRQuota() (*OCRQuota, error) {
	ym := currentYearMonth()
	q := &OCRQuota{YearMonth: ym, TotalQuota: int(atomic.LoadInt32(&ocrQuotaMonthly))}
	err := database.DB.QueryRow(
		`SELECT used_count, success_count, fail_count FROM ocr_quotas WHERE year_month = ?`, ym,
	).Scan(&q.UsedCount, &q.SuccessCount, &q.FailCount)
	if err == sql.ErrNoRows {
		return q, nil
	}
	if err != nil {
		return nil, fmt.Errorf("query quota: %w", err)
	}
	return q, nil
}

var reYearMonth = regexp.MustCompile(`^\d{4}-(0[1-9]|1[0-2])$`)

// UpdateOCRQuota updates the used_count for a given month (admin manual calibration).
// 校验月份格式与非负，并保持 success+fail == used 的统计一致性。
func UpdateOCRQuota(yearMonth string, usedCount int) error {
	if !reYearMonth.MatchString(yearMonth) {
		return fmt.Errorf("invalid year_month %q, want YYYY-MM", yearMonth)
	}
	if usedCount < 0 {
		return fmt.Errorf("used_count must be >= 0")
	}
	if err := ensureQuotaRow(yearMonth); err != nil {
		return err
	}
	// 校准后 success 不超过 used，fail 补齐差额
	_, err := database.DB.Exec(
		`UPDATE ocr_quotas SET
		   used_count = ?,
		   success_count = MIN(success_count, ?),
		   fail_count = ? - MIN(success_count, ?),
		   updated_at = datetime('now')
		 WHERE year_month = ?`,
		usedCount, usedCount, usedCount, usedCount, yearMonth,
	)
	return err
}

// ensureQuotaRow creates a quota row for the given year_month if it doesn't exist.
func ensureQuotaRow(yearMonth string) error {
	_, err := database.DB.Exec(
		`INSERT OR IGNORE INTO ocr_quotas (year_month, total_quota, used_count, success_count, fail_count) VALUES (?, ?, 0, 0, 0)`,
		yearMonth, int(atomic.LoadInt32(&ocrQuotaMonthly)),
	)
	return err
}

// currentYearMonth 返回当前年月（服务器本地时区）。
// 注意：与阿里云计费时区（北京时间）不一致时，月初/月末边界会有错位；
// 部署时应保证服务器时区为 Asia/Shanghai。
func currentYearMonth() string {
	now := time.Now() // 本地时区
	return fmt.Sprintf("%d-%02d", now.Year(), now.Month())
}
