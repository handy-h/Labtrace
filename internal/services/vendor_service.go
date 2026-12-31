package services

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// VendorLibrary 定义一个本地化的前端库文件。
// 已定方案：全部 vendor 库随仓库本地化（含 tailwind），运行时不再从
// CDN 下载——此前启动时联网下载且无完整性校验，CDN 被攻陷即可向
// 承载医疗数据的页面注入任意 JS，还会改写已入库的 vendor 目录。
type VendorLibrary struct {
	Name      string // 库名称，如 "vue", "echarts", "pdfjs", "tailwind"
	LocalPath string // 本地存储路径（相对于 vendorDir）
	Required  bool   // 是否为必需库（缺失是否报错）
	MinSize   int64  // 可选：最小文件大小（字节），小于此值视为损坏，0 表示不检查

	// 已废弃：保留字段仅为兼容旧调用方构造字面量，不再使用。
	URL       string
	Integrity string
}

// DefaultVendorLibraries 定义项目依赖的本地前端库清单。
var DefaultVendorLibraries = []VendorLibrary{
	{Name: "vue", LocalPath: "vue.global.prod.js", Required: true},
	{Name: "echarts", LocalPath: "echarts.min.js", Required: true},
	{Name: "pdfjs", LocalPath: "pdf.min.js", Required: true, MinSize: 100_000},
	{Name: "pdfjs-worker", LocalPath: "pdf.worker.min.js", Required: true, MinSize: 500_000},
	{Name: "tailwind", LocalPath: "tailwind-3.4.17.js", Required: true, MinSize: 100_000},
}

// EnsureVendorLibraries 校验本地 vendor 库文件齐全（不再联网下载）。
// timeout 参数保留兼容旧签名，现已忽略。
// 返回校验通过的库名列表；必需库缺失/损坏时返回错误并在日志中醒目提示
// 应从仓库恢复 web/vendor/ 下对应文件。
func EnsureVendorLibraries(vendorDir string, libs []VendorLibrary, _ time.Duration) ([]string, error) {
	present := make([]string, 0, len(libs))
	var problems []string

	for _, lib := range libs {
		// 防路径穿越：LocalPath 必须是 vendorDir 内的相对路径
		localFile := filepath.Join(vendorDir, lib.LocalPath)
		rel, err := filepath.Rel(vendorDir, localFile)
		if err != nil || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || rel == ".." {
			problems = append(problems, fmt.Sprintf("%s: illegal local path %q", lib.Name, lib.LocalPath))
			continue
		}

		fi, err := os.Stat(localFile)
		if err != nil {
			msg := fmt.Sprintf("%s missing at %s (restore it from the repository, runtime download is disabled)", lib.Name, localFile)
			if lib.Required {
				problems = append(problems, msg)
			} else {
				log.Printf("[vendor] 警告：%s", msg)
			}
			continue
		}
		if fi.IsDir() || fi.Size() == 0 || (lib.MinSize > 0 && fi.Size() < lib.MinSize) {
			msg := fmt.Sprintf("%s at %s looks corrupt (size %d bytes), restore it from the repository", lib.Name, localFile, fi.Size())
			if lib.Required {
				problems = append(problems, msg)
			} else {
				log.Printf("[vendor] 警告：%s", msg)
			}
			continue
		}
		present = append(present, lib.Name)
	}

	if len(problems) > 0 {
		return present, fmt.Errorf("vendor library problems: %s", strings.Join(problems, "; "))
	}
	return present, nil
}
