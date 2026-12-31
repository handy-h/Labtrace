package handlers

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"labtrace/internal/database"
	"labtrace/internal/models"
	"labtrace/internal/services"

	"github.com/gin-gonic/gin"
)

// --- Subject CRUD ---

func validateSubject(c *gin.Context, s *models.Subject) bool {
	s.Name = strings.TrimSpace(s.Name)
	if s.Name == "" {
		badRequest(c, "受检者姓名不能为空")
		return false
	}
	if s.Gender != "男" && s.Gender != "女" {
		badRequest(c, "性别必须为男或女")
		return false
	}
	if !isValidDate(s.BirthDate) {
		badRequest(c, "出生日期必须为有效的 YYYY-MM-DD 日期")
		return false
	}
	return true
}

func ListSubjects(c *gin.Context) {
	search := c.Query("search")
	page, pageSize, paginated, ok := parsePagination(c)
	if !ok {
		return
	}

	query := `SELECT s.id, s.name, s.gender, s.birth_date, s.created_at, s.updated_at,
		COUNT(lr.id) as report_count,
		MAX(lr.sample_date) as last_report_date
		FROM subjects s
		LEFT JOIN lab_reports lr ON lr.subject_id = s.id`
	args := []interface{}{}

	if search != "" {
		query += ` WHERE s.name LIKE ? ESCAPE '\'`
		args = append(args, "%"+escapeLike(search)+"%")
	}

	query += ` GROUP BY s.id ORDER BY s.updated_at DESC`

	total, err := listTotal(query, args)
	if err != nil {
		serverError(c, err)
		return
	}
	query, args = applyPagination(c, query, args, page, pageSize, paginated, total)

	rows, err := database.DB.Query(query, args...)
	if err != nil {
		serverError(c, err)
		return
	}
	defer rows.Close()

	subjects := []models.SubjectSummary{}
	for rows.Next() {
		var s models.SubjectSummary
		var lastDate sql.NullString
		if err := rows.Scan(&s.ID, &s.Name, &s.Gender, &s.BirthDate,
			&s.CreatedAt, &s.UpdatedAt, &s.ReportCount, &lastDate); err != nil {
			serverError(c, err)
			return
		}
		if lastDate.Valid {
			s.LastReportDate = lastDate.String
		}
		subjects = append(subjects, s)
	}
	if err := rows.Err(); err != nil {
		serverError(c, err)
		return
	}

	respondList(c, subjects, total, page, pageSize, paginated)
}

func CreateSubject(c *gin.Context) {
	var s models.Subject
	if !bindJSON(c, &s) || !validateSubject(c, &s) {
		return
	}

	result, err := database.DB.Exec(
		`INSERT INTO subjects (name, gender, birth_date) VALUES (?, ?, ?)`,
		s.Name, s.Gender, s.BirthDate,
	)
	if err != nil {
		serverError(c, err)
		return
	}

	id, _ := result.LastInsertId()
	s.ID = id
	services.LogAction("create", "创建受检者", "subject", id, nil)
	c.JSON(http.StatusCreated, models.Success(s))
}

func GetSubject(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var s models.Subject
	err := database.DB.QueryRow(
		`SELECT id, name, gender, birth_date, created_at, updated_at FROM subjects WHERE id = ?`, id,
	).Scan(&s.ID, &s.Name, &s.Gender, &s.BirthDate, &s.CreatedAt, &s.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		notFound(c, "受检者未找到")
		return
	}
	if err != nil {
		serverError(c, err)
		return
	}
	c.JSON(http.StatusOK, models.Success(s))
}

func UpdateSubject(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var s models.Subject
	if !bindJSON(c, &s) || !validateSubject(c, &s) {
		return
	}

	result, err := database.DB.Exec(
		`UPDATE subjects SET name=?, gender=?, birth_date=?, updated_at=datetime('now') WHERE id=?`,
		s.Name, s.Gender, s.BirthDate, id,
	)
	if err != nil {
		serverError(c, err)
		return
	}
	if n, _ := result.RowsAffected(); n == 0 {
		notFound(c, "受检者未找到")
		return
	}
	services.LogAction("update", "更新受检者", "subject", id, nil)
	c.JSON(http.StatusOK, models.Success(nil))
}

// DeleteSubject removes a subject; reports cascade in the database and
// their uploaded files are removed from disk (path-validated).
func DeleteSubject(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}

	files, err := subjectFilePaths(id)
	if err != nil {
		serverError(c, err)
		return
	}

	result, err := database.DB.Exec(`DELETE FROM subjects WHERE id = ?`, id)
	if err != nil {
		serverError(c, err)
		return
	}
	if n, _ := result.RowsAffected(); n == 0 {
		notFound(c, "受检者未找到")
		return
	}
	for _, f := range files {
		removeUploadFile(f)
	}
	services.LogAction("delete", "删除受检者", "subject", id, gin.H{"removed_files": len(files)})
	c.JSON(http.StatusOK, models.Success(nil))
}

// subjectFilePaths collects uploaded file paths of a subject's lab and
// imaging reports (including thumbnails) before a cascading delete.
func subjectFilePaths(subjectID int64) ([]string, error) {
	var files []string
	for _, q := range []string{
		`SELECT file_path FROM lab_reports WHERE subject_id = ?`,
		`SELECT file_path FROM imaging_reports WHERE subject_id = ?`,
		`SELECT thumbnail_path FROM imaging_reports WHERE subject_id = ? AND thumbnail_path != ''`,
	} {
		rows, err := database.DB.Query(q, subjectID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var p string
			if err := rows.Scan(&p); err != nil {
				rows.Close()
				return nil, err
			}
			if p != "" {
				files = append(files, p)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return files, nil
}

// --- Hospital CRUD ---

func validateHospital(c *gin.Context, h *models.Hospital) bool {
	h.Name = strings.TrimSpace(h.Name)
	if h.Name == "" {
		badRequest(c, "医院名称不能为空")
		return false
	}
	switch h.Level {
	case "", "三甲", "三乙", "二甲", "二乙", "一甲", "一乙", "其他":
	default:
		badRequest(c, "医院等级无效")
		return false
	}
	return true
}

func ListHospitals(c *gin.Context) {
	page, pageSize, paginated, ok := parsePagination(c)
	if !ok {
		return
	}
	query := `SELECT id, name, COALESCE(level,''), created_at FROM hospitals ORDER BY name`
	args := []interface{}{}

	total, err := listTotal(query, args)
	if err != nil {
		serverError(c, err)
		return
	}
	query, args = applyPagination(c, query, args, page, pageSize, paginated, total)

	rows, err := database.DB.Query(query, args...)
	if err != nil {
		serverError(c, err)
		return
	}
	defer rows.Close()

	hospitals := []models.Hospital{}
	for rows.Next() {
		var h models.Hospital
		if err := rows.Scan(&h.ID, &h.Name, &h.Level, &h.CreatedAt); err != nil {
			serverError(c, err)
			return
		}
		hospitals = append(hospitals, h)
	}
	if err := rows.Err(); err != nil {
		serverError(c, err)
		return
	}
	respondList(c, hospitals, total, page, pageSize, paginated)
}

func CreateHospital(c *gin.Context) {
	var h models.Hospital
	if !bindJSON(c, &h) || !validateHospital(c, &h) {
		return
	}
	result, err := database.DB.Exec(`INSERT INTO hospitals (name, level) VALUES (?, ?)`, h.Name, h.Level)
	if err != nil {
		serverError(c, err)
		return
	}
	id, _ := result.LastInsertId()
	h.ID = id
	services.LogAction("create", "创建医院", "hospital", id, nil)
	c.JSON(http.StatusCreated, models.Success(h))
}

func UpdateHospital(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var h models.Hospital
	if !bindJSON(c, &h) || !validateHospital(c, &h) {
		return
	}
	result, err := database.DB.Exec(`UPDATE hospitals SET name=?, level=? WHERE id=?`, h.Name, h.Level, id)
	if err != nil {
		serverError(c, err)
		return
	}
	if n, _ := result.RowsAffected(); n == 0 {
		notFound(c, "医院未找到")
		return
	}
	services.LogAction("update", "更新医院", "hospital", id, nil)
	c.JSON(http.StatusOK, models.Success(nil))
}

// DeleteHospital removes a hospital. Its rules cascade in the database;
// reports keep existing with hospital_id set to NULL, so no files go away.
func DeleteHospital(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	result, err := database.DB.Exec(`DELETE FROM hospitals WHERE id=?`, id)
	if err != nil {
		serverError(c, err)
		return
	}
	if n, _ := result.RowsAffected(); n == 0 {
		notFound(c, "医院未找到")
		return
	}
	services.LogAction("delete", "删除医院", "hospital", id, nil)
	c.JSON(http.StatusOK, models.Success(nil))
}
