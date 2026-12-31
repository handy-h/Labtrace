package handlers

import (
	"strconv"
	"strings"

	"labtrace/internal/database"
	"labtrace/internal/models"

	"github.com/gin-gonic/gin"
)

// ListAuditLogs returns audit log entries with optional filtering.
// Joins lab_reports to provide sample_date. Supports page/page_size;
// without them it returns the most recent 200 entries (legacy shape).
func ListAuditLogs(c *gin.Context) {
	action := c.Query("action")
	entityType := c.Query("entity_type")
	page, pageSize, paginated, ok := parsePagination(c)
	if !ok {
		return
	}

	query := `
		SELECT a.id, a.action, COALESCE(a.action_label,''), a.entity_type, a.entity_id, COALESCE(a.details,''), a.created_at,
		       COALESCE(r.sample_date,'')
		FROM audit_logs a
		LEFT JOIN lab_reports r ON a.entity_type = 'lab_report' AND a.entity_id = r.id`
	args := []interface{}{}
	conditions := []string{}

	if action != "" {
		conditions = append(conditions, "a.action = ?")
		args = append(args, action)
	}
	if entityType != "" {
		conditions = append(conditions, "a.entity_type = ?")
		args = append(args, entityType)
	}

	if len(conditions) > 0 {
		query += " WHERE " + strings.Join(conditions, " AND ")
	}
	query += ` ORDER BY a.created_at DESC, a.id DESC`

	total, err := listTotal(query, args)
	if err != nil {
		serverError(c, err)
		return
	}
	if paginated {
		query, args = applyPagination(c, query, args, page, pageSize, true, total)
	} else {
		c.Header("X-Total-Count", strconv.FormatInt(total, 10))
		query += ` LIMIT 200`
	}

	rows, err := database.DB.Query(query, args...)
	if err != nil {
		serverError(c, err)
		return
	}
	defer rows.Close()

	logs := []models.AuditLog{}
	for rows.Next() {
		var l models.AuditLog
		if err := rows.Scan(&l.ID, &l.Action, &l.ActionLabel, &l.EntityType, &l.EntityID, &l.Details, &l.CreatedAt,
			&l.SampleDate); err != nil {
			serverError(c, err)
			return
		}
		logs = append(logs, l)
	}
	if err := rows.Err(); err != nil {
		serverError(c, err)
		return
	}
	respondList(c, logs, total, page, pageSize, paginated)
}
