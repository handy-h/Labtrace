package database

import (
	"database/sql"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"

	_ "github.com/mattn/go-sqlite3"
)

// DB 是全局数据库连接。handlers 直接使用它；备份恢复期间通过下面的
// 读写锁与恢复互斥——但前提是调用方愿意配合加锁（见 AcquireRead）。
// 未加锁的既有调用在恢复窗口内仍可能撞上已关闭的连接，handlers 侧
// 应逐步在访问 DB 前调用 AcquireRead 并 defer 释放。
var DB *sql.DB

var dbMu sync.RWMutex

// AcquireRead 获取数据库读锁，返回释放函数。普通请求路径应在访问
// database.DB 前调用，以保证备份恢复（写锁）期间不会并发访问。
func AcquireRead() func() {
	dbMu.RLock()
	return dbMu.RUnlock
}

// AcquireWrite 获取数据库写锁（备份导出快照、恢复换库期间使用），
// 返回释放函数。持有写锁期间不得再调用 Open/Close（它们也会取写锁），
// 应改用 OpenLocked/CloseLocked。
func AcquireWrite() func() {
	dbMu.Lock()
	return dbMu.Unlock
}

// Open 打开（或创建）SQLite 数据库并运行迁移。
// 注意：数据库文件与备份均为明文（不做 DB_KEY/AES 加密），
// 靠文件权限 0600/目录 0700 与本机访问控制保护。
func Open(dbPath string) error {
	unlock := AcquireWrite()
	defer unlock()
	return OpenLocked(dbPath)
}

// OpenLocked 与 Open 相同，但假设调用方已持有写锁。
func OpenLocked(dbPath string) error {
	dir := filepath.Dir(dbPath)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}
	// MkdirAll 对已存在目录不改权限；数据目录含明文医疗数据，收紧到 0700。
	if err := os.Chmod(dir, 0700); err != nil {
		log.Printf("[db] 警告：无法收紧数据目录权限 %s: %v", dir, err)
	}

	// _busy_timeout=15000：写锁冲突时最多等 15s，缓解并发上传/批量导入/审计写入互锁。
	// _synchronous=FULL：WAL 下每次提交都 fsync，断电不丢已提交事务；
	// 代价是写入稍慢，本应用写量小，取数据安全优先（原默认 NORMAL 断电可能丢最近事务）。
	dsn := dbPath + "?_journal_mode=WAL&_foreign_keys=on&_busy_timeout=15000&_synchronous=FULL"
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return fmt.Errorf("open db: %w", err)
	}
	db.SetMaxOpenConns(2) // SQLite WAL: 允许并发读+单写
	db.SetMaxIdleConns(2)

	if err := db.Ping(); err != nil {
		db.Close()
		return fmt.Errorf("ping db: %w", err)
	}
	if err := migrate(db); err != nil {
		db.Close()
		return fmt.Errorf("migrate: %w", err)
	}

	DB = db
	chmodDBFiles(dbPath)
	return nil
}

// chmodDBFiles 把数据库主文件及 WAL/SHM 收紧为 0600（明文医疗数据）。
func chmodDBFiles(dbPath string) {
	for _, p := range []string{dbPath, dbPath + "-wal", dbPath + "-shm"} {
		if err := os.Chmod(p, 0600); err != nil && !os.IsNotExist(err) {
			log.Printf("[db] 警告：无法收紧数据库文件权限 %s: %v", p, err)
		}
	}
}

// Close 关闭全局数据库连接。
func Close() {
	unlock := AcquireWrite()
	defer unlock()
	CloseLocked()
}

// CloseLocked 与 Close 相同，但假设调用方已持有写锁。
func CloseLocked() {
	if DB != nil {
		if err := DB.Close(); err != nil {
			log.Printf("close database: %v", err)
		}
		DB = nil
	}
}
