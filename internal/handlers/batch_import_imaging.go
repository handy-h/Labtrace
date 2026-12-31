package handlers

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"

	"labtrace/internal/appconst"
	"labtrace/internal/config"
	"labtrace/internal/database"
	"labtrace/internal/models"
	"labtrace/internal/services"

	"github.com/gin-gonic/gin"
)

type ImagingBatchMappingConfig struct {
	SubjectID       int64  `json:"subject_id"`
	HospitalID      *int64 `json:"hospital_id"`
	ReportType      string `json:"report_type"`
	SampleDate      string `json:"sample_date"`
	ExamItemName    string `json:"exam_item_name"`
	ExamSite        string `json:"exam_site"`
	ExamDescription string `json:"exam_description"`
	DiagnosisResult string `json:"diagnosis_result"`
	InspectNo       string `json:"inspect_no"`
}

type ImagingBatchUploadResponse struct {
	FileName string                 `json:"file_name"`
	Data     map[string]interface{} `json:"data"`
}

func UploadBatchImagingFiles(c *gin.Context) {
	form, err := c.MultipartForm()
	if err != nil {
		badRequest(c, "解析表单失败")
		return
	}
	defer cleanupMultipart(c)

	jsonFiles := form.File["json_files"]
	reportFiles := append(form.File["pdf_files"], form.File["image_files"]...)

	if len(jsonFiles) == 0 {
		badRequest(c, "请上传JSON文件")
		return
	}
	if len(reportFiles) == 0 {
		badRequest(c, "请上传报告文件（PDF或图片）")
		return
	}

	pairs, names, uploadErrors := pairBatchFiles(jsonFiles, reportFiles)
	results := []ImagingBatchUploadResponse{}

	for _, baseName := range names {
		pair := pairs[baseName]
		if pair.jsonFile == nil {
			uploadErrors = append(uploadErrors, fmt.Sprintf("文件 %s 缺少对应的JSON文件", baseName))
			continue
		}
		if pair.imageFile == nil {
			uploadErrors = append(uploadErrors, fmt.Sprintf("文件 %s 缺少对应的报告文件（PDF或图片）", baseName))
			continue
		}
		if pair.imageFile.Size <= 0 || pair.imageFile.Size > appconst.MaxUploadSize {
			uploadErrors = append(uploadErrors, fmt.Sprintf("文件 %s 报告文件大小无效或超过上限", baseName))
			continue
		}
		if err := validateUploadFileType(pair.imageFile.Filename, pair.imageFile.Header.Get("Content-Type")); err != nil {
			uploadErrors = append(uploadErrors, fmt.Sprintf("文件 %s 类型不支持，仅支持 PDF、PNG、JPG、JPEG", baseName))
			continue
		}

		jsonData, err := readBatchJSON(pair.jsonFile)
		if err != nil {
			uploadErrors = append(uploadErrors, fmt.Sprintf("解析 %s.json 失败", baseName))
			continue
		}

		results = append(results, ImagingBatchUploadResponse{
			FileName: baseName,
			Data:     jsonData,
		})
	}

	c.JSON(http.StatusOK, models.Success(gin.H{
		"results": results,
		"errors":  uploadErrors,
	}))
}

// ImportResult summarizes the outcome of a batch import operation.
type ImportResult struct {
	SuccessCount int      `json:"success_count"`
	FailCount    int      `json:"fail_count"`
	Errors       []string `json:"errors"`
	ReportIDs    []int64  `json:"report_ids"`
}

func ConfirmBatchImagingImport(c *gin.Context) {
	var req struct {
		SubjectID  int64                     `json:"subject_id"`
		HospitalID *int64                    `json:"hospital_id"`
		ReportType string                    `json:"report_type"`
		Mappings   ImagingBatchMappingConfig `json:"mappings"`
		Reports    []struct {
			FileName   string                 `json:"file_name"`
			Data       map[string]interface{} `json:"data"`
			PDFData    string                 `json:"pdf_data"`
			SampleDate string                 `json:"sample_date"`
		} `json:"reports"`
	}

	if !bindJSONUseNumber(c, &req, appconst.MaxBatchJSONSize) {
		return
	}
	if req.SubjectID <= 0 {
		badRequest(c, "请选择受检者")
		return
	}
	if req.ReportType == "" {
		req.ReportType = "OTHER"
	}
	if !imagingReportTypes[req.ReportType] {
		badRequest(c, "report_type 无效")
		return
	}
	if len(req.Reports) == 0 {
		badRequest(c, "没有可导入的报告")
		return
	}
	if exists, err := subjectExists(req.SubjectID); err != nil {
		serverError(c, err)
		return
	} else if !exists {
		badRequest(c, "指定的受检者不存在")
		return
	}
	if req.HospitalID != nil && *req.HospitalID > 0 {
		if exists, err := hospitalExists(*req.HospitalID); err != nil {
			serverError(c, err)
			return
		} else if !exists {
			badRequest(c, "指定的医院不存在")
			return
		}
	}

	cfg, err := config.Load()
	if err != nil {
		serverError(c, err)
		return
	}

	result := &ImportResult{Errors: []string{}, ReportIDs: []int64{}}
	seenNames := make(map[string]bool)

	for _, report := range req.Reports {
		displayName := filepath.Base(report.FileName)
		if seenNames[displayName] {
			addImportError(result, displayName, "同名文件重复提交，已跳过")
			continue
		}
		seenNames[displayName] = true

		if report.PDFData == "" {
			addImportError(result, displayName, "缺少报告文件数据")
			continue
		}

		// 日期先校验再落盘，畸形日期绝不入库。
		sampleDate := report.SampleDate
		if sampleDate == "" {
			sampleDate = getNestedValue(report.Data, req.Mappings.SampleDate)
		}
		sampleDate = extractDatePart(sampleDate)
		if !isValidDate(sampleDate) {
			addImportError(result, displayName, "采样日期缺失或无效")
			continue
		}

		decodedFile, fileExt, err := decodeFileData(report.PDFData)
		if err != nil {
			addImportError(result, displayName, "文件数据解码失败或类型不支持（仅支持 PDF、PNG、JPG、GIF、BMP、WebP）")
			continue
		}
		if len(decodedFile) == 0 || int64(len(decodedFile)) > appconst.MaxUploadSize {
			addImportError(result, displayName, "报告文件大小无效或超过上限")
			continue
		}

		hash := md5.Sum(decodedFile)
		fileMD5 := hex.EncodeToString(hash[:])

		dup, err := findDuplicateByMD5(imagingReportsTable, fileMD5)
		if err != nil {
			addImportError(result, displayName, "查询重复文件失败")
			continue
		}
		if dup != nil {
			if dup.Status == "failed" {
				if _, err := database.DB.Exec(`DELETE FROM imaging_reports WHERE id = ?`, dup.ID); err != nil {
					addImportError(result, displayName, "清理失败报告记录失败")
					continue
				}
				removeUploadFile(dup.FilePath)
			} else if dup.SubjectID != req.SubjectID {
				addImportError(result, displayName, fmt.Sprintf("文件已在其他受检者名下入库（报告 #%d）", dup.ID))
				continue
			} else {
				addImportError(result, displayName, fmt.Sprintf("文件已存在（报告 #%d）", dup.ID))
				continue
			}
		}

		filePath, err := saveUploadFile(cfg.UploadDir, fileMD5, fileExt, decodedFile)
		if err != nil {
			addImportError(result, displayName, "保存文件失败")
			continue
		}

		var hospID interface{}
		if req.HospitalID != nil && *req.HospitalID > 0 {
			hospID = *req.HospitalID
		}

		examItemName := getNestedValue(report.Data, req.Mappings.ExamItemName)
		examSite := getNestedValue(report.Data, req.Mappings.ExamSite)
		examDescription := getNestedValue(report.Data, req.Mappings.ExamDescription)
		diagnosisResult := getNestedValue(report.Data, req.Mappings.DiagnosisResult)
		inspectNo := getNestedValue(report.Data, req.Mappings.InspectNo)

		res, err := database.DB.Exec(
			`INSERT INTO imaging_reports (subject_id, hospital_id, report_type, exam_item_name, inspect_no, sample_date, exam_site, exam_description, diagnosis_result, file_path, file_md5, ocr_status) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'imported')`,
			req.SubjectID, hospID, req.ReportType, examItemName, inspectNo, sampleDate, examSite, examDescription, diagnosisResult, filePath, fileMD5,
		)
		if err != nil {
			addImportError(result, displayName, "保存报告失败")
			removeUploadFile(filePath)
			continue
		}

		reportID, _ := res.LastInsertId()
		result.SuccessCount++
		result.ReportIDs = append(result.ReportIDs, reportID)

		services.LogAction("batch_import_imaging", "批量导入影像报告", "imaging_report", reportID, nil)
	}

	c.JSON(http.StatusOK, models.Success(result))
}

var reDateOnly = regexp.MustCompile(`(\d{4})[-/.](\d{1,2})[-/.](\d{1,2})`)

// extractDatePart extracts and normalizes a YYYY-MM-DD date from a date or
// datetime string ("2026/1/2 08:00" → "2026-01-02"). It returns "" when no
// date-like substring exists; callers must still validate the calendar date.
func extractDatePart(s string) string {
	m := reDateOnly.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return ""
	}
	month := m[2]
	if len(month) == 1 {
		month = "0" + month
	}
	day := m[3]
	if len(day) == 1 {
		day = "0" + day
	}
	return m[1] + "-" + month + "-" + day
}

// addImportError appends a formatted error to the result's error list and
// increments the failure counter.
func addImportError(result *ImportResult, fileName, msg string) {
	result.FailCount++
	result.Errors = append(result.Errors, fmt.Sprintf("%s: %s", fileName, msg))
}
