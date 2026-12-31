package services

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"

	"labtrace/internal/database"
)

// setupTestDB 打开临时 SQLite 数据库（跑真实迁移），测试结束关闭。
func setupTestDB(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "labtrace.db")
	if err := database.Open(dbPath); err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() {
		StopAuditWorker()
		database.Close()
	})
	return dbPath
}

func TestBackupExportImportRoundTrip(t *testing.T) {
	dbPath := setupTestDB(t)
	dir := filepath.Dir(dbPath)
	uploadDir := filepath.Join(dir, "uploads")
	backupDir := filepath.Join(dir, "backups")
	os.MkdirAll(uploadDir, 0700)

	// 附件与缩略图（同名文件在不同子目录，验证 zip 内不覆盖）
	os.MkdirAll(filepath.Join(uploadDir, "a"), 0700)
	os.MkdirAll(filepath.Join(uploadDir, "b"), 0700)
	fileA := filepath.Join(uploadDir, "a", "report.png")
	fileB := filepath.Join(uploadDir, "b", "report.png")
	thumb := filepath.Join(uploadDir, "thumb.png")
	os.WriteFile(fileA, []byte("image-a"), 0600)
	os.WriteFile(fileB, []byte("image-b"), 0600)
	os.WriteFile(thumb, []byte("thumb"), 0600)

	db := database.DB
	if _, err := db.Exec(`INSERT INTO subjects (id, name, gender, birth_date) VALUES (1, '测试', '男', '2000-01-01')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO lab_reports (id, subject_id, sample_date, file_path, file_md5, ocr_status)
		VALUES (1, 1, '2026-01-02', ?, 'md5a', 'imported')`, fileA); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO imaging_reports (id, subject_id, sample_date, file_path, file_md5, ocr_status, thumbnail_path)
		VALUES (1, 1, '2026-01-02', ?, 'md5b', 'imported', ?)`, fileB, thumb); err != nil {
		t.Fatal(err)
	}

	filename, size, err := ExportBackup(dbPath, uploadDir, backupDir, "test")
	if err != nil {
		t.Fatalf("ExportBackup: %v", err)
	}
	if size <= 0 {
		t.Fatal("backup size should > 0")
	}
	zipPath := filepath.Join(backupDir, filename)
	if fi, err := os.Stat(zipPath); err != nil || fi.Mode().Perm() != 0600 {
		t.Errorf("backup zip perm = %v, %v; want 0600", fi.Mode().Perm(), err)
	}
	// zip 内条目：数据库 + 3 个附件且路径不重复
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	names := make(map[string]bool)
	for _, f := range zr.File {
		if names[f.Name] {
			t.Errorf("duplicate zip entry: %s", f.Name)
		}
		names[f.Name] = true
	}
	zr.Close()
	if len(names) != 4 {
		t.Errorf("zip entries = %v, want db + 3 files", names)
	}

	// 删除数据后恢复
	if _, err := db.Exec(`DELETE FROM subjects WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if err := ImportBackup(dbPath, uploadDir, zipPath); err != nil {
		t.Fatalf("ImportBackup: %v", err)
	}
	var count int
	if err := database.DB.QueryRow(`SELECT COUNT(*) FROM subjects WHERE id = 1`).Scan(&count); err != nil || count != 1 {
		t.Errorf("subject not restored: count=%d err=%v", count, err)
	}
	// 安全备份应存在
	matches, _ := filepath.Glob(dbPath + ".pre-restore-*.bak")
	if len(matches) == 0 {
		t.Error("pre-restore safety backup not created")
	}
	// 附件内容恢复
	if data, err := os.ReadFile(fileA); err != nil || string(data) != "image-a" {
		t.Errorf("attachment a = %q, %v", data, err)
	}
	if data, err := os.ReadFile(fileB); err != nil || string(data) != "image-b" {
		t.Errorf("attachment b = %q, %v", data, err)
	}
}

func TestBackupExportMissingAttachmentFails(t *testing.T) {
	dbPath := setupTestDB(t)
	dir := filepath.Dir(dbPath)
	uploadDir := filepath.Join(dir, "uploads")
	backupDir := filepath.Join(dir, "backups")
	os.MkdirAll(uploadDir, 0700)
	db := database.DB
	db.Exec(`INSERT INTO subjects (id, name, gender, birth_date) VALUES (1, '测试', '女', '2000-01-01')`)
	db.Exec(`INSERT INTO lab_reports (id, subject_id, sample_date, file_path, ocr_status)
		VALUES (1, 1, '2026-01-02', ?, 'imported')`, filepath.Join(uploadDir, "missing.png"))
	if _, _, err := ExportBackup(dbPath, uploadDir, backupDir, "test"); err == nil {
		t.Fatal("export with missing attachment should fail, not silently succeed")
	}
}

func TestAuditChainTamperDetection(t *testing.T) {
	setupTestDB(t)
	t.Setenv("AUDIT_HMAC_KEY", "test-key-at-least-16-bytes-long")
	InitAuditWorker()
	LogAction("create", "创建", "subject", 1, map[string]string{"name": "a"})
	LogAction("update", "更新", "subject", 1, map[string]string{"name": "b"})
	StopAuditWorker()
	StopAuditWorker() // 重复 Stop 不 panic
	// 关停后 LogAction 同步写入不丢
	LogAction("delete", "删除", "subject", 1, nil)

	tampered, verified, err := VerifyAuditIntegrity()
	if err != nil || len(tampered) != 0 || verified != 3 {
		t.Fatalf("verify clean chain: tampered=%v verified=%d err=%v", tampered, verified, err)
	}

	// 篡改中间行 details 应被检出
	if _, err := database.DB.Exec(`UPDATE audit_logs SET details = '{"name":"evil"}' WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	tampered, verified, err = VerifyAuditIntegrity()
	if err != nil || len(tampered) != 1 || tampered[0] != 2 || verified != 2 {
		t.Fatalf("tamper not detected correctly: tampered=%v verified=%d err=%v", tampered, verified, err)
	}

	// 恢复后删中间行：下一行链断裂应被检出
	if _, err := database.DB.Exec(`DELETE FROM audit_logs WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	tampered, _, err = VerifyAuditIntegrity()
	if err != nil || len(tampered) == 0 {
		t.Fatalf("row deletion not detected: tampered=%v err=%v", tampered, err)
	}
}

func TestOCRQuotaCheckAndReserve(t *testing.T) {
	setupTestDB(t)
	SetOCRQuotaMonthly(2)
	defer SetOCRQuotaMonthly(200)

	ok, err := CheckOCRQuota()
	if err != nil || !ok {
		t.Fatalf("initial check: ok=%v err=%v", ok, err)
	}
	for i := 0; i < 2; i++ {
		reserved, err := TryReserveOCRQuota()
		if err != nil || !reserved {
			t.Fatalf("reserve %d: %v %v", i, reserved, err)
		}
		if err := RecordOCRCallResult(true); err != nil {
			t.Fatal(err)
		}
	}
	// 超额后预留失败、检查不通过
	if reserved, err := TryReserveOCRQuota(); err != nil || reserved {
		t.Errorf("over-quota reserve should fail: %v %v", reserved, err)
	}
	if ok, _ := CheckOCRQuota(); ok {
		t.Error("over-quota check should be false")
	}
	q, err := GetOCRQuota()
	if err != nil || q.UsedCount != 2 || q.SuccessCount != 2 {
		t.Errorf("quota stats wrong: %+v %v", q, err)
	}
	// UpdateOCRQuota 校验
	if err := UpdateOCRQuota("2026-13", 1); err == nil {
		t.Error("invalid month should error")
	}
	if err := UpdateOCRQuota("2026-01", -1); err == nil {
		t.Error("negative used_count should error")
	}
	if err := UpdateOCRQuota(q.YearMonth, 1); err != nil {
		t.Fatal(err)
	}
	q, _ = GetOCRQuota()
	if q.UsedCount != 1 || q.SuccessCount+q.FailCount != 1 {
		t.Errorf("calibrated stats inconsistent: %+v", q)
	}
}

func TestTrendQualitativeNotZero(t *testing.T) {
	setupTestDB(t)
	db := database.DB
	db.Exec(`INSERT INTO subjects (id, name, gender, birth_date) VALUES (1, '测试', '男', '2000-01-01')`)
	db.Exec(`INSERT INTO test_items (id, code, standard_name, value_type) VALUES (1, 'UPRO', '尿蛋白', 'qualitative')`)
	db.Exec(`INSERT INTO lab_reports (id, subject_id, sample_date, ocr_status) VALUES (1, 1, '2026-01-02', 'imported')`)
	db.Exec(`INSERT INTO report_items (report_id, test_item_id, test_item_name, original_value)
		VALUES (1, 1, '尿蛋白', '阳性')`)
	db.Exec(`INSERT INTO lab_reports (id, subject_id, sample_date, ocr_status) VALUES (2, 1, '2026-02-02', 'imported')`)
	db.Exec(`INSERT INTO report_items (report_id, test_item_id, test_item_name, original_value)
		VALUES (2, 1, '尿蛋白', '<0.5')`)

	points, err := GetTrendData(1, 1, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(points) != 2 {
		t.Fatalf("points = %d", len(points))
	}
	if points[0].ConvertedValue != nil || points[0].ValueKnown {
		t.Errorf("qualitative point must have nil converted value, got %+v", points[0])
	}
	if points[1].ConvertedValue != nil || points[1].Censored != "<" || points[1].CensorBound == nil {
		t.Errorf("censored point must be annotated, got %+v", points[1])
	}
}
