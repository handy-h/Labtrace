// batch_import.js - 批量导入视图
const BatchImportView = Vue.defineComponent({
  template: `
  <div class="page">
    <h1 class="page-title">批量导入报告</h1>
    <div class="card">
      <!-- Step 1: 基本信息 -->
      <div v-if="step === 1">
        <h3 class="page-subtitle">步骤 1: 选择受检者和医院</h3>
        <div class="form-row mb-4">
          <div class="form-group">
            <label class="form-label">受检者</label>
            <select v-model="form.subject_id" class="form-select" style="width: 200px">
              <option value="">请选择</option>
              <option v-for="s in subjects" :key="s.id" :value="s.id">{{ s.name }}</option>
            </select>
          </div>
          <div class="form-group">
            <label class="form-label">医院</label>
            <select v-model="form.hospital_id" class="form-select" style="width: 200px">
              <option value="">请选择</option>
              <option v-for="h in hospitals" :key="h.id" :value="h.id">{{ h.name }}</option>
            </select>
          </div>
        </div>
        <button @click="step = 2" class="btn btn-primary" :disabled="!form.subject_id">下一步</button>
      </div>

      <!-- Step 2: 上传文件 -->
      <div v-if="step === 2">
        <h3 class="page-subtitle">步骤 2: 上传文件</h3>
        <p class="text-hint mb-4">请上传JSON和报告文件（PDF或图片），文件名将自动匹配。上限：最多 50 对、单文件 20MB、总大小 50MB；同名多文件（如 a.pdf 与 a.png 并存）会报冲突，请只保留一个。</p>
        <div class="form-row mb-4">
          <div class="form-group">
            <label class="form-label">JSON文件</label>
            <input type="file" @change="onJsonFileChange" accept=".json" multiple class="form-input" />
          </div>
          <div class="form-group">
            <label class="form-label">报告文件（PDF/图片）</label>
            <input type="file" @change="onReportFileChange" accept=".pdf,.png,.jpg,.jpeg,.gif,.bmp,.webp" multiple class="form-input" />
          </div>
        </div>
        <div v-if="filePairs.length" class="mb-4">
          <h4 class="section-title">已匹配的文件</h4>
          <div class="max-h-32 overflow-y-auto border rounded p-2">
            <div v-for="p in filePairs" :key="p.name" class="flex items-center gap-2 py-1">
              <span class="text-green-600">✓</span>
              <span>{{ p.name }}</span>
            </div>
          </div>
        </div>
        <div v-if="uploadErrors.length" class="mb-4 p-3 bg-red-50 border border-red-200 rounded">
          <h4 class="font-medium text-red-800 mb-2">警告</h4>
          <ul class="text-sm text-red-700">
            <li v-for="(e, i) in uploadErrors" :key="i">{{ e }}</li>
          </ul>
        </div>
        <div class="flex gap-2">
          <button @click="step = 1" class="btn btn-secondary">上一步</button>
          <button @click="uploadFiles" class="btn btn-primary" :disabled="!filePairs.length || uploading || !!blockingError">
            {{ uploading ? '上传中...' : '上传文件' }}
          </button>
        </div>
      </div>

      <!-- Step 3: 字段映射 -->
      <div v-if="step === 3">
        <h3 class="page-subtitle">步骤 3: 配置字段映射</h3>

        <!-- 文件切换标签（独立一行） -->
        <div v-if="previewData.length > 1" class="mb-3">
          <div class="flex gap-1 flex-wrap">
            <button v-for="(r, i) in previewData" :key="i"
              @click="selectedFileIndex = i"
              :class="['btn btn-sm', selectedFileIndex === i ? 'btn-primary' : 'btn-secondary']">
              {{ r.file_name }}
            </button>
          </div>
        </div>

        <!-- JSON预览 + 字段映射 -->
        <div class="flex gap-4 mb-3">
          <!-- 左侧：JSON 内容 -->
          <div class="flex-1 p-3 border rounded flex flex-col" style="min-width: 0; height: 380px; overflow: hidden;">
            <h4 class="section-title flex-shrink-0">示例JSON数据</h4>
            <div class="overflow-y-auto bg-gray-50 rounded" style="flex: 1 1 0; min-width: 0;">
              <pre class="text-xs p-2" style="white-space: pre-wrap; word-break: break-word;">{{ formatJSON(previewData[selectedFileIndex]?.data) }}</pre>
            </div>
          </div>
          <!-- 右侧：字段映射 -->
          <div class="flex-1 p-3 border rounded" style="min-width: 0; height: 380px; overflow-y: auto;">
            <h4 class="section-title">字段映射</h4>
            <div class="space-y-1.5">
              <div class="flex items-center gap-2 text-sm">
                <label class="form-label flex-shrink-0 w-24">采样日期</label>
                <input v-model="mappings.sample_date" class="form-input flex-1" placeholder="如: sample_date" />
              </div>
              <div class="flex items-center gap-2 text-sm">
                <label class="form-label flex-shrink-0 w-24">项目数组路径</label>
                <input v-model="mappings.items_path" class="form-input flex-1" placeholder="如: 留空自动查找" />
              </div>
              <div class="flex items-center gap-2 text-sm">
                <label class="form-label flex-shrink-0 w-24">项目名称</label>
                <input v-model="mappings.item_name" class="form-input flex-1" placeholder="如: name" />
              </div>
              <div class="flex items-center gap-2 text-sm">
                <label class="form-label flex-shrink-0 w-24">结果值</label>
                <input v-model="mappings.item_value" class="form-input flex-1" placeholder="如: value.result" />
              </div>
              <div class="flex items-center gap-2 text-sm">
                <label class="form-label flex-shrink-0 w-24">单位</label>
                <input v-model="mappings.item_unit" class="form-input flex-1" placeholder="如: value.unit" />
              </div>
              <div class="flex items-center gap-2 text-sm">
                <label class="form-label flex-shrink-0 w-24">项目分类</label>
                <input v-model="mappings.item_category" class="form-input flex-1" placeholder="如: category" />
              </div>
              <div class="flex items-center gap-2 text-sm">
                <label class="form-label flex-shrink-0 w-24">参考区间(整体)</label>
                <input v-model="mappings.ref_range" class="form-input flex-1" placeholder="如: refRange" />
              </div>
              <div class="flex items-center gap-2 text-sm">
                <label class="form-label flex-shrink-0 w-24">参考值下限</label>
                <input v-model="mappings.ref_min" class="form-input flex-1" placeholder="如: value.min" />
              </div>
              <div class="flex items-center gap-2 text-sm">
                <label class="form-label flex-shrink-0 w-24">参考值上限</label>
                <input v-model="mappings.ref_max" class="form-input flex-1" placeholder="如: value.max" />
              </div>
            </div>
          </div>
        </div>

        <!-- 预览 -->
        <div class="mb-3">
          <h4 class="section-title mb-1">预览 <span class="text-xs text-gray-500">（显示前 {{ previewItems.length }} 条 / 共 {{ previewTotal }} 条）</span></h4>
          <div class="border rounded p-2">
            <div class="flex gap-4 text-sm mb-2 px-1">
              <span><span class="text-gray-500">采样日期:</span> {{ previewSampleDate }}</span>
              <span><span class="text-gray-500">项目:</span> {{ (previewData[selectedFileIndex]?.file_name || '-') }}</span>
            </div>
            <div class="max-h-36 overflow-y-auto">
            <table class="w-full text-sm">
              <thead class="bg-gray-50 sticky top-0">
                <tr>
                  <th class="px-3 py-2 text-left">项目</th>
                  <th class="px-3 py-2 text-left">分类</th>
                  <th class="px-3 py-2 text-left">结果</th>
                  <th class="px-3 py-2 text-left">单位</th>
                  <th class="px-3 py-2 text-left">参考区间</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="(item, i) in previewItems" :key="i" class="border-t hover:bg-gray-50">
                  <td class="px-3 py-2">{{ item.name }}</td>
                  <td class="px-3 py-2 text-gray-500">{{ item.category || '-' }}</td>
                  <td class="px-3 py-2">{{ item.value }}</td>
                  <td class="px-3 py-2">{{ item.unit }}</td>
                  <td class="px-3 py-2">{{ item.ref }}</td>
                </tr>
              </tbody>
            </table>
          </div>
          </div>
        </div>
        <div class="flex gap-2">
          <button @click="step = 2" class="btn btn-secondary">上一步</button>
          <button @click="step = 4" class="btn btn-primary">下一步</button>
        </div>
      </div>

      <!-- Step 4: 确认导入 -->
      <div v-if="step === 4">
        <h3 class="page-subtitle">步骤 4: 确认导入</h3>
        <div v-if="hasEmptyDates" class="mb-3 p-3 bg-yellow-50 border border-yellow-200 rounded text-sm text-yellow-800">
          ⚠️ 有报告未提取到采样日期，请手动填写或查看原始JSON/报告文件确认后再提交。
        </div>
        <div v-if="hasInvalidDates" class="mb-3 p-3 bg-red-50 border border-red-200 rounded text-sm text-red-800">
          ⛔ 有报告的采样日期格式无效（见下表红字），请手动改选正确日期后再提交。
        </div>
        <div class="mb-4">
          <h4 class="section-title">待导入报告（共 {{ previewData.length }} 份）</h4>
          <div class="max-h-48 overflow-y-auto border rounded">
            <table class="w-full text-sm">
              <thead class="bg-gray-50 sticky top-0">
                <tr>
                  <th class="px-3 py-2 text-left">文件名</th>
                  <th class="px-3 py-2 text-left">采样日期</th>
                  <th class="px-3 py-2 text-center">项目数</th>
                  <th class="px-3 py-2 text-center">操作</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="(r, i) in previewData" :key="i" class="border-t hover:bg-gray-50">
                  <td class="px-3 py-2">{{ r.file_name }}</td>
                  <td class="px-3 py-2">
                    <input type="date" v-model="r.sample_date" @change="onDateChange(r)" class="form-input" style="width:130px"
                      :class="(!r.sample_date || r.sample_date_invalid) ? 'border-red-400 bg-red-50' : ''" />
                    <div v-if="r.sample_date_invalid" class="text-xs text-red-600">原始日期格式无效：{{ r.sample_date_invalid }}</div>
                  </td>
                  <td class="px-3 py-2 text-center">{{ r.items?.length || 0 }}</td>
                  <td class="px-3 py-2 text-center">
                    <div class="flex gap-1 justify-center">
                      <button @click="showJsonModal(r)" class="btn btn-sm btn-secondary">JSON</button>
                      <button @click="viewFile(r)" class="btn btn-sm btn-secondary">查看</button>
                    </div>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
        <div class="flex gap-2">
          <button @click="step = 3" class="btn btn-secondary">上一步</button>
          <button @click="confirmImport" class="btn btn-primary" :disabled="importing || hasEmptyDates || hasInvalidDates || !previewData.length">
            {{ importing ? '导入中...' : '确认导入' }}
          </button>
        </div>
      </div>

      <!-- JSON 查看弹窗 -->
      <div v-if="jsonModalVisible" class="fixed inset-0 bg-black bg-opacity-50 flex items-center justify-center z-50" @mousedown.self="jsonModalVisible = false">
        <div class="bg-white rounded-lg shadow-xl max-w-3xl w-full mx-4 max-h-[80vh] flex flex-col">
          <div class="flex items-center justify-between p-4 border-b">
            <h4 class="font-medium">{{ jsonModalData?.file_name }} - JSON数据</h4>
            <button @click="jsonModalVisible = false" class="text-gray-400 hover:text-gray-600 text-xl">&times;</button>
          </div>
          <div class="overflow-y-auto flex-1 p-4">
            <pre class="text-xs bg-gray-50 p-3 rounded whitespace-pre-wrap">{{ formatJSON(jsonModalData?.data) }}</pre>
          </div>
        </div>
      </div>

      <!-- 完成 -->
      <div v-if="step === 5">
        <h3 class="text-lg font-medium mb-4 text-green-700">导入完成!</h3>
        <div class="mb-4">
          <p class="text-green-600 font-medium">成功: {{ importResult.success_count }} 份</p>
          <p v-if="importResult.fail_count" class="text-red-600 font-medium">失败: {{ importResult.fail_count }} 份</p>
        </div>
        <div v-if="importResult.errors?.length" class="mb-4 p-3 bg-red-50 border border-red-200 rounded">
          <h4 class="font-medium text-red-800 mb-2">错误信息</h4>
          <ul class="text-sm text-red-700">
            <li v-for="(e, i) in importResult.errors" :key="i">{{ e }}</li>
          </ul>
        </div>
        <div class="flex gap-2">
          <button @click="reset" class="btn btn-primary">继续导入</button>
          <button @click="goToReports" class="btn btn-secondary">查看报告</button>
        </div>
      </div>
    </div>
  </div>
  `,
  setup() {
    const step = Vue.ref(1);
    const subjects = Vue.ref([]);
    const hospitals = Vue.ref([]);
    const form = Vue.ref({ subject_id: '', hospital_id: '' });
    const _ctrl = new AbortController();
    const jsonFiles = Vue.ref([]);
    const reportFiles = Vue.ref([]);
    const filePairs = Vue.ref([]);
    const uploadErrors = Vue.ref([]);
    const previewData = Vue.ref([]);
    const fileDataMap = Vue.ref({});
    const uploading = Vue.ref(false);
    const importing = Vue.ref(false);
    const importResult = Vue.ref({ success_count: 0, fail_count: 0 });
    const selectedFileIndex = Vue.ref(0);
    const jsonModalVisible = Vue.ref(false);
    const jsonModalData = Vue.ref(null);
    const mappings = Vue.ref({
      sample_date: '', items_path: '', item_name: 'name', item_value: 'value',
      item_unit: 'unit', item_category: '', ref_range: '', ref_min: 'min', ref_max: 'max'
    });

    // ---- 上限（base64 会把报告文件整体驻留内存并随确认请求发送，故必须封顶）----
    const MAX_PAIRS = 50;
    const MAX_SINGLE_BYTES = 20 * 1024 * 1024;
    const MAX_TOTAL_BYTES = 50 * 1024 * 1024;
    const fmtMB = (n) => (n / 1024 / 1024).toFixed(1) + "MB";
    const blockingError = Vue.ref("");
    let uploadSeq = 0, metaSeq = 0;
    const objectUrls = new Set();
    function errMsg(e, fallback) { return (e && e.message) || fallback || "未知错误"; }
    function normalizeList(r) {
      if (!r) return null;
      const d = r.data;
      if (Array.isArray(d)) return d;
      if (d && Array.isArray(d.items)) return d.items;
      if (d && Array.isArray(d.list)) return d.list;
      return [];
    }
    const currentSubjectId = Vue.inject("currentSubjectId", null);
    if (currentSubjectId) {
      Vue.watch(currentSubjectId, (id) => { form.value.subject_id = id || ""; }, { immediate: true });
    }

    // ---- 日期规范化：2026-1-5 -> 2026-01-05；ISO 时间取日期部分；畸形日期拦截 ----
    function normalizeDate(raw) {
      if (raw === null || raw === undefined) return { value: "", invalid: false };
      const s = String(raw).trim();
      if (!s || s === "null") return { value: "", invalid: false };
      let m = s.match(/^(\d{4})[-/.](\d{1,2})[-/.](\d{1,2})(?:[T\s].*)?$/);
      if (!m) m = s.match(/^(\d{4})(\d{2})(\d{2})$/);
      if (!m) return { value: "", invalid: true };
      const y = Number(m[1]), mo = Number(m[2]), d = Number(m[3]);
      const dt = new Date(Date.UTC(y, mo - 1, d));
      if (y < 1900 || y > 2100 || dt.getUTCFullYear() !== y || dt.getUTCMonth() !== mo - 1 || dt.getUTCDate() !== d) {
        return { value: "", invalid: true };
      }
      return { value: y + "-" + String(mo).padStart(2, "0") + "-" + String(d).padStart(2, "0"), invalid: false };
    }
    function applyDate(report, raw) {
      const n = normalizeDate(raw);
      report.sample_date = n.value;
      report.sample_date_invalid = n.invalid ? String(raw) : "";
      return n;
    }
    function onDateChange(report) {
      report._date_manual = true;   // Step4 手工修正，之后映射改动不再覆盖
      applyDate(report, report.sample_date);
    }
    const hasEmptyDates = Vue.computed(() => previewData.value.some(r => !r.sample_date && !r.sample_date_invalid));
    const hasInvalidDates = Vue.computed(() => previewData.value.some(r =>
      !!r.sample_date_invalid || (!!r.sample_date && normalizeDate(r.sample_date).invalid)));

    async function loadMeta() {
      const seq = ++metaSeq;
      const failed = [];
      await Promise.all([
        ["受检者", api.listSubjects(null, _ctrl.signal), (v) => { subjects.value = v; }],
        ["医院", api.listHospitals(_ctrl.signal), (v) => { hospitals.value = v; }],
      ].map(async ([label, promise, apply]) => {
        try { const r = await promise; if (seq !== metaSeq || !r) return; apply(normalizeList(r)); }
        catch (e) { failed.push(label + "加载失败：" + errMsg(e)); }
      }));
      if (seq === metaSeq && failed.length) alert(failed.join("；"));
    }

    function acceptFiles(files, label) {
      let list = Array.from(files || []);
      const problems = [];
      if (list.length > MAX_PAIRS) {
        problems.push(label + "数量 " + list.length + " 超过上限 " + MAX_PAIRS + "，已拒绝多出的 " + (list.length - MAX_PAIRS) + " 个");
        list = list.slice(0, MAX_PAIRS);
      }
      const kept = [];
      for (const f of list) {
        if (f.size > MAX_SINGLE_BYTES) problems.push("文件 " + f.name + " 大小 " + fmtMB(f.size) + " 超过单文件上限 " + fmtMB(MAX_SINGLE_BYTES) + "，已拒绝");
        else kept.push(f);
      }
      if (problems.length) alert(problems.join("\n"));
      return kept;
    }
    function onJsonFileChange(e) { jsonFiles.value = acceptFiles(e.target.files, "JSON 文件"); matchFiles(); }
    function onReportFileChange(e) { reportFiles.value = acceptFiles(e.target.files, "报告文件"); matchFiles(); }

    function matchFiles() {
      const jsonGroups = {}, fileGroups = {};
      for (const f of jsonFiles.value) (jsonGroups[getBaseName(f.name)] = jsonGroups[getBaseName(f.name)] || []).push(f);
      for (const f of reportFiles.value) (fileGroups[getBaseName(f.name)] = fileGroups[getBaseName(f.name)] || []).push(f);
      const pairs = [], warnings = [], blocking = [];
      for (const name of new Set([...Object.keys(jsonGroups), ...Object.keys(fileGroups)])) {
        const jsons = jsonGroups[name] || [], reports = fileGroups[name] || [];
        if (jsons.length > 1) blocking.push("同名冲突：" + name + " 有多个 JSON 文件（" + jsons.map(f => f.name).join("、") + "），请只保留一个");
        if (reports.length > 1) blocking.push("同名冲突：" + name + " 有多个报告文件（" + reports.map(f => f.name).join("、") + "），请只保留一个");
        if (jsons.length === 1 && reports.length === 1) pairs.push({ name, json: jsons[0], reportFile: reports[0] });
        else if (jsons.length && !reports.length) warnings.push(name + ": 缺少对应的报告文件");
        else if (reports.length && !jsons.length) warnings.push(name + ": 缺少对应的JSON");
      }
      const totalBytes = [...jsonFiles.value, ...reportFiles.value].reduce((sum, f) => sum + f.size, 0);
      if (totalBytes > MAX_TOTAL_BYTES) blocking.push("文件总大小 " + fmtMB(totalBytes) + " 超过上限 " + fmtMB(MAX_TOTAL_BYTES) + "，请分批导入");
      if (pairs.length > MAX_PAIRS) blocking.push("配对数量 " + pairs.length + " 超过上限 " + MAX_PAIRS + "，请分批导入");
      filePairs.value = pairs;
      blockingError.value = blocking.join("；");
      uploadErrors.value = [...blocking, ...warnings];
    }
    function getBaseName(n) { const idx = n.lastIndexOf('.'); return idx > 0 ? n.substring(0, idx) : n; }
    function isImageFile(f) { return /\.(png|jpg|jpeg|gif|bmp|webp)$/i.test(f.name); }

    async function readFileAsBase64(file) {
      return new Promise((resolve, reject) => {
        const reader = new FileReader();
        reader.onload = () => resolve(reader.result);
        reader.onerror = () => reject(new Error("读取文件 " + file.name + " 失败"));
        reader.readAsDataURL(file);
      });
    }
    function formatJSON(data) {
      const text = JSON.stringify(data, null, 2) || "";
      const LIMIT = 20000;
      return text.length > LIMIT ? text.slice(0, LIMIT) + "\n…（预览已截断，共 " + text.length + " 字符）" : text;
    }
    function getNestedValue(data, path) {
      if (!path || !data) return '';
      let curr = data;
      for (const p of path.split('.')) {
        const m = p.match(/^(\w+)\[(\d+)\]$/);
        if (m) {
          const arr = curr && typeof curr === 'object' ? curr[m[1]] : null;
          const index = parseInt(m[2], 10);
          if (Array.isArray(arr) && index >= 0 && index < arr.length) { curr = arr[index]; continue; }
          return '';
        }
        if (curr && typeof curr === 'object' && p in curr) curr = curr[p];
        else return '';
      }
      return curr !== undefined && curr !== null ? String(curr) : '';
    }

    function revokeObjectUrls() {
      for (const url of objectUrls) URL.revokeObjectURL(url);
      objectUrls.clear();
    }
    // 不信任文件自报 MIME：仅按扩展名白名单用安全类型同源打开，其余一律强制下载
    function viewFile(report) {
      const entry = fileDataMap.value[report.file_name];
      const dataUrl = entry && (entry.dataUrl || entry);
      if (!dataUrl) { alert('文件数据未找到'); return; }
      const fileName = (entry && entry.name) || report.file_name;
      const ext = (fileName.split('.').pop() || "").toLowerCase();
      const SAFE_MIME = { pdf: "application/pdf", png: "image/png", jpg: "image/jpeg", jpeg: "image/jpeg", gif: "image/gif", webp: "image/webp", bmp: "image/bmp" };
      let bytes;
      try {
        const raw = dataUrl.includes(',') ? dataUrl.split(',')[1] : dataUrl;
        bytes = Uint8Array.from(atob(raw), c => c.charCodeAt(0));
      } catch (e) { alert("文件数据损坏，无法打开"); return; }
      const safeType = SAFE_MIME[ext];
      const blob = new Blob([bytes], { type: safeType || "application/octet-stream" });
      const url = URL.createObjectURL(blob);
      objectUrls.add(url);
      if (safeType) {
        const win = window.open(url, '_blank', 'noopener');
        if (!win) alert("浏览器拦截了新窗口，请允许弹窗后重试");
        setTimeout(() => { URL.revokeObjectURL(url); objectUrls.delete(url); }, 60000);
      } else {
        const a = document.createElement('a');
        a.href = url;
        a.download = fileName;
        document.body.appendChild(a);
        a.click();
        a.remove();
        setTimeout(() => { URL.revokeObjectURL(url); objectUrls.delete(url); }, 1000);
      }
    }
    function showJsonModal(report) { jsonModalData.value = report; jsonModalVisible.value = true; }
    function goToReports() { window.location.hash = 'reports'; }

    // 上传后把服务端预览与本地文件对应起来；日期统一规范化/拦截
    async function absorbPreview(r, seq) {
      const results = (r.data && Array.isArray(r.data.results)) ? r.data.results : [];
      const errors = (r.data && Array.isArray(r.data.errors)) ? r.data.errors : [];
      previewData.value = results;
      uploadErrors.value = errors;
      fileDataMap.value = {};
      selectedFileIndex.value = 0;
      for (const report of previewData.value) {
        const fp = filePairs.value.find(p => p.name === report.file_name);
        if (fp) fileDataMap.value[report.file_name] = { dataUrl: await readFileAsBase64(fp.reportFile), name: fp.reportFile.name };
        if (seq !== uploadSeq) return false;
        report._date_manual = false;
        const raw = mappings.value.sample_date
          ? getNestedValue(report.data, mappings.value.sample_date)
          : (report.sample_date || '');
        applyDate(report, raw);
      }
      return seq === uploadSeq;
    }
    function validateBeforeUpload() {
      if (blockingError.value) { alert(blockingError.value); return false; }
      if (!filePairs.value.length) { alert("没有配对成功的文件"); return false; }
      return true;
    }
    // 确认前复检日期，返回规范化后的 reports 或 null（已提示）
    function buildConfirmReports() {
      const bad = [];
      for (const r of previewData.value) {
        const n = normalizeDate(r.sample_date);
        if (r.sample_date_invalid || n.invalid) bad.push(r.file_name + "（日期格式无效：" + (r.sample_date_invalid || r.sample_date) + "）");
        else if (!n.value) bad.push(r.file_name + "（缺少采样日期）");
        else r.sample_date = n.value;
      }
      if (bad.length) { alert("以下报告日期有问题，请修正后再导入：\n" + bad.join("\n")); return null; }
      return previewData.value.map(r => {
        const entry = fileDataMap.value[r.file_name];
        return { file_name: r.file_name, data: r.data, pdf_data: entry ? (entry.dataUrl || entry) : undefined, sample_date: r.sample_date };
      });
    }

    function displayVal(v) { return (v && v !== 'null') ? v : '-'; }
    const PREVIEW_LIMIT = 5;
    const previewTotal = Vue.computed(() => {
      const report = previewData.value[selectedFileIndex.value];
      return report && report.items ? report.items.length : 0;
    });
    const previewSampleDate = Vue.computed(() => {
      const report = previewData.value[selectedFileIndex.value];
      if (!report) return '-';
      if (report.sample_date_invalid) return report.sample_date_invalid + '（日期格式无效）';
      return report.sample_date || '-';
    });
    const previewItems = Vue.computed(() => {
      const report = previewData.value[selectedFileIndex.value];
      if (!report || !report.items) return [];
      return report.items.slice(0, PREVIEW_LIMIT).map(item => {
        const refMin = mappings.value.ref_min ? getNestedValue(item, mappings.value.ref_min) : '';
        const refMax = mappings.value.ref_max ? getNestedValue(item, mappings.value.ref_max) : '';
        const refRange = mappings.value.ref_range ? getNestedValue(item, mappings.value.ref_range) : '';
        let ref = '-';
        if (refMin && refMin !== 'null' && refMax && refMax !== 'null') ref = `${refMin}-${refMax}`;
        else if (refMin && refMin !== 'null') ref = `${refMin}-`;
        else if (refMax && refMax !== 'null') ref = `-${refMax}`;
        else if (refRange && refRange !== 'null') ref = refRange;
        return {
          name: displayVal(getNestedValue(item, mappings.value.item_name)),
          value: displayVal(getNestedValue(item, mappings.value.item_value)),
          unit: displayVal(getNestedValue(item, mappings.value.item_unit)),
          category: displayVal(getNestedValue(item, mappings.value.item_category) || getNestedValue(report.data, mappings.value.item_category)),
          ref
        };
      });
    });

    // 映射改动只更新未手工修正过日期的报告
    Vue.watch(() => mappings.value.sample_date, (newPath) => {
      for (const report of previewData.value) {
        if (report._date_manual) continue;
        applyDate(report, getNestedValue(report.data, newPath));
      }
    });
    Vue.watch(() => mappings.value.items_path, (newPath) => {
      for (const report of previewData.value) report.items = extractItemsClient(report.data, newPath);
    });
    Vue.onMounted(loadMeta);
    Vue.onUnmounted(() => { uploadSeq++; metaSeq++; revokeObjectUrls(); _ctrl.abort(); });

    function extractItemsClient(data, itemsPath) {
      if (!itemsPath) {
        for (const v of Object.values(data || {})) {
          if (Array.isArray(v) && v.length > 0 && typeof v[0] === 'object' && v[0] !== null) return v;
        }
        return [data];
      }
      let curr = data;
      for (const p of itemsPath.split('.')) {
        const m = p.match(/^(\w+)\[(\d+)\]$/);
        if (m) {
          const arr = curr && typeof curr === 'object' ? curr[m[1]] : null;
          const index = parseInt(m[2], 10);
          if (Array.isArray(arr) && index >= 0 && index < arr.length) { curr = arr[index]; continue; }
          return [data];
        }
        if (curr && typeof curr === 'object' && p in curr) curr = curr[p];
        else return [data];
      }
      return Array.isArray(curr) ? curr : [curr];
    }

    async function uploadFiles() {
      if (uploading.value || importing.value) return;
      if (!validateBeforeUpload()) return;
      const seq = ++uploadSeq;
      uploading.value = true;
      try {
        const fd = new FormData();
        for (const p of filePairs.value) {
          fd.append('json_files', p.json);
          fd.append(isImageFile(p.reportFile) ? 'image_files' : 'pdf_files', p.reportFile);
        }
        const r = await api.uploadBatchFiles(fd);
        if (seq !== uploadSeq || !r) return;
        if (r.code !== 0) throw new Error(r.message || "上传失败");
        if (await absorbPreview(r, seq)) step.value = 3;
      } catch (err) { if (seq === uploadSeq) alert('上传失败: ' + errMsg(err)); }
      finally { if (seq === uploadSeq) uploading.value = false; }
    }

    async function confirmImport() {
      if (importing.value || uploading.value) return;
      const reports = buildConfirmReports();
      if (!reports) return;
      if (!confirm(`确认导入 ${previewData.value.length} 份报告?`)) return;
      importing.value = true;
      try {
        const r = await api.confirmBatchImport({
          subject_id: parseInt(form.value.subject_id),
          hospital_id: form.value.hospital_id ? parseInt(form.value.hospital_id) : null,
          mappings: mappings.value,
          reports
        });
        if (!r) return;
        if (r.code !== 0) throw new Error(r.message || "导入失败");
        importResult.value = r.data || { success_count: 0, fail_count: 0 };
        step.value = 5;
      } catch (err) { alert('导入失败: ' + errMsg(err)); }
      finally { importing.value = false; }
    }

    function reset() {
      uploadSeq++;
      revokeObjectUrls();
      step.value = 1;
      form.value = { subject_id: currentSubjectId && currentSubjectId.value ? currentSubjectId.value : '', hospital_id: '' };
      jsonFiles.value = []; reportFiles.value = []; filePairs.value = [];
      uploadErrors.value = []; blockingError.value = "";
      previewData.value = []; fileDataMap.value = {};
      importResult.value = { success_count: 0, fail_count: 0 };
      selectedFileIndex.value = 0;
    }

    return {
      step, subjects, hospitals, form,
      filePairs, uploadErrors, blockingError, previewData, previewItems, previewTotal, previewSampleDate,
      uploading, importing, importResult, mappings,
      selectedFileIndex, jsonModalVisible, jsonModalData, hasEmptyDates, hasInvalidDates,
      onJsonFileChange, onReportFileChange, uploadFiles, onDateChange,
      confirmImport, reset, goToReports, formatJSON,
      showJsonModal, viewFile
    };
  }
});
