// utils.js — 通用工具函数

/**
 * 防抖函数
 * @param {Function} fn - 被防抖的函数
 * @param {number} delay - 延迟毫秒数
 * @returns {Function} 防抖后的函数
 */
function debounce(fn, delay) {
  let timer = null;
  return function (...args) {
    if (timer) clearTimeout(timer);
    timer = setTimeout(() => { fn.apply(this, args); timer = null; }, delay);
  };
}

function csvCell(val) {
  let v = val == null ? '' : String(val);
  // CSV 公式注入防护：以 = + - @ 或 tab/CR 开头时加单引号前缀
  if (/^[=+\-@\t\r]/.test(v)) v = "'" + v;
  if (/[",\n\r]/.test(v)) return '"' + v.replace(/"/g, '""') + '"';
  return v;
}

/**
 * 导出 CSV。columns 为 [{label, key}]（表头与字段键分离）；
 * 兼容旧调用 exportCsv(filename, ['字段键',...], rows)（label=key）。
 * rows 元素也可为数组（按 columns 顺序取值）。
 */
function exportCsv(filename, columns, rows) {
  const cols = (columns || []).map(c =>
    (c && typeof c === 'object') ? { label: c.label != null ? c.label : c.key, key: c.key } : { label: c, key: c });
  const headerLine = cols.map(c => csvCell(c.label)).join(',');
  const dataLines = (rows || []).map(row =>
    cols.map((c, i) => csvCell(Array.isArray(row) ? row[i] : (row ? row[c.key] : ''))).join(','));
  const csv = '\uFEFF' + headerLine + '\n' + dataLines.join('\n');
  const blob = new Blob([csv], { type: 'text/csv;charset=utf-8' });
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = filename + '.csv';
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 0);
}

/** 列表响应解包：兼容 data 为数组，或分页对象 {data:[], total, page, page_size} */
function unwrapList(r) {
  if (!r) return [];
  if (Array.isArray(r.data)) return r.data;
  if (r.data && Array.isArray(r.data.data)) return r.data.data;
  if (Array.isArray(r)) return r;
  return [];
}
function unwrapPage(r) {
  const items = unwrapList(r);
  const d = (r && r.data && !Array.isArray(r.data)) ? r.data : {};
  return {
    items,
    total: d.total != null ? d.total : items.length,
    page: d.page != null ? d.page : 1,
    page_size: d.page_size != null ? d.page_size : items.length,
  };
}

/**
 * 分页拉全列表（page_size 受服务端上限约束，靠 total 循环）。
 * fetchPage(page, pageSize) 返回 api 响应。
 */
async function fetchAllList(fetchPage, pageSize) {
  const size = pageSize || 100;
  const all = [];
  for (let page = 1; page <= 1000; page++) {
    const r = await fetchPage(page, size);
    if (!r) break;
    const pg = unwrapPage(r);
    all.push(...pg.items);
    if (!pg.items.length || all.length >= pg.total) break;
    // 非分页响应（total=本页条数）一页即全量
    if (!(r.data && !Array.isArray(r.data) && r.data.total != null)) break;
  }
  return all;
}

/** 统一错误提示（api 抛出的 Error message 优先） */
function notifyError(e, fallback) {
  const msg = (e && e.message) ? e.message : (fallback || '操作失败');
  alert(fallback && e && e.message && !msg.includes(fallback) ? fallback + '：' + msg : msg);
}

/** 空字符串/null/undefined -> null，其余转 Number（NaN 返回 NaN 供校验） */
function toNumberOrNull(v) {
  if (v === '' || v == null) return null;
  return Number(v);
}

/**
 * 搜索定位：app.js 把待定位信息存 window.__labtraceSearchTarget 并广播事件；
 * 目标视图挂载时调用 consumeSearchTarget(view) 取走（只取属于自己的），
 * 已挂载时监听 'labtrace:search-target' 事件 detail。
 */
function consumeSearchTarget(view) {
  const t = window.__labtraceSearchTarget;
  if (t && t.view === view) { window.__labtraceSearchTarget = null; return t; }
  return null;
}
function scrollToHighlighted() {
  Vue.nextTick(() => {
    const el = document.querySelector('.row-highlighted');
    if (el) el.scrollIntoView({ block: 'center', behavior: 'smooth' });
  });
}

/**
 * HTML 转义：将用户输入安全地转义为 HTML 安全文本
 * @param {string|null|undefined} str - 需要转义的字符串
 * @returns {string} 转义后的 HTML 安全字符串
 */
function escapeHtml(str) {
  if (str == null) return '';
  const div = document.createElement('div');
  div.textContent = str;
  return div.innerHTML;
}

/**
 * 深拷贝对象（JSON序列化方式，适用于纯数据对象）
 * @param {Object} obj - 源对象
 * @returns {Object} 深拷贝后的新对象
 */
function deepClone(obj) {
  if (obj == null) return obj;
  return JSON.parse(JSON.stringify(obj));
}

/**
 * 置信度格式化
 * @param {number} val - 置信度值(0-100)
 * @returns {string} 格式化后的字符串
 */
function formatConfidence(val) {
  if (val == null) return '-';
  return val + '%';
}

/**
 * 计算年龄
 * @param {string} birthDate - 出生日期
 * @param {string} refDate - 参考日期
 * @returns {number|string} 年龄
 */
function calcAge(birthDate, refDate) {
  if (!birthDate) return '-';
  const b = new Date(birthDate);
  const r = refDate ? new Date(refDate) : new Date();
  let age = r.getFullYear() - b.getFullYear();
  if (r.getMonth() < b.getMonth() || (r.getMonth() === b.getMonth() && r.getDate() < b.getDate())) age--;
  return age;
}

/**
 * 置信度CSS类名
 * @param {number} c - 置信度值
 * @returns {string} CSS类名
 */
function confClass(c) {
  if (c == null || c === '' || isNaN(Number(c))) return 'conf-unknown';
  const n = Number(c);
  if (n >= 95) return 'conf-high';
  if (n >= 80) return 'conf-medium';
  return 'conf-low';
}

/**
 * 提示符徽章 HTML
 * @param {string} f - 提示符
 * @returns {string} HTML 字符串
 */
function flagBadge(f) {
  if (f == null || f === '') return '<span style="color: var(--color-text-muted)">-</span>';
  if (f === 'normal') return '<span style="color: #2A9D8F; font-weight: 600">正常</span>';
  if (f === 'H' || f === 'h') return '<span style="color: #C25151; font-weight: 600">偏高</span>';
  if (f === 'L' || f === 'l') return '<span style="color: #4A7EBB; font-weight: 600">偏低</span>';
  if (f === '阳性') return '<span style="color: #C25151; font-weight: 600">阳性</span>';
  if (f === '阴性') return '<span style="color: #4A7EBB; font-weight: 600">阴性</span>';
  return `<span style="font-weight: 600">${escapeHtml(f)}</span>`;
}
