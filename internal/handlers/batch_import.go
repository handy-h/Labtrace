package handlers

import (
	"bytes"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"labtrace/internal/appconst"
	"labtrace/internal/config"
	"labtrace/internal/database"
	"labtrace/internal/models"
	"labtrace/internal/services"

	"github.com/gin-gonic/gin"
)

type BatchMappingConfig struct {
	SubjectID    int64  `json:"subject_id"`
	HospitalID   *int64 `json:"hospital_id"`
	SampleDate   string `json:"sample_date"`
	ItemsPath    string `json:"items_path"`
	ItemName     string `json:"item_name"`
	ItemValue    string `json:"item_value"`
	ItemUnit     string `json:"item_unit"`
	ItemCategory string `json:"item_category"`
	RefRange     string `json:"ref_range"`
	RefMin       string `json:"ref_min"`
	RefMax       string `json:"ref_max"`
}

type BatchUploadResponse struct {
	FileName string                 `json:"file_name"`
	Data     map[string]interface{} `json:"data"`
	Items    []interface{}          `json:"items"`
}

// pairBatchFiles pairs JSON files with report files by basename.
// Duplicate basenames are reported as errors instead of silently
// overwriting each other; iteration order is sorted for determinism.
func pairBatchFiles(jsonFiles, reportFiles []*multipart.FileHeader) (map[string]*batchFilePair, []string, []string) {
	type pair = batchFilePair
	pairs := make(map[string]*pair)
	var errs []string

	for _, f := range jsonFiles {
		baseName := getBaseName(f.Filename)
		if pairs[baseName] == nil {
			pairs[baseName] = &pair{}
		}
		if pairs[baseName].jsonFile != nil {
			errs = append(errs, fmt.Sprintf("文件 %s 存在多个同名 JSON 文件，已跳过重复项", baseName))
			continue
		}
		pairs[baseName].jsonFile = f
	}
	for _, f := range reportFiles {
		baseName := getBaseName(f.Filename)
		if pairs[baseName] == nil {
			pairs[baseName] = &pair{}
		}
		if pairs[baseName].imageFile != nil {
			errs = append(errs, fmt.Sprintf("文件 %s 存在多个同名报告文件，已跳过重复项", baseName))
			continue
		}
		pairs[baseName].imageFile = f
	}

	names := make([]string, 0, len(pairs))
	for name := range pairs {
		names = append(names, name)
	}
	sort.Strings(names)
	return pairs, names, errs
}

type batchFilePair struct {
	jsonFile  *multipart.FileHeader
	imageFile *multipart.FileHeader
}

// readBatchJSON reads and parses one uploaded JSON file with json.Number
// so numeric values keep full precision.
func readBatchJSON(fh *multipart.FileHeader) (map[string]interface{}, error) {
	if fh.Size <= 0 || fh.Size > appconst.MaxJSONSize*5 {
		return nil, fmt.Errorf("JSON 文件大小无效或超过上限")
	}
	f, err := fh.Open()
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := readLimited(f, appconst.MaxJSONSize*5)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var jsonData map[string]interface{}
	if err := dec.Decode(&jsonData); err != nil {
		return nil, err
	}
	return jsonData, nil
}

func UploadBatchFiles(c *gin.Context) {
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
	results := []BatchUploadResponse{}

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

		items, _ := extractItemsFromJSON(jsonData, "") // auto-detect during upload phase
		if items == nil {
			items = []interface{}{}
		}
		results = append(results, BatchUploadResponse{
			FileName: baseName,
			Data:     jsonData,
			Items:    items,
		})
	}

	c.JSON(http.StatusOK, models.Success(gin.H{
		"results": results,
		"errors":  uploadErrors,
	}))
}

// extractItemsFromJSON returns the item array. An explicit itemsPath that
// does not resolve to an array is an error (never a silent fallback to
// auto-detection, which could import the wrong array). Auto-detection is
// deterministic: top-level keys are scanned in sorted order.
func extractItemsFromJSON(data map[string]interface{}, itemsPath string) ([]interface{}, error) {
	if itemsPath != "" {
		raw := getNestedRaw(data, itemsPath)
		arr, ok := raw.([]interface{})
		if !ok {
			return nil, fmt.Errorf("items_path %q 未指向数组", itemsPath)
		}
		return arr, nil
	}
	keys := make([]string, 0, len(data))
	for k := range data {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if arr, ok := data[k].([]interface{}); ok && len(arr) > 0 {
			if _, isObj := arr[0].(map[string]interface{}); isObj {
				return arr, nil
			}
		}
	}
	return []interface{}{}, nil
}

// BatchImportResult summarizes the outcome of a batch import operation.
type BatchImportResult struct {
	SuccessCount int      `json:"success_count"`
	FailCount    int      `json:"fail_count"`
	Errors       []string `json:"errors"`
	ReportIDs    []int64  `json:"report_ids"`
}

func ConfirmBatchImport(c *gin.Context) {
	var req struct {
		SubjectID  int64              `json:"subject_id"`
		HospitalID *int64             `json:"hospital_id"`
		Mappings   BatchMappingConfig `json:"mappings"`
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

	result := &BatchImportResult{Errors: []string{}, ReportIDs: []int64{}}
	itemIdx, err := services.LoadTestItemIndexE()
	if err != nil {
		serverError(c, err)
		return
	}
	seenNames := make(map[string]bool)

	for _, report := range req.Reports {
		// file_name 只用于报错展示与去重判断，取 basename 防路径注入。
		displayName := filepath.Base(report.FileName)
		fail := func(format string, args ...interface{}) {
			result.FailCount++
			result.Errors = append(result.Errors, displayName+": "+fmt.Sprintf(format, args...))
		}

		if seenNames[displayName] {
			fail("同名文件重复提交，已跳过")
			continue
		}
		seenNames[displayName] = true

		if report.PDFData == "" {
			fail("缺少报告文件数据")
			continue
		}
		decodedFile, fileExt, err := decodeFileData(report.PDFData)
		if err != nil {
			fail("文件数据解码失败或类型不支持（仅支持 PDF、PNG、JPG、GIF、BMP、WebP）")
			continue
		}
		if len(decodedFile) == 0 || int64(len(decodedFile)) > appconst.MaxUploadSize {
			fail("报告文件大小无效或超过上限")
			continue
		}

		parsedItems, err := extractItemsFromJSON(report.Data, req.Mappings.ItemsPath)
		if err != nil {
			fail("条目路径配置错误")
			continue
		}

		// 先把条目映射成结构化行，零有效条目不算成功。
		type itemRow struct {
			name, value, unit, category, refText string
		}
		var rows []itemRow
		var sigs []services.ItemSignature
		for _, itemData := range parsedItems {
			itemMap, ok := itemData.(map[string]interface{})
			if !ok {
				continue
			}
			name := strings.TrimSpace(getNestedValue(itemMap, req.Mappings.ItemName))
			value := strings.TrimSpace(getNestedValue(itemMap, req.Mappings.ItemValue))
			if name == "" || value == "" {
				continue
			}
			unit := getNestedValue(itemMap, req.Mappings.ItemUnit)
			category := getNestedValue(itemMap, req.Mappings.ItemCategory)
			if category == "" {
				category = getNestedValue(report.Data, req.Mappings.ItemCategory)
			}
			refText := ""
			if req.Mappings.RefRange != "" {
				refText = getNestedValue(itemMap, req.Mappings.RefRange)
			}
			if refText == "" {
				minVal := getNestedValue(itemMap, req.Mappings.RefMin)
				maxVal := getNestedValue(itemMap, req.Mappings.RefMax)
				switch {
				case minVal != "" && maxVal != "":
					refText = fmt.Sprintf("%s-%s", minVal, maxVal)
				case minVal != "":
					refText = ">=" + minVal
				case maxVal != "":
					refText = "<=" + maxVal
				default:
					for _, key := range []string{"refRange", "ref_range", "reference"} {
						if v := getNestedValue(itemMap, key); v != "" {
							refText = v
							break
						}
					}
				}
			}
			rows = append(rows, itemRow{name, value, unit, category, refText})
			sigs = append(sigs, services.ItemSignature{Name: name, Value: value, Unit: unit})
		}
		if len(rows) == 0 {
			fail("没有可导入的检验条目")
			continue
		}

		sampleDate := report.SampleDate
		if sampleDate == "" {
			sampleDate = getNestedValue(report.Data, req.Mappings.SampleDate)
		}
		sampleDate = extractDatePart(sampleDate)
		if !isValidDate(sampleDate) {
			fail("采样日期缺失或无效")
			continue
		}

		hash := md5.Sum(decodedFile)
		fileMD5 := hex.EncodeToString(hash[:])

		dup, err := findDuplicateByMD5(labReportsTable, fileMD5)
		if err != nil {
			fail("查询重复文件失败")
			continue
		}
		if dup != nil {
			if dup.Status == "failed" {
				if _, err := database.DB.Exec(`DELETE FROM lab_reports WHERE id = ?`, dup.ID); err != nil {
					fail("清理失败报告记录失败")
					continue
				}
				removeUploadFile(dup.FilePath)
			} else if dup.SubjectID != req.SubjectID {
				fail("文件已在其他受检者名下入库（报告 #%d）", dup.ID)
				continue
			} else {
				fail("文件已存在（报告 #%d）", dup.ID)
				continue
			}
		}

		// 内容级去重 fail-closed：查询出错也拒绝导入。
		dupID, dupErr := services.FindIdenticalReport(req.SubjectID, sampleDate, 0, services.ContentSignature(sigs), "imported", "review")
		if dupErr != nil {
			fail("内容去重检查失败，已拒绝导入")
			continue
		}
		if dupID > 0 {
			fail("内容与已入库报告 #%d 完全一致，判定为重复导入，已跳过", dupID)
			continue
		}

		filePath, err := saveUploadFile(cfg.UploadDir, fileMD5, fileExt, decodedFile)
		if err != nil {
			fail("保存文件失败")
			continue
		}

		var hospID interface{}
		if req.HospitalID != nil && *req.HospitalID > 0 {
			hospID = *req.HospitalID
		}

		// 报告行、条目、分类在同一事务内；崩溃不留空报告占 MD5。
		tx, err := database.DB.Begin()
		if err != nil {
			removeUploadFile(filePath)
			fail("开启事务失败")
			continue
		}

		res, err := tx.Exec(
			`INSERT INTO lab_reports (subject_id, hospital_id, sample_date, file_path, file_md5, ocr_status) VALUES (?, ?, ?, ?, ?, 'review')`,
			req.SubjectID, hospID, sampleDate, filePath, fileMD5,
		)
		if err != nil {
			tx.Rollback()
			removeUploadFile(filePath)
			fail("保存报告失败")
			continue
		}
		reportID, _ := res.LastInsertId()

		categorySet := make(map[string]bool)
		type pendingCandidate struct {
			id       int64
			name     string
			category string
		}
		var pending []pendingCandidate
		txFailed := false

		for _, row := range rows {
			var testItemID interface{}
			var testItemIDPtr *int64
			matchID := itemIdx.MatchForHospital(row.name, req.HospitalID)
			if matchID > 0 {
				testItemID = matchID
				testItemIDPtr = &matchID
				if row.category != "" {
					// 只回填空分类，不覆盖全局字典。
					if _, err := tx.Exec(
						`UPDATE test_items SET category = ? WHERE id = ? AND COALESCE(category,'') = ''`,
						row.category, matchID,
					); err != nil {
						txFailed = true
						break
					}
				}
			} else {
				code := strings.ReplaceAll(strings.ToUpper(row.name), " ", "_")
				r, execErr := tx.Exec(
					`INSERT INTO test_items (code, standard_name, category, default_unit, value_type) VALUES (?, ?, ?, ?, 'numeric')`,
					code, row.name, row.category, row.unit,
				)
				if execErr != nil {
					txFailed = true
					break
				}
				newID, err := r.LastInsertId()
				if err != nil {
					txFailed = true
					break
				}
				testItemID = newID
				testItemIDPtr = &newID
				pending = append(pending, pendingCandidate{newID, row.name, row.category})
			}

			normValue, normUnit := computeNormalized(tx, testItemIDPtr, row.value, row.unit)
			if _, err := tx.Exec(
				`INSERT INTO report_items (report_id, test_item_id, test_item_name, original_value, original_unit, normalized_value, normalized_unit, confidence, ref_interval_text, category) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				reportID, testItemID, row.name, row.value, row.unit, normValue, normUnit, 100, row.refText, row.category,
			); err != nil {
				txFailed = true
				break
			}
			if row.category != "" {
				categorySet[row.category] = true
			}
		}

		if txFailed {
			tx.Rollback()
			removeUploadFile(filePath)
			fail("写入检验项目失败")
			continue
		}

		cats := make([]string, 0, len(categorySet))
		for cat := range categorySet {
			cats = append(cats, cat)
		}
		sort.Strings(cats)
		if _, err := tx.Exec(`UPDATE lab_reports SET categories = ? WHERE id = ?`, strings.Join(cats, ","), reportID); err != nil {
			tx.Rollback()
			removeUploadFile(filePath)
			fail("写入报告分类失败")
			continue
		}

		if err := tx.Commit(); err != nil {
			removeUploadFile(filePath)
			fail("提交事务失败")
			continue
		}
		// 索引登记在提交之后，回滚不会留下幻影 test_item_id。
		for _, p := range pending {
			itemIdx.AddCandidate(p.id, p.name, p.category)
		}

		if err := matchRefAndCalcFlag(reportID); err != nil {
			// 报告与条目已落库（review 状态），匹配失败要如实报告，
			// 用户可在审核页重试确认。
			fail("报告已导入但参考区间匹配失败，请在审核页重新确认")
			continue
		}

		result.SuccessCount++
		result.ReportIDs = append(result.ReportIDs, reportID)
		services.LogAction("batch_import_report", "批量导入报告", "lab_report", reportID, nil)
	}

	c.JSON(http.StatusOK, models.Success(result))
}

func getNestedValue(data map[string]interface{}, path string) string {
	if path == "" || data == nil {
		return ""
	}
	raw := getNestedRaw(data, path)
	switch v := raw.(type) {
	case nil:
		return ""
	case string:
		return v
	case json.Number:
		return v.String() // 保精度，不经 float64
	case bool:
		return strconv.FormatBool(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	default:
		// 对象/数组不是标量值，绝不格式化成 map[...] 文本入库。
		return ""
	}
}

func getNestedRaw(data map[string]interface{}, path string) interface{} {
	if path == "" {
		return nil
	}
	parts := strings.Split(path, ".")
	current := interface{}(data)
	for _, part := range parts {
		// 支持数组索引: key[N]
		if idx := strings.Index(part, "["); idx > 0 && strings.HasSuffix(part, "]") {
			key := part[:idx]
			index, err := strconv.Atoi(part[idx+1 : len(part)-1])
			if err != nil {
				return nil
			}
			m, ok := current.(map[string]interface{})
			if !ok {
				return nil
			}
			arr, ok := m[key].([]interface{})
			if !ok || index < 0 || index >= len(arr) {
				return nil
			}
			current = arr[index]
			continue
		}

		m, ok := current.(map[string]interface{})
		if !ok {
			return nil
		}
		v, ok := m[part]
		if !ok {
			return nil
		}
		current = v
	}
	return current
}

func getBaseName(filename string) string {
	name := filepath.Base(filename)
	ext := filepath.Ext(name)
	return strings.TrimSuffix(name, ext)
}

func base64Decode(s string) ([]byte, error) {
	if idx := strings.Index(s, ","); idx != -1 {
		s = s[idx+1:]
	}
	return base64.StdEncoding.DecodeString(s)
}

// decodeFileData decodes a base64 data URL and determines the extension
// from the file's magic bytes — never from the client-declared MIME type.
func decodeFileData(s string) (data []byte, ext string, err error) {
	data, err = base64Decode(s)
	if err != nil {
		return nil, "", err
	}
	ext, ok := detectFileType(data)
	if !ok {
		return nil, "", fmt.Errorf("unsupported file content")
	}
	return data, ext, nil
}
