package database

import (
	"database/sql"
	"fmt"
	"log"
	"strings"
)

func migrate(db *sql.DB) error {
	ddl := `
	CREATE TABLE IF NOT EXISTS subjects (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL,
		gender TEXT NOT NULL CHECK(gender IN ('男','女')),
		birth_date TEXT NOT NULL,
		created_at TEXT NOT NULL DEFAULT (datetime('now')),
		updated_at TEXT NOT NULL DEFAULT (datetime('now'))
	);

	CREATE TABLE IF NOT EXISTS hospitals (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL UNIQUE,
		created_at TEXT NOT NULL DEFAULT (datetime('now'))
	);

	CREATE TABLE IF NOT EXISTS test_items (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		code TEXT NOT NULL UNIQUE,
		standard_name TEXT NOT NULL,
		category TEXT NOT NULL DEFAULT '',
		default_unit TEXT NOT NULL DEFAULT '',
		value_type TEXT NOT NULL DEFAULT 'numeric' CHECK(value_type IN ('numeric','titer','qualitative')),
		created_at TEXT NOT NULL DEFAULT (datetime('now'))
	);

	CREATE TABLE IF NOT EXISTS test_item_aliases (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		test_item_id INTEGER NOT NULL REFERENCES test_items(id) ON DELETE CASCADE,
		hospital_id INTEGER REFERENCES hospitals(id) ON DELETE SET NULL,
		alias_name TEXT NOT NULL,
		created_at TEXT NOT NULL DEFAULT (datetime('now'))
	);

	CREATE TABLE IF NOT EXISTS reference_intervals (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		test_item_id INTEGER NOT NULL REFERENCES test_items(id) ON DELETE CASCADE,
		gender TEXT NOT NULL DEFAULT '不限' CHECK(gender IN ('男','女','不限')),
		age_min REAL,
		age_max REAL,
		age_unit TEXT NOT NULL DEFAULT '岁' CHECK(age_unit IN ('岁','月','天')),
		value_min REAL,
		value_max REAL,
		value_type TEXT NOT NULL DEFAULT 'numeric' CHECK(value_type IN ('numeric','titer','qualitative')),
		qualitative_value TEXT DEFAULT '',
		created_at TEXT NOT NULL DEFAULT (datetime('now'))
	);

	CREATE TABLE IF NOT EXISTS unit_conversions (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		test_item_id INTEGER NOT NULL REFERENCES test_items(id) ON DELETE CASCADE,
		source_unit TEXT NOT NULL,
		target_unit TEXT NOT NULL,
		formula TEXT NOT NULL,
		example_input REAL NOT NULL DEFAULT 0,
		example_output REAL NOT NULL DEFAULT 0,
		created_at TEXT NOT NULL DEFAULT (datetime('now'))
	);

	CREATE TABLE IF NOT EXISTS calculation_rules (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL,
		formula TEXT NOT NULL,
		threshold REAL NOT NULL DEFAULT 1.0,
		test_item_ids TEXT NOT NULL DEFAULT '[]',
		created_at TEXT NOT NULL DEFAULT (datetime('now'))
	);

	CREATE TABLE IF NOT EXISTS lab_reports (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		subject_id INTEGER NOT NULL REFERENCES subjects(id) ON DELETE CASCADE,
		hospital_id INTEGER REFERENCES hospitals(id) ON DELETE SET NULL,
		sample_date TEXT NOT NULL,
		file_path TEXT NOT NULL DEFAULT '',
		file_md5 TEXT NOT NULL DEFAULT '',
		ocr_status TEXT NOT NULL DEFAULT 'pending' CHECK(ocr_status IN ('pending','processing','review','imported','failed')),
		ocr_raw_json TEXT NOT NULL DEFAULT '',
		whole_report_notes TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL DEFAULT (datetime('now'))
	);

	CREATE TABLE IF NOT EXISTS report_items (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		report_id INTEGER NOT NULL REFERENCES lab_reports(id) ON DELETE CASCADE,
		test_item_id INTEGER REFERENCES test_items(id) ON DELETE SET NULL,
		original_value TEXT NOT NULL DEFAULT '',
		normalized_value REAL,
		original_unit TEXT NOT NULL DEFAULT '',
		normalized_unit TEXT NOT NULL DEFAULT '',
		confidence INTEGER NOT NULL DEFAULT 100 CHECK(confidence >= 0 AND confidence <= 100),
		ref_interval_id INTEGER REFERENCES reference_intervals(id) ON DELETE SET NULL,
		flag TEXT NOT NULL DEFAULT '' CHECK(flag IN ('','H','L','阳性','阴性','normal')),
		row_notes TEXT NOT NULL DEFAULT '',
		ocr_bbox TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL DEFAULT (datetime('now'))
	);

	CREATE TABLE IF NOT EXISTS hospital_rules (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		hospital_id INTEGER NOT NULL REFERENCES hospitals(id) ON DELETE CASCADE,
		rule_name TEXT NOT NULL DEFAULT '',
		column_mappings TEXT NOT NULL DEFAULT '{}',
		created_at TEXT NOT NULL DEFAULT (datetime('now')),
		updated_at TEXT NOT NULL DEFAULT (datetime('now'))
	);

	CREATE TABLE IF NOT EXISTS backups (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		filename TEXT NOT NULL,
		description TEXT NOT NULL DEFAULT '',
		file_size INTEGER NOT NULL DEFAULT 0,
		created_at TEXT NOT NULL DEFAULT (datetime('now'))
	);

	CREATE TABLE IF NOT EXISTS audit_logs (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		action TEXT NOT NULL,
		action_label TEXT NOT NULL DEFAULT '',
		entity_type TEXT NOT NULL DEFAULT '',
		entity_id INTEGER NOT NULL DEFAULT 0,
		details TEXT NOT NULL DEFAULT '{}',
		created_at TEXT NOT NULL DEFAULT (datetime('now'))
	);

	CREATE TABLE IF NOT EXISTS ocr_quotas (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		year_month TEXT NOT NULL UNIQUE,
		total_quota INTEGER NOT NULL DEFAULT 200,
		used_count INTEGER NOT NULL DEFAULT 0,
		success_count INTEGER NOT NULL DEFAULT 0,
		fail_count INTEGER NOT NULL DEFAULT 0,
		created_at TEXT NOT NULL DEFAULT (datetime('now')),
		updated_at TEXT NOT NULL DEFAULT (datetime('now'))
	);

	CREATE TABLE IF NOT EXISTS imaging_report_types (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		code TEXT NOT NULL UNIQUE,
		name TEXT NOT NULL,
		name_en TEXT NOT NULL DEFAULT '',
		description TEXT NOT NULL DEFAULT '',
		sort_order INTEGER NOT NULL DEFAULT 0,
		created_at TEXT NOT NULL DEFAULT (datetime('now'))
	);

	CREATE TABLE IF NOT EXISTS imaging_reports (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		subject_id INTEGER NOT NULL REFERENCES subjects(id) ON DELETE CASCADE,
		hospital_id INTEGER REFERENCES hospitals(id) ON DELETE SET NULL,
		report_type TEXT NOT NULL DEFAULT 'OTHER' CHECK(report_type IN ('CT','MRI','XRAY','ULTRASOUND','ECG','OTHER')),
		exam_item_name TEXT NOT NULL DEFAULT '',
		inspect_no TEXT NOT NULL DEFAULT '',
		sample_date TEXT NOT NULL,
		exam_site TEXT NOT NULL DEFAULT '',
		exam_description TEXT NOT NULL DEFAULT '',
		diagnosis_result TEXT NOT NULL DEFAULT '',
		file_path TEXT NOT NULL DEFAULT '',
		file_md5 TEXT NOT NULL DEFAULT '',
		ocr_raw_json TEXT NOT NULL DEFAULT '',
		ocr_status TEXT NOT NULL DEFAULT 'pending' CHECK(ocr_status IN ('pending','processing','review','imported','failed')),
		thumbnail_path TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL DEFAULT (datetime('now')),
		updated_at TEXT NOT NULL DEFAULT (datetime('now'))
	);

	CREATE INDEX IF NOT EXISTS idx_report_items_report_id    ON report_items(report_id);
	CREATE INDEX IF NOT EXISTS idx_report_items_test_item_id ON report_items(test_item_id);
	CREATE INDEX IF NOT EXISTS idx_report_items_flag         ON report_items(flag) WHERE flag != '';
	CREATE INDEX IF NOT EXISTS idx_ref_intervals_test_item   ON reference_intervals(test_item_id);
	CREATE INDEX IF NOT EXISTS idx_lab_reports_subject       ON lab_reports(subject_id);
	CREATE INDEX IF NOT EXISTS idx_lab_reports_status        ON lab_reports(ocr_status);
	CREATE INDEX IF NOT EXISTS idx_lab_reports_sample_date   ON lab_reports(sample_date);
	CREATE INDEX IF NOT EXISTS idx_test_items_standard_name  ON test_items(standard_name);
	CREATE INDEX IF NOT EXISTS idx_aliases_alias_name        ON test_item_aliases(alias_name);
	CREATE INDEX IF NOT EXISTS idx_aliases_hospital          ON test_item_aliases(hospital_id);
	`

	// 建表与补列在单个事务内执行：中途失败整体回滚，不留半成品 schema。
	// 注意：老库已有表的 CHECK 约束/列类型不会被 CREATE TABLE IF NOT EXISTS 同步
	// （SQLite 不支持改 CHECK，需重建表）；新约束只对新库生效，代码层校验兜底。
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin migration tx: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(ddl); err != nil {
		return err
	}

	// Add missing columns via ALTER TABLE (SQLite safe — ignores error if column exists)
	alterStmts := []string{
		`ALTER TABLE report_items ADD COLUMN test_item_name TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE report_items ADD COLUMN ref_interval_text TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE lab_reports ADD COLUMN column_mapping_json TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE lab_reports ADD COLUMN ocr_table_json TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE hospitals ADD COLUMN level TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE report_items ADD COLUMN category TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE audit_logs ADD COLUMN action_label TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE lab_reports ADD COLUMN categories TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE imaging_reports ADD COLUMN mapping_config_json TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE hospital_rules ADD COLUMN rule_type TEXT NOT NULL DEFAULT 'lab_mapping'`,
		`ALTER TABLE audit_logs ADD COLUMN signature TEXT NOT NULL DEFAULT ''`,
	}
	for _, stmt := range alterStmts {
		if _, err := tx.Exec(stmt); err != nil {
			if !strings.Contains(err.Error(), "duplicate column name") {
				return fmt.Errorf("migration failed: %s: %w", stmt, err)
			}
		}
	}
	// test_item_name 是补列，索引必须在补列之后建
	if _, err := tx.Exec(`CREATE INDEX IF NOT EXISTS idx_report_items_name ON report_items(test_item_name)`); err != nil {
		return fmt.Errorf("create idx_report_items_name: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration tx: %w", err)
	}

	// ── 唯一索引容错创建 ────────────────────────────────────────────────────
	// 老库若已有重复数据（重名标准项目、重复 file_md5），唯一索引会创建失败。
	// 此前 md5 唯一索引写在主 DDL 里，失败会让整个服务起不来且无降级路径。
	// 现在与 standard_name 一致：只醒目告警、不阻断启动，请用 `make audit`
	// 或手工合并重复数据后重启，索引会自动补建。
	uniqueIndexes := []struct{ name, stmt, hint string }{
		{"idx_reports_md5",
			`CREATE UNIQUE INDEX IF NOT EXISTS idx_reports_md5 ON lab_reports(file_md5) WHERE file_md5 != ''`,
			"lab_reports 存在重复 file_md5，文件级去重暂未生效，请清理重复报告"},
		{"idx_imaging_reports_md5",
			`CREATE UNIQUE INDEX IF NOT EXISTS idx_imaging_reports_md5 ON imaging_reports(file_md5) WHERE file_md5 != ''`,
			"imaging_reports 存在重复 file_md5，文件级去重暂未生效，请清理重复报告"},
		{"idx_test_items_std_name_uniq",
			`CREATE UNIQUE INDEX IF NOT EXISTS idx_test_items_std_name_uniq ON test_items(standard_name)`,
			"test_items 存在重名标准项目，名称匹配结果不确定，请先合并重名项"},
	}
	for _, ui := range uniqueIndexes {
		if _, err := db.Exec(ui.stmt); err != nil {
			log.Printf("[migrate] ⚠️ 警告：唯一索引 %s 创建失败：%s（%v）", ui.name, ui.hint, err)
		}
	}

	// 重名标准项目醒目提示（即使索引已存在也查一遍，覆盖手工改库等情况）
	var dupNames int
	if err := db.QueryRow(
		`SELECT COUNT(*) FROM (SELECT standard_name FROM test_items GROUP BY standard_name HAVING COUNT(*) > 1)`,
	).Scan(&dupNames); err == nil && dupNames > 0 {
		log.Printf("[migrate] ⚠️ 警告：存在 %d 个重名标准项目，匹配结果不确定，请用 make audit 定位并合并", dupNames)
	}

	return nil
}
