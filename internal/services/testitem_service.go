package services

import (
	"fmt"
	"log"
	"sort"
	"strings"

	"labtrace/internal/database"
)

// cleanDecorations 去除 OCR 项目名称首尾的装饰字符（*、.、空白等），
// 解决 "D-二聚体."、"*尿酸" 这类本可精确命中却被装饰字符干扰的情况。
func cleanDecorations(name string) string {
	return strings.Trim(name, " *.。　\t")
}

// SpecimenPrefixes 标本前缀：输入/标准名以此前缀开头表示标本类型不同
// （如 尿肌酐 vs 肌酐、24小时尿钙 vs 钙），包含匹配要求两侧前缀一致。
// 导出是为了让 cmd/audit 复用同一份规则——审计工具若自带一份副本就会与实现漂移。
var SpecimenPrefixes = []string{"24小时尿", "尿", "粪", "脑脊液", "胸水", "腹水", "精液"}

// semanticKeywords 语义关键词：只出现在匹配双方其中一侧时，
// 说明是两个不同的检验项目（如 糖化血红蛋白 vs 血红蛋白、降钙素 vs 钙），禁止包含匹配。
// 注意：这些词必须是「限定性」的——出现即改变项目语义，不能是无关紧要的修饰词，
// 否则会误杀合法匹配。
var semanticKeywords = []string{
	"结晶", "沉渣", "抗体", "糖化", "浓度", "含量", "总量", "活性",
	"氧合", "高铁", "还原", "免疫球蛋白", "甲状腺", "肌钙", "降钙", "钙卫",
	"微量", "前白", "同工酶", "碱度", "脑尿钠肽", "肌红", "平均", "有核",
	// 2026-10-02 复核补充：以下 5 个词都是改变项目语义的限定词，
	// 缺失会导致跨项目吸附（实测 离子钙→钙、C反应蛋白→超敏C反应蛋白、脂蛋白a→载脂蛋白A1）。
	"离子", "超敏", "载脂蛋白", "游离", "结合",
	// 审查补充：高/低密度脂蛋白胆固醇、直接/间接胆红素、肌酐清除率、
	// 百分比与绝对计数等限定词缺失会跨项目吸附。
	"高密度", "低密度", "极低密度", "直接", "间接", "清除率",
	"百分比", "百分数", "绝对值", "相对值", "氧化", "还原型",
}

// containsMatchAllowed 判断 input 与 std 之间的包含匹配是否语义安全。
// 用于第 5 级包含匹配的守卫，防止 "尿肌酐→肌酐"、"磷→碱性磷酸酶" 等误映射。
func containsMatchAllowed(input, std string) bool {
	// 单字符输入过于模糊（如 "磷"→碱性磷酸酶、"β"→β-羟丁酸），一律禁止
	if len([]rune(input)) < 2 {
		return false
	}
	// 比值/复合项目：含分隔符而标准名不含（如 尿素氮/肌酐、谷丙转氨酶/谷草转氨酶）
	for _, sep := range []string{"/", ":", "："} {
		if strings.Contains(input, sep) && !strings.Contains(std, sep) {
			return false
		}
	}
	// 比例/比值：标准名本身不含"比"则禁止（保留 白球比例→白球比）
	for _, kw := range []string{"比值", "比例"} {
		if strings.Contains(input, kw) && !strings.Contains(std, "比") {
			return false
		}
	}
	// 标本前缀必须双方一致：任一侧带标本前缀而另一侧不带，即视为不同标本类型的项目。
	// 【2026-10-02 复核修复】原实现只检查 input 侧（HasPrefix(input,p) && !HasPrefix(std,p)），
	// 当「标准名带前缀、输入不带」时守卫失效，反向包含匹配会把血清短名吸附到尿液项目——
	// 实测 idx.Match("白细胞") 命中「尿白细胞」、("免疫球蛋白IgG") 命中「尿免疫球蛋白IgG」。
	// 改为双向判定后，省略「尿/粪」字的常见写法（比重/酮体/隐血/颜色/蛋白质/pH值…）
	// 由 test_item_aliases 显式登记（第 2 级精确匹配，优先级高于第 5 级包含匹配），
	// 已在尿/粪类项目下登记 23 条此类别名，因此双向收紧不会造成漏匹配。
	for _, p := range SpecimenPrefixes {
		if strings.HasPrefix(input, p) != strings.HasPrefix(std, p) {
			return false
		}
	}
	// 输入含"尿"而标准名不含（如 B-型脑尿钠肽 vs 钠）
	if strings.Contains(input, "尿") && !strings.Contains(std, "尿") {
		return false
	}
	// "尿"+标准名 的尿液版本（如 尿尿素 vs 尿素、尿酸碱度 vs 尿酸）
	if strings.HasPrefix(input, "尿"+std) {
		return false
	}
	// 否定前缀（如 非高密度脂蛋白胆固醇 vs 高密度脂蛋白胆固醇）
	if strings.HasPrefix(input, "非") && !strings.HasPrefix(std, "非") {
		return false
	}
	// 语义关键词必须双方一致（如 肌酸激酶 vs 肌酸激酶同工酶：同工酶不一致，拒绝）
	for _, kw := range semanticKeywords {
		if strings.Contains(input, kw) != strings.Contains(std, kw) {
			return false
		}
	}
	return true
}

// normalizeName 归一化名称用于匹配：全角％转半角、"(%)" 与 "百分比/百分数"
// 后缀统一为 "%"。注意不再剥掉 % 后缀——此前 "中性粒细胞百分比" 与
// "中性粒细胞"（绝对计数）归一化后同名，百分比与绝对值被混为一谈。
func normalizeName(name string) string {
	name = strings.TrimSpace(name)
	name = strings.ReplaceAll(name, "％", "%")
	if strings.HasSuffix(name, "(%)") {
		name = strings.TrimSuffix(name, "(%)") + "%"
	}
	if strings.HasSuffix(name, "百分比") || strings.HasSuffix(name, "百分数") {
		name = strings.TrimSuffix(strings.TrimSuffix(name, "百分比"), "百分数") + "%"
	}
	return strings.TrimSpace(name)
}

// 【2026-10-02 复核删除】原 MatchTestItemByName（直连数据库版匹配）已移除：
// 它在生产代码中零调用（3 个调用点全部使用 TestItemIndex.Match），
// 却因候选查询 `SELECT id, standard_name FROM test_items` 无 ORDER BY、
// 走覆盖索引返回名称序，与 TestItemIndex.Match（COALESCE 破坏覆盖索引 → 全表扫描 → id 序）
// 得出不同结果（实测 红细胞→红细胞压积 vs 红细胞计数、血小板→血小板压积 vs 血小板计数）。
// 现全库统一由 TestItemIndex.Match 承担，消除双实现分叉。

// BackfillTestItemIDs sets test_item_id on all report_items where it is NULL.
// Returns the number of items updated. 兼容旧签名；新代码用 BackfillTestItemIDsE。
func BackfillTestItemIDs() int {
	n, err := BackfillTestItemIDsE()
	if err != nil {
		log.Printf("[backfill] 回填 test_item_id 失败: %v", err)
		return 0
	}
	if n > 0 {
		log.Printf("[backfill] 回填 test_item_id %d 条", n)
	}
	return n
}

// BackfillTestItemIDsE 事务化回填：UPDATE 带 test_item_id IS NULL 条件，
// 不覆盖并发人工修正；错误不静默，计数留日志。
// 别名按报告所属医院过滤（join lab_reports 取 hospital_id）。
func BackfillTestItemIDsE() (int, error) {
	if database.DB == nil {
		return 0, fmt.Errorf("database not open")
	}
	idx, err := LoadTestItemIndexE()
	if err != nil {
		return 0, err
	}
	rows, err := database.DB.Query(
		`SELECT ri.id, ri.test_item_name, lr.hospital_id
		 FROM report_items ri JOIN lab_reports lr ON lr.id = ri.report_id
		 WHERE ri.test_item_id IS NULL AND ri.test_item_name != '' ORDER BY ri.id`,
	)
	if err != nil {
		return 0, err
	}
	type item struct {
		id         int64
		name       string
		hospitalID *int64
	}
	var items []item
	for rows.Next() {
		var it item
		var hospID *int64
		if err := rows.Scan(&it.id, &it.name, &hospID); err != nil {
			rows.Close()
			return 0, err
		}
		it.hospitalID = hospID
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()

	tx, err := database.DB.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	updated := 0
	for _, it := range items {
		matchID := idx.MatchForHospital(it.name, it.hospitalID)
		if matchID <= 0 {
			continue
		}
		res, err := tx.Exec(
			`UPDATE report_items SET test_item_id = ? WHERE id = ? AND test_item_id IS NULL`,
			matchID, it.id,
		)
		if err != nil {
			return 0, fmt.Errorf("backfill report_item %d: %w", it.id, err)
		}
		if n, err := res.RowsAffected(); err == nil {
			updated += int(n)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return updated, nil
}

// TestItemCandidate 用于内存匹配的轻量结构。
type TestItemCandidate struct {
	ID       int64
	Name     string
	Category string
}

type aliasEntry struct {
	testItemID int64
	hospitalID *int64 // nil = 全局别名
}

// TestItemIndex 预加载全部 test_items 和 aliases，供批量内存匹配使用。
type TestItemIndex struct {
	Candidates   []TestItemCandidate
	aliasMap     map[string]int64 // 兼容旧测试构造：alias_name → test_item_id（视为全局别名）
	aliases      map[string][]aliasEntry
	categoryByID map[int64]string // id → category
}

// LoadTestItemIndex 一次性加载全部 test_items 和 aliases 到内存。
// 兼容旧签名：失败时记日志并返回空索引；新代码应使用 LoadTestItemIndexE，
// 此前静默返回空/部分索引会让下游把已有项目当不存在而重复创建。
func LoadTestItemIndex() *TestItemIndex {
	idx, err := LoadTestItemIndexE()
	if err != nil {
		log.Printf("[testitem] 加载项目索引失败: %v", err)
		return &TestItemIndex{aliasMap: make(map[string]int64), categoryByID: make(map[int64]string)}
	}
	return idx
}

// LoadTestItemIndexE 加载索引并返回错误。别名带 hospital_id 加载，
// 按 id 排序保证同名别名处理确定。
func LoadTestItemIndexE() (*TestItemIndex, error) {
	if database.DB == nil {
		return nil, fmt.Errorf("database not open")
	}
	idx := &TestItemIndex{
		aliasMap:     make(map[string]int64),
		aliases:      make(map[string][]aliasEntry),
		categoryByID: make(map[int64]string),
	}

	// ORDER BY id 是刻意加的：包含匹配在「长度并列」时按 id 兜底（见 Match），
	// 若候选顺序不确定，结果就会随查询计划漂移。
	rows, err := database.DB.Query(`SELECT id, standard_name, COALESCE(category,'') FROM test_items ORDER BY id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var c TestItemCandidate
		if err := rows.Scan(&c.ID, &c.Name, &c.Category); err != nil {
			rows.Close()
			return nil, err
		}
		idx.Candidates = append(idx.Candidates, c)
		idx.categoryByID[c.ID] = c.Category
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	arows, err := database.DB.Query(
		`SELECT alias_name, test_item_id, hospital_id FROM test_item_aliases ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer arows.Close()
	for arows.Next() {
		var alias string
		var tid int64
		var hospID *int64
		if err := arows.Scan(&alias, &tid, &hospID); err != nil {
			return nil, err
		}
		idx.aliases[alias] = append(idx.aliases[alias], aliasEntry{testItemID: tid, hospitalID: hospID})
	}
	if err := arows.Err(); err != nil {
		return nil, err
	}
	return idx, nil
}

// matchAlias 按医院维度解析别名：
//   - hospitalID 非 nil 时，本院专属别名优先，其次全局别名；
//     其他医院的专属别名绝不应用（此前忽略 hospital_id，专属别名全院串用）。
//   - hospitalID 为 nil（旧 Match 路径）时，只在归属唯一时命中；
//     同名别名指向多个项目则视为歧义返回 0，不随查询顺序漂移。
//   - 同一优先级下多个主人时取 test_item_id 最小者（确定性），并记日志。
func (idx *TestItemIndex) matchAlias(name string, hospitalID *int64) int64 {
	entries := idx.aliases[name]
	if len(entries) == 0 {
		if id, ok := idx.aliasMap[name]; ok {
			return id
		}
		return 0
	}
	if hospitalID == nil {
		owners := make(map[int64]bool)
		for _, e := range entries {
			owners[e.testItemID] = true
		}
		if len(owners) == 1 {
			return entries[0].testItemID
		}
		// 有全局别名时优先全局（其归属对所有医院成立）
		var global []int64
		for _, e := range entries {
			if e.hospitalID == nil {
				global = append(global, e.testItemID)
			}
		}
		if len(global) > 0 {
			sort.Slice(global, func(i, j int) bool { return global[i] < global[j] })
			return global[0]
		}
		log.Printf("[testitem] 别名 %q 指向多个项目且无全局别名，无医院上下文时拒绝匹配", name)
		return 0
	}
	// 本院专属优先
	var hospitalOwners, globalOwners []int64
	for _, e := range entries {
		switch {
		case e.hospitalID != nil && *e.hospitalID == *hospitalID:
			hospitalOwners = append(hospitalOwners, e.testItemID)
		case e.hospitalID == nil:
			globalOwners = append(globalOwners, e.testItemID)
		}
	}
	pick := func(owners []int64) int64 {
		if len(owners) == 0 {
			return 0
		}
		sort.Slice(owners, func(i, j int) bool { return owners[i] < owners[j] })
		if len(owners) > 1 && owners[0] != owners[len(owners)-1] {
			log.Printf("[testitem] 别名 %q 在同一医院维度指向多个项目 %v，取 id 最小者", name, owners)
		}
		return owners[0]
	}
	if id := pick(hospitalOwners); id > 0 {
		return id
	}
	return pick(globalOwners)
}

// Match 在内存中查找 test_item_id（无医院上下文的兼容入口）。
// handlers 应改用 MatchForHospital(name, report.HospitalID)，
// 否则医院专属别名在歧义时会被拒绝、且无法享受本院别名优先。
func (idx *TestItemIndex) Match(name string) int64 {
	return idx.MatchForHospital(name, nil)
}

// MatchForHospital 采用级联匹配策略：
// 1) 标准名精确 → 2) 别名精确（按医院过滤）→ 3) 标准名忽略大小写
// → 4) 归一化（%/百分比统一）精确 → 5) 包含匹配（带守卫，长度按字符数）。
func (idx *TestItemIndex) MatchForHospital(name string, hospitalID *int64) int64 {
	if idx == nil || name == "" || len(idx.Candidates) == 0 {
		return 0
	}
	name = cleanDecorations(name)
	if name == "" {
		return 0
	}
	lowerName := strings.ToLower(name)
	normalizedInput := normalizeName(name)

	for _, c := range idx.Candidates {
		if c.Name == name {
			return c.ID
		}
	}
	if id := idx.matchAlias(name, hospitalID); id > 0 {
		return id
	}
	for _, c := range idx.Candidates {
		if strings.ToLower(c.Name) == lowerName {
			return c.ID
		}
	}
	for _, c := range idx.Candidates {
		if strings.EqualFold(normalizeName(c.Name), normalizedInput) {
			return c.ID
		}
	}
	// 正向包含匹配：输入包含标准名。取最长标准名（字符数）优先，并列取 id 最小。
	bestID := int64(0)
	bestLen := 0
	for _, c := range idx.Candidates {
		lowerStd := strings.ToLower(c.Name)
		if !strings.Contains(lowerName, lowerStd) || !containsMatchAllowed(name, c.Name) {
			continue
		}
		l := len([]rune(c.Name))
		if l > bestLen || (l == bestLen && (bestID == 0 || c.ID < bestID)) {
			bestID = c.ID
			bestLen = l
		}
	}
	if bestID > 0 {
		return bestID
	}
	// 反向包含匹配：标准名包含输入。取最短标准名（字符数）优先，并列取 id 最小。
	revID := int64(0)
	revLen := int(^uint(0) >> 1)
	for _, c := range idx.Candidates {
		lowerStd := strings.ToLower(c.Name)
		if !strings.Contains(lowerStd, lowerName) || !containsMatchAllowed(name, c.Name) {
			continue
		}
		l := len([]rune(c.Name))
		if l < revLen || (l == revLen && (revID == 0 || c.ID < revID)) {
			revID = c.ID
			revLen = l
		}
	}
	return revID
}

// GetCategory 返回已加载的 test_item 的分类，找不到时返回空字符串。
func (idx *TestItemIndex) GetCategory(id int64) string {
	if idx == nil {
		return ""
	}
	return idx.categoryByID[id]
}

// AddCandidate 追加新创建的 test_item，避免同批次重复创建同名项目。
func (idx *TestItemIndex) AddCandidate(id int64, name string, category string) {
	if idx.categoryByID == nil {
		idx.categoryByID = make(map[int64]string)
	}
	idx.Candidates = append(idx.Candidates, TestItemCandidate{ID: id, Name: name, Category: category})
	idx.categoryByID[id] = category
}
