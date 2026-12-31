package services

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	openapi "github.com/alibabacloud-go/darabonba-openapi/v2/client"
	ocr_api "github.com/alibabacloud-go/ocr-api-20210707/v3/client"
	"github.com/alibabacloud-go/tea/tea"

	"labtrace/internal/config"
)

// OCR 客户端按凭据指纹缓存：凭据变更自动重建，创建失败不永久缓存
// （此前 sync.Once 使首次配置/错误被永久缓存，改凭据必须重启进程）。
var (
	ocrClientMu  sync.Mutex
	ocrClient    *ocr_api.Client
	ocrClientKey string
)

func getOCRClient(cfg *config.Config) (*ocr_api.Client, error) {
	sum := sha256.Sum256([]byte(cfg.AliAccessKeyID + "\x00" + cfg.AliAccessSecret))
	key := hex.EncodeToString(sum[:])

	ocrClientMu.Lock()
	defer ocrClientMu.Unlock()
	if ocrClient != nil && ocrClientKey == key {
		return ocrClient, nil
	}
	client, err := ocr_api.NewClient(&openapi.Config{
		AccessKeyId:     tea.String(cfg.AliAccessKeyID),
		AccessKeySecret: tea.String(cfg.AliAccessSecret),
		RegionId:        tea.String("cn-hangzhou"),
		Endpoint:        tea.String("ocr-api.cn-hangzhou.aliyuncs.com"),
	})
	if err != nil {
		return nil, err // 不缓存错误，下次调用重试
	}
	ocrClient = client
	ocrClientKey = key
	return client, nil
}

// OCRResult represents a single recognized text block from OCR.
// Coordinate semantics:
//   - Left, Top are top-left corner of the block (new format, HasPosition=true).
//   - Legacy data stored CenterX/CenterY in Left/Top (HasPosition=false).
//   - Confidence 0 表示未知（API 未返回），不再捏造 80/85/95。
//   - ColIndex/RowStart 等为 -1 表示非表格块。
type OCRResult struct {
	Text        string  `json:"text"`
	Confidence  float64 `json:"confidence"`
	Left        int     `json:"left"`
	Top         int     `json:"top"`
	Width       int     `json:"width"`
	Height      int     `json:"height"`
	Row         int     `json:"row"`
	PageIndex   int     `json:"page_index"`
	HasPosition bool    `json:"has_position"`
	ColIndex    int     `json:"col_index"`
	RowStart    int     `json:"row_start"`
	RowEnd      int     `json:"row_end"`
	ColStart    int     `json:"col_start"`
	ColEnd      int     `json:"col_end"`
}

func newOCRResult() OCRResult {
	return OCRResult{ColIndex: -1, RowStart: -1, RowEnd: -1, ColStart: -1, ColEnd: -1}
}

// defaultOCRTimeout 单次 OCR 调用超时（含多页 PDF）。
const defaultOCRTimeout = 180 * time.Second

// Recognize calls Aliyun OCR RecognizeAllText API via SDK v3.
func Recognize(fileBytes []byte, cfg *config.Config) ([]OCRResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), defaultOCRTimeout)
	defer cancel()
	return RecognizeWithContext(ctx, fileBytes, cfg)
}

// RecognizeWithContext 带超时/取消的 OCR 调用。SDK 本身不支持 context，
// 超时后底层请求 goroutine 会继续跑完（结果被丢弃），但调用方不再挂死。
func RecognizeWithContext(ctx context.Context, fileBytes []byte, cfg *config.Config) ([]OCRResult, error) {
	if cfg == nil || cfg.AliAccessKeyID == "" || cfg.AliAccessSecret == "" {
		return nil, fmt.Errorf("Aliyun OCR credentials not configured")
	}
	if len(fileBytes) == 0 {
		return nil, fmt.Errorf("empty file")
	}
	client, err := getOCRClient(cfg)
	if err != nil {
		return nil, fmt.Errorf("create OCR client: %w", err)
	}

	request := &ocr_api.RecognizeAllTextRequest{
		Body:             bytes.NewReader(fileBytes),
		Type:             tea.String("Advanced"),
		OutputCoordinate: tea.String("rectangle"),
		OutputOricoord:   tea.Bool(true),
		AdvancedConfig: &ocr_api.RecognizeAllTextRequestAdvancedConfig{
			OutputTable: tea.Bool(true),
			OutputRow:   tea.Bool(true),
		},
	}

	type ocrOutcome struct {
		results []OCRResult
		err     error
	}
	done := make(chan ocrOutcome, 1)
	go func() {
		response, err := client.RecognizeAllText(request)
		if err != nil {
			done <- ocrOutcome{nil, fmt.Errorf("OCR request failed: %w", err)}
			return
		}
		if response == nil || response.Body == nil {
			done <- ocrOutcome{nil, fmt.Errorf("OCR returned empty response")}
			return
		}
		if response.Body.Code != nil && *response.Body.Code != "" {
			msg := ""
			if response.Body.Message != nil {
				msg = *response.Body.Message
			}
			done <- ocrOutcome{nil, fmt.Errorf("OCR error: %s - %s", *response.Body.Code, msg)}
			return
		}
		results, err := parseOCRResponse(response)
		done <- ocrOutcome{results, err}
	}()

	select {
	case <-ctx.Done():
		return nil, fmt.Errorf("OCR request timeout/cancelled: %w", ctx.Err())
	case out := <-done:
		return out.results, out.err
	}
}

// parseOCRResponse extracts OCRResult slice from the SDK response.
func parseOCRResponse(response *ocr_api.RecognizeAllTextResponse) ([]OCRResult, error) {
	if response == nil || response.Body == nil || response.Body.Data == nil {
		return nil, fmt.Errorf("OCR returned no data")
	}
	data := response.Body.Data

	if len(data.SubImages) > 0 {
		var results []OCRResult
		for pageIdx, subImage := range data.SubImages {
			if subImage == nil || subImage.BlockInfo == nil {
				continue
			}
			blocks := subImage.BlockInfo.BlockDetails
			assignRowNumbers(blocks)
			pageStart := len(results)
			for _, bd := range blocks {
				if bd == nil || bd.BlockContent == nil || strings.TrimSpace(*bd.BlockContent) == "" {
					continue
				}
				r := newOCRResult()
				r.Text = strings.TrimSpace(*bd.BlockContent)
				r.PageIndex = pageIdx
				if bd.BlockConfidence != nil {
					r.Confidence = float64(*bd.BlockConfidence)
				} // 缺失保持 0（未知），不捏造
				if bd.BlockRect != nil {
					applyBlockRect(&r, bd.BlockRect)
				}
				if bd.BlockId != nil {
					r.Row = int(*bd.BlockId)
				}
				results = append(results, r)
			}
			// 表格结构：把 CellDetails 的行列索引回填到本页块上
			applyTableCells(subImage, results[pageStart:])
		}
		if len(results) > 0 {
			reassignRowsFromY(results)
			return results, nil
		}
	}

	// Fallback: plain text content, 按行拆分（此前 strings.Fields 会把一行拆成词）
	if data.Content != nil && strings.TrimSpace(*data.Content) != "" {
		var results []OCRResult
		row := 0
		for _, line := range strings.Split(*data.Content, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			r := newOCRResult()
			r.Text = line
			r.Row = row
			row++
			results = append(results, r)
		}
		if len(results) > 0 {
			return results, nil
		}
	}

	return nil, fmt.Errorf("OCR recognized no text")
}

// applyBlockRect 把 BlockRect（中心坐标）转换为左上角坐标，全面 nil 防护。
func applyBlockRect(r *OCRResult, rect *ocr_api.RecognizeAllTextResponseBodyDataSubImagesBlockInfoBlockDetailsBlockRect) {
	cx, cy, w, h := 0, 0, 0, 0
	if rect.CenterX != nil {
		cx = int(*rect.CenterX)
	}
	if rect.CenterY != nil {
		cy = int(*rect.CenterY)
	}
	if rect.Width != nil {
		w = int(*rect.Width)
	}
	if rect.Height != nil {
		h = int(*rect.Height)
	}
	r.Width = w
	r.Height = h
	if w > 0 && h > 0 {
		r.HasPosition = true
		r.Left = cx - w/2
		r.Top = cy - h/2
	} else {
		// 旧数据：无有效尺寸，Left/Top 保持中心语义
		r.Left = cx
		r.Top = cy
	}
}

// applyTableCells 解析 SubImage 的 TableInfo.CellDetails 并回填行列索引。
// SDK 结构体字段经 JSON 通用解析，避免与 SDK 版本字段命名强耦合；
// 按单元格文本与块文本匹配（同页内、未匹配过的块优先）。
func applyTableCells(subImage interface{}, pageResults []OCRResult) {
	raw, err := json.Marshal(subImage)
	if err != nil {
		return
	}
	var generic map[string]interface{}
	if err := json.Unmarshal(raw, &generic); err != nil {
		return
	}
	tableInfo := findMapValue(generic, "tableinfo")
	if tableInfo == nil {
		return
	}
	details := findSliceValue(tableInfo, "tabledetails")
	used := make([]bool, len(pageResults))
	for _, td := range details {
		tdMap, ok := td.(map[string]interface{})
		if !ok {
			continue
		}
		for _, cell := range findSliceValue(tdMap, "celldetails") {
			cellMap, ok := cell.(map[string]interface{})
			if !ok {
				continue
			}
			content, _ := findMapValueRaw(cellMap, "cellcontent").(string)
			content = strings.TrimSpace(content)
			if content == "" {
				continue
			}
			colStart := intFromJSON(findMapValueRaw(cellMap, "columnstart"))
			colEnd := intFromJSON(findMapValueRaw(cellMap, "columnend"))
			rowStart := intFromJSON(findMapValueRaw(cellMap, "rowstart"))
			rowEnd := intFromJSON(findMapValueRaw(cellMap, "rowend"))
			for i := range pageResults {
				if used[i] || pageResults[i].Text != content {
					continue
				}
				used[i] = true
				pageResults[i].ColStart = colStart
				pageResults[i].ColEnd = colEnd
				pageResults[i].ColIndex = colStart
				pageResults[i].RowStart = rowStart
				pageResults[i].RowEnd = rowEnd
				break
			}
		}
	}
}

// 以下 JSON 通用查找对键名大小写不敏感。
func findMapValue(m map[string]interface{}, key string) map[string]interface{} {
	if v, ok := findMapValueRaw(m, key).(map[string]interface{}); ok {
		return v
	}
	return nil
}

func findSliceValue(m map[string]interface{}, key string) []interface{} {
	if v, ok := findMapValueRaw(m, key).([]interface{}); ok {
		return v
	}
	return nil
}

func findMapValueRaw(m map[string]interface{}, key string) interface{} {
	for k, v := range m {
		if strings.EqualFold(k, key) {
			return v
		}
	}
	return nil
}

func intFromJSON(v interface{}) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case string:
		var i int
		fmt.Sscanf(n, "%d", &i)
		return i
	default:
		return -1
	}
}

// assignRowNumbers 按 Y 坐标分组赋行号。容差随块高尺度自适应，
// 且与行锚点（行内首块 Y）比较，避免斜排文本链式合并成一行。
func assignRowNumbers(blocks []*ocr_api.RecognizeAllTextResponseBodyDataSubImagesBlockInfoBlockDetails) {
	if len(blocks) == 0 {
		return
	}
	type blockWithPos struct {
		block   *ocr_api.RecognizeAllTextResponseBodyDataSubImagesBlockInfoBlockDetails
		centerX int
		centerY int
		height  int
	}
	list := make([]blockWithPos, 0, len(blocks))
	var heights []int
	for _, b := range blocks {
		if b == nil {
			continue
		}
		p := blockWithPos{block: b}
		if b.BlockRect != nil {
			if b.BlockRect.CenterX != nil {
				p.centerX = int(*b.BlockRect.CenterX)
			}
			if b.BlockRect.CenterY != nil {
				p.centerY = int(*b.BlockRect.CenterY)
			}
			if b.BlockRect.Height != nil {
				p.height = int(*b.BlockRect.Height)
				if p.height > 0 {
					heights = append(heights, p.height)
				}
			}
		}
		list = append(list, p)
	}
	if len(list) == 0 {
		return
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].centerY != list[j].centerY {
			return list[i].centerY < list[j].centerY
		}
		return list[i].centerX < list[j].centerX
	})

	tolerance := 10
	if len(heights) > 0 {
		sort.Ints(heights)
		median := heights[len(heights)/2]
		if median/2 > tolerance {
			tolerance = median / 2
		}
	}

	rowNum := 0
	anchorY := list[0].centerY
	for i := range list {
		if i > 0 && list[i].centerY-anchorY > tolerance {
			rowNum++
			anchorY = list[i].centerY
		}
		row := int32(rowNum)
		list[i].block.BlockId = &row
	}
}

// reassignRowsFromY 跨页重排 Row：按页、Top、Left 排序，行锚点比较。
func reassignRowsFromY(results []OCRResult) {
	if len(results) == 0 {
		return
	}
	sort.SliceStable(results, func(i, j int) bool {
		if results[i].PageIndex != results[j].PageIndex {
			return results[i].PageIndex < results[j].PageIndex
		}
		if results[i].Top != results[j].Top {
			return results[i].Top < results[j].Top
		}
		return results[i].Left < results[j].Left
	})

	// 容差随块高尺度
	var heights []int
	for _, r := range results {
		if r.Height > 0 {
			heights = append(heights, r.Height)
		}
	}
	tolerance := 10
	if len(heights) > 0 {
		sort.Ints(heights)
		if median := heights[len(heights)/2]; median/2 > tolerance {
			tolerance = median / 2
		}
	}

	rowNum := 0
	anchorY := results[0].Top
	for i := range results {
		if i > 0 {
			if results[i].PageIndex != results[i-1].PageIndex {
				rowNum++
				anchorY = results[i].Top
			} else if results[i].Top-anchorY > tolerance {
				rowNum++
				anchorY = results[i].Top
			}
		}
		results[i].Row = rowNum
	}
}
