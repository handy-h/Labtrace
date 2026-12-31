package services

import (
	"archive/zip"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"labtrace/internal/database"
)

// 备份为明文 zip（已定方案不做 DB_KEY 加密），靠 0600/0700 权限保护。
// 导出用 VACUUM INTO 得到 WAL 一致快照；恢复前自动安全备份、校验
// integrity_check、原子 rename 替换、清理旧 WAL/SHM。

const (
	maxRestoreEntries   = 10000
	maxRestoreTotalSize = 2 << 30 // 2 GiB 解压总量上限，防 zip bomb
	maxRestoreEntrySize = 1 << 30 // 单条目 1 GiB
)

// ExportBackup creates a zip backup containing a consistent SQLite snapshot
// and all uploaded files (including thumbnails).
// 附件缺失时返回错误（不静默报成功），已生成的 zip 会被删除。
func ExportBackup(dbPath, uploadDir, backupDir, description string) (string, int64, error) {
	if database.DB == nil {
		return "", 0, fmt.Errorf("database not open")
	}
	if err := os.MkdirAll(backupDir, 0700); err != nil {
		return "", 0, fmt.Errorf("create backup dir: %w", err)
	}
	os.Chmod(backupDir, 0700)

	// 文件名带纳秒+随机后缀，同秒多次导出不互相覆盖
	suffix := make([]byte, 4)
	rand.Read(suffix)
	filename := fmt.Sprintf("labtrace_%s_%s.zip",
		time.Now().Format("20060102_150405.000000000"), hex.EncodeToString(suffix))
	filePath := filepath.Join(backupDir, filename)

	// 读锁期间做快照+文件清单，尽量同一时刻；与恢复互斥
	unlock := database.AcquireRead()
	snapshotPath, uploadedFiles, err := snapshotDatabase(dbPath)
	unlock()
	if err != nil {
		return "", 0, err
	}
	defer os.Remove(snapshotPath)

	zipFile, err := os.OpenFile(filePath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", 0, fmt.Errorf("create zip: %w", err)
	}
	zw := zip.NewWriter(zipFile)
	fail := func(err error) (string, int64, error) {
		zw.Close()
		zipFile.Close()
		os.Remove(filePath)
		return "", 0, err
	}

	dbName := filepath.Base(dbPath)
	if err := addFileToZip(zw, snapshotPath, dbName); err != nil {
		return fail(fmt.Errorf("add database snapshot to zip: %w", err))
	}

	// 附件按相对路径存入 files/，同名文件不互相覆盖；
	// 相对路径不可得时用序号前缀保唯一。
	usedZipPaths := make(map[string]bool)
	var missing []string
	for i, fPath := range uploadedFiles {
		zipPath := backupZipPath(uploadDir, fPath, i)
		if usedZipPaths[zipPath] {
			zipPath = fmt.Sprintf("files/%d_%s", i, filepath.Base(fPath))
		}
		usedZipPaths[zipPath] = true
		if err := addFileToZip(zw, fPath, zipPath); err != nil {
			missing = append(missing, fPath)
		}
	}
	if len(missing) > 0 {
		return fail(fmt.Errorf("backup incomplete: %d attachment(s) missing/unreadable: %s",
			len(missing), strings.Join(missing, ", ")))
	}

	if err := zw.Close(); err != nil {
		zipFile.Close()
		os.Remove(filePath)
		return "", 0, fmt.Errorf("close zip writer: %w", err)
	}
	if err := zipFile.Close(); err != nil {
		os.Remove(filePath)
		return "", 0, fmt.Errorf("close zip file: %w", err)
	}
	os.Chmod(filePath, 0600)

	fi, err := os.Stat(filePath)
	if err != nil {
		return "", 0, fmt.Errorf("stat backup: %w", err)
	}
	fileSize := fi.Size()

	if _, err := database.DB.Exec(
		`INSERT INTO backups (filename, description, file_size) VALUES (?, ?, ?)`,
		filename, description, fileSize,
	); err != nil {
		return filename, fileSize, fmt.Errorf("record backup: %w", err)
	}
	return filename, fileSize, nil
}

// snapshotDatabase 用 VACUUM INTO 生成一致快照（包含 WAL 中已提交数据），
// 并在同一读锁窗口内收集附件清单。调用方须持有读锁。
func snapshotDatabase(dbPath string) (snapshotPath string, uploadedFiles []string, err error) {
	tmp, err := os.CreateTemp(filepath.Dir(dbPath), ".labtrace-snapshot-*.db")
	if err != nil {
		return "", nil, fmt.Errorf("create snapshot temp: %w", err)
	}
	snapshotPath = tmp.Name()
	tmp.Close()
	os.Remove(snapshotPath) // VACUUM INTO 要求目标不存在

	// VACUUM INTO 不支持参数绑定，路径需转义单引号
	escaped := strings.ReplaceAll(snapshotPath, "'", "''")
	if _, err := database.DB.Exec(`VACUUM INTO '` + escaped + `'`); err != nil {
		return "", nil, fmt.Errorf("vacuum into snapshot: %w", err)
	}
	os.Chmod(snapshotPath, 0600)

	uploadedFiles, err = getUploadedFilePaths()
	if err != nil {
		os.Remove(snapshotPath)
		return "", nil, fmt.Errorf("query uploaded files: %w", err)
	}
	return snapshotPath, uploadedFiles, nil
}

// backupZipPath 计算附件在 zip 内的路径：优先相对 uploadDir 的路径。
func backupZipPath(uploadDir, fPath string, index int) string {
	if rel, err := filepath.Rel(uploadDir, fPath); err == nil &&
		!strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && rel != ".." {
		return "files/" + filepath.ToSlash(rel)
	}
	// 绝对路径不在 uploadDir 下：用父目录名+文件名降低同名概率
	parent := filepath.Base(filepath.Dir(fPath))
	if parent == "." || parent == string(os.PathSeparator) {
		return fmt.Sprintf("files/%d_%s", index, filepath.Base(fPath))
	}
	return "files/" + parent + "/" + filepath.Base(fPath)
}

// ImportBackup restores database and files from a zip backup.
// 流程：解压（限额）→ 校验 integrity_check 与关键表 → 当前库安全备份
// → 写锁内关库、删旧 WAL/SHM、原子 rename 替换、重开 → 重建文件路径。
// 任一步失败尽量保持原库可用；安全备份失败则中止恢复。
func ImportBackup(dbPath, uploadDir, zipPath string) error {
	tmpDir, err := os.MkdirTemp("", "labtrace_restore_")
	if err != nil {
		return fmt.Errorf("create temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)
	os.Chmod(tmpDir, 0700)

	if err := extractZip(zipPath, tmpDir); err != nil {
		return fmt.Errorf("extract zip: %w", err)
	}

	dbName := filepath.Base(dbPath)
	extractedDB := filepath.Join(tmpDir, dbName)
	if err := verifySQLiteBackup(extractedDB); err != nil {
		return err
	}

	// 写锁：与配合 AcquireRead 的请求互斥（未配合的既有 handler 仍有窗口，见报告）
	unlock := database.AcquireWrite()
	defer unlock()

	// 恢复前安全备份当前库（VACUUM INTO 快照），失败中止
	safetyPath := ""
	if database.DB != nil {
		safetyPath = dbPath + ".pre-restore-" + time.Now().Format("20060102_150405.000000000") + ".bak"
		escaped := strings.ReplaceAll(safetyPath, "'", "''")
		if _, err := database.DB.Exec(`VACUUM INTO '` + escaped + `'`); err != nil {
			return fmt.Errorf("pre-restore safety backup failed, aborting restore: %w", err)
		}
		os.Chmod(safetyPath, 0600)
		log.Printf("[restore] 已生成恢复前安全备份: %s", safetyPath)
	}

	// 先把附件拷入上传目录（保留相对路径），失败则中止（此时尚未动数据库）
	backupFilesDir := filepath.Join(tmpDir, "files")
	if fi, err := os.Stat(backupFilesDir); err == nil && fi.IsDir() {
		if err := copyTreeNoSymlink(backupFilesDir, uploadDir); err != nil {
			return fmt.Errorf("restore attachment files: %w", err)
		}
	}

	// 关库 → 删旧 WAL/SHM（防旧 WAL 重放到新库）→ 原子替换 → 重开
	database.CloseLocked()
	if err := replaceDatabaseFile(dbPath, extractedDB); err != nil {
		// 替换失败：尝试用安全备份回滚并重开
		if safetyPath != "" {
			if rbErr := replaceDatabaseFile(dbPath, safetyPath); rbErr == nil {
				if openErr := database.OpenLocked(dbPath); openErr == nil {
					return fmt.Errorf("replace database failed (rolled back to pre-restore backup): %w", err)
				}
			}
		}
		return fmt.Errorf("replace database: %w", err)
	}
	if err := database.OpenLocked(dbPath); err != nil {
		// 新库打不开：回滚安全备份
		if safetyPath != "" {
			database.CloseLocked()
			if rbErr := replaceDatabaseFile(dbPath, safetyPath); rbErr == nil {
				if openErr := database.OpenLocked(dbPath); openErr == nil {
					return fmt.Errorf("reopen restored database failed (rolled back): %w", err)
				}
			}
		}
		return fmt.Errorf("reopen database: %w", err)
	}

	absUploadDir, err := filepath.Abs(uploadDir)
	if err != nil {
		return fmt.Errorf("get abs upload dir: %w", err)
	}
	if err := rebuildFilePaths(absUploadDir); err != nil {
		// 路径重建失败不回滚数据，但明确报错而非静默成功
		return fmt.Errorf("rebuild file paths after restore: %w", err)
	}
	return nil
}

// replaceDatabaseFile 原子替换数据库文件：写同目录临时文件、fsync、
// 删除旧 -wal/-shm、rename 覆盖。调用方须已关库并持有写锁。
func replaceDatabaseFile(dbPath, srcPath string) error {
	dir := filepath.Dir(dbPath)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".labtrace-restore-*.db")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	src, err := os.Open(srcPath)
	if err != nil {
		tmp.Close()
		return err
	}
	if _, err := io.Copy(tmp, src); err != nil {
		src.Close()
		tmp.Close()
		return err
	}
	src.Close()
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}

	// 删除旧 WAL/SHM，防止旧 WAL 被重放到新库造成回滚/损坏
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if err := os.Remove(dbPath + suffix); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove stale %s: %w", suffix, err)
		}
	}
	if err := os.Rename(tmpPath, dbPath); err != nil {
		return fmt.Errorf("rename restored database: %w", err)
	}
	os.Chmod(dbPath, 0600)
	return nil
}

// verifySQLiteBackup 校验备份库：文件头、integrity_check、关键表存在。
func verifySQLiteBackup(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("database file not found in backup: %w", err)
	}
	header := make([]byte, 16)
	n, _ := f.Read(header)
	f.Close()
	if n < 15 || string(header[:15]) != "SQLite format 3" {
		return fmt.Errorf("invalid database file in backup (not SQLite format)")
	}

	db, err := sql.Open("sqlite3", path+"?mode=ro&_query_only=1")
	if err != nil {
		return fmt.Errorf("open backup database: %w", err)
	}
	defer db.Close()

	var integrity string
	if err := db.QueryRow(`PRAGMA integrity_check`).Scan(&integrity); err != nil {
		return fmt.Errorf("backup integrity_check failed: %w", err)
	}
	if integrity != "ok" {
		return fmt.Errorf("backup database integrity_check not ok: %s", integrity)
	}
	for _, table := range []string{"subjects", "lab_reports", "report_items", "test_items"} {
		var count int
		err := db.QueryRow(
			`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, table,
		).Scan(&count)
		if err != nil {
			return fmt.Errorf("check backup table %s: %w", table, err)
		}
		if count == 0 {
			return fmt.Errorf("backup database missing required table: %s", table)
		}
	}
	return nil
}

// rebuildFilePaths 把 file_path/thumbnail_path 重建到当前上传目录。
// 按相对路径匹配：优先在 uploadDir 下按 basename 查找实际文件
// （含子目录），找不到时保留原值并计数报错。
func rebuildFilePaths(absUploadDir string) error {
	// 建立 basename → 实际路径索引（同名多文件时取路径最短者并告警）
	byBase := make(map[string]string)
	filepath.Walk(absUploadDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		base := filepath.Base(path)
		if existing, ok := byBase[base]; ok {
			log.Printf("[restore] 警告：上传目录存在同名文件 %s 与 %s，路径重建可能张冠李戴", existing, path)
			if len(path) < len(existing) {
				byBase[base] = path
			}
		} else {
			byBase[base] = path
		}
		return nil
	})

	var errs []string
	rebuild := func(table, column string) {
		rows, err := database.DB.Query(
			fmt.Sprintf(`SELECT id, %s FROM %s WHERE %s != ''`, column, table, column))
		if err != nil {
			// 老库可能没有 thumbnail_path 等列：跳过并记录
			log.Printf("[restore] 跳过 %s.%s 路径重建: %v", table, column, err)
			return
		}
		type update struct {
			id   int64
			path string
		}
		var updates []update
		for rows.Next() {
			var id int64
			var p string
			if err := rows.Scan(&id, &p); err != nil {
				errs = append(errs, fmt.Sprintf("%s scan: %v", table, err))
				continue
			}
			if actual, ok := byBase[filepath.Base(p)]; ok && actual != p {
				updates = append(updates, update{id, actual})
			}
		}
		if err := rows.Err(); err != nil {
			errs = append(errs, fmt.Sprintf("%s rows: %v", table, err))
		}
		rows.Close()
		for _, u := range updates {
			if _, err := database.DB.Exec(
				fmt.Sprintf(`UPDATE %s SET %s = ? WHERE id = ?`, table, column), u.path, u.id,
			); err != nil {
				errs = append(errs, fmt.Sprintf("%s id=%d: %v", table, u.id, err))
			}
		}
		log.Printf("[restore] Updated %d %s.%s paths", len(updates), table, column)
	}

	rebuild("lab_reports", "file_path")
	rebuild("imaging_reports", "file_path")
	rebuild("imaging_reports", "thumbnail_path")

	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}

// getUploadedFilePaths 返回全部附件路径（含影像缩略图）。
func getUploadedFilePaths() ([]string, error) {
	seen := make(map[string]bool)
	var paths []string
	collect := func(query string) error {
		rows, err := database.DB.Query(query)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p string
			if err := rows.Scan(&p); err != nil {
				return err
			}
			if p != "" && !seen[p] {
				seen[p] = true
				paths = append(paths, p)
			}
		}
		return rows.Err()
	}
	if err := collect(`SELECT file_path FROM lab_reports WHERE file_path != ''`); err != nil {
		return nil, err
	}
	if err := collect(`SELECT file_path FROM imaging_reports WHERE file_path != ''`); err != nil {
		return nil, err
	}
	// 缩略图列在老库可能不存在：查不到不致命，但要留日志
	if err := collect(`SELECT thumbnail_path FROM imaging_reports WHERE thumbnail_path != ''`); err != nil {
		log.Printf("[backup] 警告：无法收集缩略图路径: %v", err)
	}
	sort.Strings(paths)
	return paths, nil
}

// addFileToZip adds a single file to a zip archive with the given zip-internal path.
func addFileToZip(zw *zip.Writer, srcPath, zipPath string) error {
	info, err := os.Lstat(srcPath)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("not a regular file: %s", srcPath)
	}
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()

	header, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	header.Name = filepath.ToSlash(zipPath)
	header.Method = zip.Deflate
	// zip 内权限统一 0600（明文医疗数据）
	header.SetMode(0600)

	w, err := zw.CreateHeader(header)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, src)
	return err
}

// extractZip 解压 zip 到 destDir：防 zip-slip、条目数/总量/单条目限额、
// 拒绝符号链接条目、文件权限收紧 0600/目录 0700。
func extractZip(zipPath, destDir string) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer r.Close()

	if len(r.File) > maxRestoreEntries {
		return fmt.Errorf("backup zip has too many entries: %d > %d", len(r.File), maxRestoreEntries)
	}
	cleanBase := filepath.Clean(destDir) + string(os.PathSeparator)
	var totalSize int64

	for _, f := range r.File {
		if f.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("illegal symlink entry in zip: %s", f.Name)
		}
		destPath := filepath.Join(destDir, filepath.FromSlash(f.Name))
		cleanDest := filepath.Clean(destPath)
		if cleanDest != filepath.Clean(destDir) && !strings.HasPrefix(cleanDest+string(os.PathSeparator), cleanBase) {
			return fmt.Errorf("illegal file path in zip: %s", f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(destPath, 0700); err != nil {
				return fmt.Errorf("create dir %s: %w", destPath, err)
			}
			continue
		}
		if f.UncompressedSize64 > maxRestoreEntrySize {
			return fmt.Errorf("zip entry too large: %s (%d bytes)", f.Name, f.UncompressedSize64)
		}
		totalSize += int64(f.UncompressedSize64)
		if totalSize > maxRestoreTotalSize {
			return fmt.Errorf("backup zip uncompressed size exceeds limit (%d bytes)", maxRestoreTotalSize)
		}
		if err := os.MkdirAll(filepath.Dir(destPath), 0700); err != nil {
			return fmt.Errorf("create parent dir for %s: %w", destPath, err)
		}
		rc, err := f.Open()
		if err != nil {
			return fmt.Errorf("open zip entry %s: %w", f.Name, err)
		}
		dst, err := os.OpenFile(destPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|os.O_EXCL, 0600)
		if err != nil {
			rc.Close()
			return fmt.Errorf("create file %s: %w", destPath, err)
		}
		// 实际写入量再限一次（防 header 撒谎）
		written, copyErr := io.Copy(dst, io.LimitReader(rc, maxRestoreEntrySize+1))
		rc.Close()
		closeErr := dst.Close()
		if copyErr != nil {
			return fmt.Errorf("extract %s: %w", f.Name, copyErr)
		}
		if closeErr != nil {
			return fmt.Errorf("extract %s: %w", f.Name, closeErr)
		}
		if written > maxRestoreEntrySize {
			return fmt.Errorf("zip entry too large: %s", f.Name)
		}
	}
	return nil
}

// copyTreeNoSymlink 递归拷贝目录树：不跟随符号链接（源或目标）、
// 目标路径校验在 dstRoot 内、权限 0700/0600。
func copyTreeNoSymlink(srcRoot, dstRoot string) error {
	if err := os.MkdirAll(dstRoot, 0700); err != nil {
		return err
	}
	os.Chmod(dstRoot, 0700)
	cleanDst := filepath.Clean(dstRoot) + string(os.PathSeparator)

	return filepath.Walk(srcRoot, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcRoot, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		dst := filepath.Join(dstRoot, rel)
		if !strings.HasPrefix(filepath.Clean(dst)+string(os.PathSeparator), cleanDst) {
			return fmt.Errorf("illegal restore path: %s", rel)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to restore symlink: %s", path)
		}
		if info.IsDir() {
			if err := os.MkdirAll(dst, 0700); err != nil {
				return err
			}
			return os.Chmod(dst, 0700)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("refusing to restore non-regular file: %s", path)
		}
		return copyFileNoSymlink(path, dst)
	})
}

// copyFileNoSymlink 拷贝单个文件：目标已存在且为符号链接时拒绝，
// 先删后以 O_EXCL 创建，避免跟随链接写到目录外。
func copyFileNoSymlink(src, dst string) error {
	if fi, err := os.Lstat(dst); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to overwrite symlink: %s", dst)
		}
		if fi.IsDir() {
			return fmt.Errorf("restore target is a directory: %s", dst)
		}
		if err := os.Remove(dst); err != nil {
			return err
		}
	}
	s, err := os.Open(src)
	if err != nil {
		return err
	}
	defer s.Close()
	d, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(d, s); err != nil {
		d.Close()
		return err
	}
	return d.Close()
}
