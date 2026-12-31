package services

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"

	"labtrace/internal/database"
)

type auditEntry struct {
	action      string
	actionLabel string
	entityType  string
	entityID    int64
	details     string
}

var (
	auditMu       sync.Mutex
	auditChan     chan auditEntry
	auditDone     chan struct{}
	auditWorkerWG sync.WaitGroup
	auditRunning  bool
	auditStopped  bool
	// auditWriteMu 串行化所有审计写入（worker 与同步回退），
	// 保证链式签名 prev 指针不竞态。
	auditWriteMu  sync.Mutex
	weakKeyWarned bool
)

// getAuditHMACKey returns the HMAC key from AUDIT_HMAC_KEY, nil if unset.
func getAuditHMACKey() []byte {
	key := os.Getenv("AUDIT_HMAC_KEY")
	if key == "" {
		return nil
	}
	if len(key) < 16 {
		auditMu.Lock()
		if !weakKeyWarned {
			weakKeyWarned = true
			log.Printf("[audit] 警告：AUDIT_HMAC_KEY 长度 %d < 16 字节，签名强度不足，建议 openssl rand -hex 32", len(key))
		}
		auditMu.Unlock()
	}
	return []byte(key)
}

// auditPayloadV2 是链式签名载荷：含行 id、创建时间与上一行签名，
// JSON 编码避免字段拼接歧义。删行会使下一行 prev 不匹配、清签名会被检出。
type auditPayloadV2 struct {
	ID          int64  `json:"id"`
	CreatedAt   string `json:"created_at"`
	Action      string `json:"action"`
	ActionLabel string `json:"action_label"`
	EntityType  string `json:"entity_type"`
	EntityID    int64  `json:"entity_id"`
	Details     string `json:"details"`
	Prev        string `json:"prev"`
}

func signAuditV2(p auditPayloadV2, key []byte) string {
	if key == nil {
		return ""
	}
	data, _ := json.Marshal(p)
	mac := hmac.New(sha256.New, key)
	mac.Write(data)
	return "v2:" + hex.EncodeToString(mac.Sum(nil))
}

// signAuditPayloadLegacy 旧版签名（无 id/时间/链），仅供校验历史行。
func signAuditPayloadLegacy(entry auditEntry, key []byte) string {
	if key == nil {
		return ""
	}
	mac := hmac.New(sha256.New, key)
	payload := fmt.Sprintf("%s|%s|%s|%d|%s", entry.action, entry.actionLabel, entry.entityType, entry.entityID, entry.details)
	mac.Write([]byte(payload))
	return hex.EncodeToString(mac.Sum(nil))
}

// insertAuditEntry 同步写入一条审计日志并计算链式签名。
func insertAuditEntry(entry auditEntry) error {
	if database.DB == nil {
		return fmt.Errorf("database not open")
	}
	auditWriteMu.Lock()
	defer auditWriteMu.Unlock()

	res, err := database.DB.Exec(
		`INSERT INTO audit_logs (action, action_label, entity_type, entity_id, details, signature) VALUES (?, ?, ?, ?, ?, '')`,
		entry.action, entry.actionLabel, entry.entityType, entry.entityID, entry.details,
	)
	if err != nil {
		return err
	}
	key := getAuditHMACKey()
	if key == nil {
		return nil // 未配置密钥：不签名（VerifyAuditIntegrity 会报错提示）
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}
	var createdAt, prevSig string
	err = database.DB.QueryRow(`SELECT created_at FROM audit_logs WHERE id = ?`, id).Scan(&createdAt)
	if err != nil {
		return err
	}
	err = database.DB.QueryRow(
		`SELECT signature FROM audit_logs WHERE id < ? ORDER BY id DESC LIMIT 1`, id,
	).Scan(&prevSig)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	sig := signAuditV2(auditPayloadV2{
		ID: id, CreatedAt: createdAt,
		Action: entry.action, ActionLabel: entry.actionLabel,
		EntityType: entry.entityType, EntityID: entry.entityID,
		Details: entry.details, Prev: prevSig,
	}, key)
	_, err = database.DB.Exec(`UPDATE audit_logs SET signature = ? WHERE id = ?`, sig, id)
	return err
}

// InitAuditWorker 启动后台审计日志写入 goroutine，应在数据库初始化后调用。
// 重复调用安全（已在运行则直接返回）；Stop 后可再次 Init。
func InitAuditWorker() {
	auditMu.Lock()
	defer auditMu.Unlock()
	if auditRunning {
		return
	}
	auditChan = make(chan auditEntry, 100)
	auditDone = make(chan struct{})
	auditRunning = true
	auditStopped = false
	ch := auditChan
	done := auditDone
	auditWorkerWG.Add(1)
	go func() {
		defer auditWorkerWG.Done()
		for {
			select {
			case entry := <-ch:
				if err := insertAuditEntry(entry); err != nil {
					log.Printf("[audit] 写入审计日志失败: %v", err)
				}
			case <-done:
				// 排空缓冲区剩余日志后再退出
				for {
					select {
					case entry := <-ch:
						if err := insertAuditEntry(entry); err != nil {
							log.Printf("[audit] 退出前写入审计日志失败: %v", err)
						}
					default:
						return
					}
				}
			}
		}
	}()
}

// StopAuditWorker 通知审计 worker 退出，并阻塞等待其把缓冲区内的
// 剩余日志全部写入 DB 后才返回。重复调用安全（不 panic）。
// 应在 HTTP server 关闭、后台 OCR goroutine 完成之后、关数据库之前调用。
func StopAuditWorker() {
	auditMu.Lock()
	if !auditRunning {
		auditStopped = true
		auditMu.Unlock()
		return
	}
	auditRunning = false
	auditStopped = true
	done := auditDone
	auditMu.Unlock()

	close(done)
	auditWorkerWG.Wait()
}

// LogAction records an action in the audit log.
// worker 运行时异步入队（满则同步回退）；worker 未启动或已关停时
// 同步写入，绝不静默丢弃。
func LogAction(action, actionLabel, entityType string, entityID int64, details interface{}) {
	detailsJSON := "{}"
	if d, err := json.Marshal(details); err == nil {
		detailsJSON = string(d)
	} else {
		log.Printf("[audit] details 序列化失败 action=%s: %v", action, err)
	}
	entry := auditEntry{action, actionLabel, entityType, entityID, detailsJSON}

	auditMu.Lock()
	running := auditRunning
	ch := auditChan
	auditMu.Unlock()

	if running && ch != nil {
		select {
		case ch <- entry:
			return
		default:
			// 队列满：同步回退
		}
	}
	if err := insertAuditEntry(entry); err != nil {
		log.Printf("[audit] 同步写入审计日志失败 action=%s: %v", action, err)
	}
}

// VerifyAuditIntegrity 校验全部审计日志签名链。
//   - v2 行：校验 HMAC 与 prev 链，删行/改行/清签名均可检出；
//   - 旧版签名行：按旧载荷校验（删行不可检出，历史局限）；
//   - 空签名行：出现在首个 v2 行之后视为被篡改（清签名），之前视为
//     未签名历史行跳过（不计入 verifiedCount）。
//
// verifiedCount 只统计校验通过的行；扫描/查询错误直接返回 error。
func VerifyAuditIntegrity() (tamperedIDs []int64, verifiedCount int, err error) {
	key := getAuditHMACKey()
	if key == nil {
		return nil, 0, fmt.Errorf("AUDIT_HMAC_KEY not configured")
	}
	if database.DB == nil {
		return nil, 0, fmt.Errorf("database not open")
	}
	rows, err := database.DB.Query(
		`SELECT id, created_at, action, action_label, entity_type, entity_id, details, signature
		 FROM audit_logs ORDER BY id`)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	prevSig := ""
	seenV2 := false
	for rows.Next() {
		var id, entityID int64
		var createdAt, action, actionLabel, entityType, details, signature string
		if err := rows.Scan(&id, &createdAt, &action, &actionLabel, &entityType, &entityID, &details, &signature); err != nil {
			return nil, 0, err
		}
		switch {
		case strings.HasPrefix(signature, "v2:"):
			seenV2 = true
			expected := signAuditV2(auditPayloadV2{
				ID: id, CreatedAt: createdAt, Action: action, ActionLabel: actionLabel,
				EntityType: entityType, EntityID: entityID, Details: details, Prev: prevSig,
			}, key)
			if hmac.Equal([]byte(signature), []byte(expected)) {
				verifiedCount++
			} else {
				tamperedIDs = append(tamperedIDs, id)
			}
		case signature != "":
			// 旧版签名
			expected := signAuditPayloadLegacy(auditEntry{action, actionLabel, entityType, entityID, details}, key)
			if hmac.Equal([]byte(signature), []byte(expected)) {
				verifiedCount++
			} else {
				tamperedIDs = append(tamperedIDs, id)
			}
		default:
			// 空签名
			if seenV2 {
				tamperedIDs = append(tamperedIDs, id)
			}
			// 首个 v2 行之前的空签名为历史未签名行，跳过不计
		}
		prevSig = signature
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return tamperedIDs, verifiedCount, nil
}
