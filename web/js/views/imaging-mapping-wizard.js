// imaging-mapping-wizard.js — 影像报告字段映射三步向导
// Step 1: 可视化预览 + 自动高亮（显示OCR块，颜色标记当前关键词匹配）
// Step 2: 字段级映射调整（字段卡片 + 点击高亮 + 拖拽分配）
// Step 3: 确认并保存（预览 + 提交）

const ImagingMappingWizard = Vue.defineComponent({
  name: "ImagingMappingWizard",
  props: {
    visible: { type: Boolean, default: false },
    reportId: { type: [Number, String], default: null },
    hospitalId: { type: [Number, String], default: null },
    reportImageUrl: { type: String, default: "" },
    filePath: { type: String, default: "" },
  },
  emits: ["close", "done"],

  template: `
<teleport to="body">
<div v-if="visible"
     class="fixed inset-0 z-[200] flex items-center justify-center bg-black/60"
     @mousedown.self="$emit('close')">
  <!-- 隐藏图片加载器 -->
  <img v-if="!isPdf"
       ref="sourceImgRef"
       :src="reportImageUrl"
       @load="onSourceImageLoad"
       @error="onSourceImageError"
       style="display:none;position:absolute;pointer-events:none;">
  <div class="bg-white rounded-xl shadow-2xl flex flex-col overflow-hidden"
       style="width:96vw;height:92vh;max-width:1400px;">

    <!-- ── 顶栏：步骤指示器 ── -->
    <div class="flex items-center justify-between px-6 py-3 border-b bg-white shrink-0">
      <div class="flex items-center gap-1">
        <template v-for="(s, i) in steps" :key="i">
          <div :class="['flex items-center gap-1.5 px-3 py-1 rounded-full text-sm font-medium transition-all',
            step > i+1  ? 'bg-green-100 text-green-700' :
            step === i+1 ? 'bg-blue-600 text-white shadow' :
                           'bg-slate-100 text-slate-400']">
            <span v-if="step > i+1" class="text-xs">✓</span>
            <span v-else class="text-xs font-bold">{{i+1}}</span>
            <span>{{s}}</span>
          </div>
          <div v-if="i < steps.length-1"
               :class="['w-6 h-0.5 transition-colors', step > i+1 ? 'bg-green-400' : 'bg-slate-200']">
          </div>
        </template>
      </div>
      <button @click="$emit('close')"
              class="text-slate-400 hover:text-slate-700 text-xl w-8 h-8 flex items-center justify-center rounded hover:bg-slate-100">
        ✕
      </button>
    </div>

    <!-- 错误提示条（图片/PDF 加载失败、OCR 数据加载失败等） -->
    <div v-if="imageError || loadError"
         class="px-6 py-2 bg-red-50 border-b border-red-200 text-sm text-red-700 shrink-0">
      ⚠ {{ loadError || imageError }}
    </div>

    <!-- ════ STEP 1：可视化预览 + 自动高亮 ════ -->
    <div v-if="step===1" class="flex flex-1 min-h-0">
      <!-- 左侧：Canvas 预览 -->
      <div :class="['flex-1 relative', isPdf ? 'bg-slate-100' : 'bg-slate-800']"
           ref="canvasWrapRef"
           style="overflow:hidden;">
        <canvas ref="canvasRef"
                style="position:absolute;inset:0;cursor:default;touch-action:none;"
                @click="onCanvasClick($event, 1)"
                @wheel="onWheel"
                @mousedown="onMouseDown($event, 1)"
                @mousemove="onMouseMove"
                @mouseup="onMouseUp"
                @mouseleave="onMouseUp"
                @touchstart="onTouchStart($event, 1)"
                @touchmove="onTouchMove"
                @touchend="onTouchEnd($event, 1)"
                @touchcancel="onTouchEnd($event, 1)"></canvas>
        <!-- 缩放级别指示 -->
        <div class="absolute bottom-2 right-2 text-white/60 text-xs bg-black/40 px-2 py-1 rounded select-none">
          {{ (zoomLevel * 100).toFixed(0) }}%
        </div>
        <!-- 加载中覆盖层 -->
        <div v-if="blocksLoading || pdfLoading"
             style="position:absolute;inset:0;display:flex;align-items:center;justify-content:center;z-index:5;"
             class="text-white/70 text-sm bg-slate-800/90">
          {{ pdfLoading ? '正在渲染 PDF…' : '正在加载图像和OCR数据…' }}
        </div>
      </div>

      <!-- 右侧：OCR 块列表 + 图例 -->
      <div class="w-80 shrink-0 flex flex-col border-l bg-white">
        <!-- 图例 -->
        <div class="p-4 border-b">
          <h3 class="text-sm font-semibold mb-2">字段颜色图例</h3>
          <div class="space-y-1.5">
            <div v-for="(color, field) in fieldColors" :key="field" class="flex items-center gap-2">
              <div class="w-4 h-4 rounded" :style="{background: color}"></div>
              <span class="text-xs">{{getFieldLabel(field)}}</span>
            </div>
          </div>
        </div>

        <!-- OCR 块列表 -->
        <div class="flex-1 overflow-y-auto p-4">
          <h3 class="text-sm font-semibold mb-2">OCR 识别块 ({{ocrBlocks.length}})</h3>
          <div v-for="(block, idx) in ocrBlocks" :key="idx"
               class="p-2 mb-1 rounded text-xs cursor-pointer transition-all"
               :class="{'ring-2 ring-blue-500': selectedBlockIdx === idx}"
               :style="{background: getBlockColor(block, idx)}"
               @click="selectBlock(idx)">
            <div class="font-medium truncate">{{block.text}}</div>
            <div class="text-slate-500 mt-0.5">置信度: {{Math.round(block.confidence)}}%</div>
          </div>
          <div v-if="!ocrBlocks.length" class="text-center text-slate-400 py-8">
            暂无 OCR 数据
          </div>
        </div>

        <!-- 底部操作 -->
        <div class="p-4 border-t bg-slate-50">
          <button @click="goStep2"
                  :disabled="!ocrBlocks.length"
                  class="w-full px-4 py-2.5 bg-blue-600 text-white rounded-lg text-sm font-medium hover:bg-blue-700 disabled:opacity-50 disabled:cursor-not-allowed">
            下一步：调整映射 →
          </button>
        </div>
      </div>
    </div>

    <!-- ════ STEP 2：字段级映射调整 ════ -->
    <div v-if="step===2" class="flex flex-1 min-h-0">
      <!-- 左侧：字段卡片 -->
      <div class="w-96 shrink-0 flex flex-col border-r bg-slate-50">
        <div class="p-4 border-b bg-white">
          <h3 class="text-sm font-semibold">字段映射</h3>
          <p class="text-xs text-slate-500 mt-1">点击字段高亮对应 OCR 块，或拖拽 OCR 块到字段</p>
        </div>
        <div class="flex-1 overflow-y-auto p-4 space-y-3">
          <div v-for="field in fieldList" :key="field.key"
               class="bg-white rounded-lg border p-3 cursor-pointer transition-all"
               :class="{'ring-2 ring-blue-500 shadow': activeField === field.key, 'bg-blue-50': isDraggingOver === field.key}"
               @click="selectField(field.key)"
               @dragover.prevent="onDragOver(field.key)"
               @dragleave="onDragLeave(field.key)"
               @drop="onDrop(field.key, $event)">
            <div class="flex items-center justify-between mb-2">
              <span class="text-sm font-medium">{{field.label}}</span>
              <span class="text-xs px-2 py-0.5 rounded"
                    :style="{background: fieldColors[field.key] + '20', color: fieldColors[field.key]}">
                {{getFieldBlockCount(field.key)}} 块
              </span>
            </div>

            <!-- 编辑模式 -->
            <div v-if="editingField === field.key" class="mt-2">
              <textarea v-model="editDraft"
                        class="w-full p-2 text-xs border rounded resize-none"
                        rows="3"
                        @keydown.escape="cancelFieldEdit"
                        autofocus></textarea>
              <div class="flex gap-2 mt-2">
                <button @click.stop="saveFieldEdit(field.key)"
                        class="px-2 py-1 bg-blue-600 text-white text-xs rounded hover:bg-blue-700">
                  保存
                </button>
                <button @click.stop="cancelFieldEdit"
                        class="px-2 py-1 border text-xs rounded hover:bg-slate-50">
                  取消
                </button>
              </div>
            </div>

            <!-- 非编辑模式 -->
            <div v-else>
              <div class="text-xs text-slate-600 line-clamp-3 whitespace-pre-wrap mb-2"
                   style="max-height: 4.5rem; overflow: hidden;">
                {{getFieldValue(field.key) || '未分配'}}
              </div>

              <!-- 已分配的 OCR 块列表（可移除） -->
              <div v-if="fieldMappings[field.key] && fieldMappings[field.key].length > 0" class="space-y-1">
                <div v-for="idx in fieldMappings[field.key]" :key="idx"
                     class="flex items-center justify-between text-xs px-2 py-1 rounded"
                     :style="{background: fieldColors[field.key] + '10'}">
                  <span class="truncate flex-1">{{ocrBlocks[idx]?.text || ''}}</span>
                  <button @click.stop="removeBlockFromField(field.key, idx)"
                          class="ml-2 text-red-500 hover:text-red-700 shrink-0"
                          title="移除此块">
                    ✕
                  </button>
                </div>
              </div>

              <!-- 编辑按钮 -->
              <button v-if="activeField === field.key && !editingField"
                      @click.stop="startFieldEdit(field.key)"
                      class="mt-2 text-xs text-blue-600 hover:text-blue-800">
                ✎ 编辑内容
              </button>
            </div>
          </div>
        </div>
      </div>

      <!-- 右侧：Canvas 预览 + OCR 块 -->
      <div class="flex-1 flex flex-col min-h-0">
        <!-- Canvas 区域 -->
        <div :class="['flex-1 relative', isPdf ? 'bg-slate-100' : 'bg-slate-800']"
             ref="canvasWrapRef2"
             style="overflow:hidden;">
          <canvas ref="canvasRef2"
                  style="position:absolute;inset:0;cursor:default;touch-action:none;"
                  @click="onCanvasClick($event, 2)"
                  @wheel="onWheel"
                  @mousedown="onMouseDown($event, 2)"
                  @mousemove="onMouseMove"
                  @mouseup="onMouseUp"
                  @mouseleave="onMouseUp"
                  @touchstart="onTouchStart($event, 2)"
                  @touchmove="onTouchMove"
                  @touchend="onTouchEnd($event, 2)"
                  @touchcancel="onTouchEnd($event, 2)"></canvas>
          <!-- 缩放级别指示 -->
          <div class="absolute bottom-2 right-2 text-white/60 text-xs bg-black/40 px-2 py-1 rounded select-none">
            {{ (zoomLevel * 100).toFixed(0) }}%
          </div>
        </div>
        <!-- 底部 OCR 块列表（可拖拽） -->
        <div class="h-48 border-t bg-white overflow-y-auto p-3">
          <h4 class="text-xs font-medium text-slate-500 mb-2">OCR 块列表（拖拽到左侧字段）</h4>
          <div class="flex flex-wrap gap-2">
            <div v-for="(block, idx) in ocrBlocks" :key="idx"
                 draggable="true"
                 @dragstart="onDragStart(idx, $event)"
                 class="px-2 py-1 rounded text-xs cursor-grab active:cursor-grabbing transition-all"
                 :style="{background: getBlockColor(block, idx)}"
                 :title="block.text">
              {{block.text.substring(0, 20)}}{{block.text.length > 20 ? '...' : ''}}
            </div>
          </div>
        </div>
      </div>
    </div>

    <!-- ═══ STEP 3：确认并保存 ════ -->
    <div v-if="step===3" class="flex flex-1 min-h-0 flex-col">
      <div class="flex-1 overflow-y-auto p-6">
        <h3 class="text-lg font-semibold mb-4">确认映射结果</h3>
        <div class="grid grid-cols-2 gap-4">
          <div v-for="field in fieldList" :key="field.key" class="bg-slate-50 rounded-lg p-4">
            <div class="flex items-center gap-2 mb-2">
              <div class="w-3 h-3 rounded" :style="{background: fieldColors[field.key]}"></div>
              <span class="text-sm font-medium">{{field.label}}</span>
            </div>
            <div class="text-sm text-slate-700 whitespace-pre-wrap">{{getFieldValue(field.key) || '—'}}</div>
          </div>
        </div>
      </div>
      <div class="px-6 py-4 border-t bg-slate-50 flex items-center justify-between">
        <div class="flex items-center gap-2">
          <label class="flex items-center gap-2 text-sm cursor-pointer">
            <input type="checkbox" v-model="saveAsTemplate" class="rounded">
            保存为医院模板（同医院报告自动应用）
          </label>
        </div>
        <div class="flex gap-3">
          <button @click="step=2" :disabled="isSaving"
                  class="px-4 py-2 border rounded-lg text-sm hover:bg-slate-100 disabled:opacity-40">
            ← 返回调整
          </button>
          <button @click="doApplyAndFinish" :disabled="isSaving"
                  class="px-6 py-2 bg-blue-600 text-white rounded-lg text-sm font-medium hover:bg-blue-700 disabled:opacity-40">
            {{ isSaving ? '保存中…' : '确认并保存' }}
          </button>
        </div>
      </div>
    </div>

    <!-- ── 底栏：导航按钮 ── -->
    <div class="flex items-center justify-between px-6 py-3 border-t bg-white shrink-0">
      <button v-if="step > 1" @click="step--" :disabled="isSaving"
              class="px-4 py-2 border rounded-lg text-sm hover:bg-slate-100 disabled:opacity-40">
        ← 上一步
      </button>
      <div v-else></div>
      <div class="flex items-center gap-2">
        <button v-if="step < 3" @click="step++" :disabled="isSaving"
                class="px-4 py-2 bg-blue-600 text-white rounded-lg text-sm font-medium hover:bg-blue-700 disabled:opacity-40">
          下一步 →
        </button>
      </div>
    </div>

  </div>
</div>
</teleport>`,

  setup(props, { emit }) {
    const steps = ["预览高亮", "字段映射", "确认保存"];
    const step = Vue.ref(1);

    // OCR 数据
    const ocrBlocks = Vue.ref([]);
    const blocksLoading = Vue.ref(false);
    const pdfLoading = Vue.ref(false);
    const isSaving = Vue.ref(false);
    const imageError = Vue.ref("");
    const loadError = Vue.ref("");
    const isPdf = Vue.computed(() =>
      (props.filePath || "").toLowerCase().endsWith(".pdf"),
    );
    // 请求序号：关/开、切换报告时递增，旧异步响应凭此作废
    let loadSeq = 0;
    // api 约定：HTTP 错误或 code!==0 抛 Error，AbortError 返回 null；
    // 这里兜底校验，null / code!==0 一律按失败处理。
    function ensureOk(r, fallback) {
      if (!r) throw new Error(fallback || "请求无响应（可能已取消）");
      if (r.code !== undefined && r.code !== 0)
        throw new Error(r.message || fallback || "请求失败");
      return r;
    }
    function isStale(seq, reportId) {
      return seq !== loadSeq || String(props.reportId) !== String(reportId);
    }
    function destroyPdf() {
      if (pdfRenderTask) {
        try { pdfRenderTask.cancel(); } catch (e) { /* 忽略 */ }
        pdfRenderTask = null;
      }
      if (pdfDoc) {
        try { pdfDoc.destroy(); } catch (e) { /* 忽略重复销毁 */ }
        pdfDoc = null;
      }
      pdfPage = null;
      pdfBgCanvas = null;
    }

    // Canvas 引用
    const canvasRef = Vue.ref(null);
    const canvasWrapRef = Vue.ref(null);
    const sourceImgRef = Vue.ref(null);
    const canvasRef2 = Vue.ref(null);
    const canvasWrapRef2 = Vue.ref(null);

    // pdf.js 状态（PDF 模式专用）
    let pdfDoc = null;
    let pdfPage = null;
    let pdfBgCanvas = null;
    let pdfRenderTask = null;
    let loadedImage = null;
    let imgNaturalW = 0, imgNaturalH = 0;
    let canvasScale = 1;
    let canvasOffX = 0, canvasOffY = 0;
    // 缩放状态
    const zoomLevel = Vue.ref(1);
    let isPanning = false;
    let panOffsetX = 0, panOffsetY = 0;
    let lastMouseX = 0, lastMouseY = 0;
    let panStartX = 0, panStartY = 0, panMoved = false;
    // 每块 canvas 最近一次渲染的变换参数，点击坐标逆变换时按画布取用，
    // 避免 Step1/Step2 尺寸不同时用错 offset/scale。
    const renderInfo = new Map(); // canvas element -> {w,h,offX,offY,scale}

    // 字段定义
    const fieldList = [
      { key: "exam_item_name", label: "检查项目" },
      { key: "inspect_no", label: "检查号" },
      { key: "sample_date", label: "检查日期" },
      { key: "exam_site", label: "检查部位" },
      { key: "exam_description", label: "影像表现" },
      { key: "diagnosis_result", label: "诊断结论" },
    ];

    // 字段颜色
    const fieldColors = {
      exam_item_name: "#3B82F6",    // 蓝色
      inspect_no: "#10B981",        // 绿色
      sample_date: "#8B5CF6",       // 紫色
      exam_site: "#EF4444",         // 红色
      exam_description: "#EC4899",  // 粉色
      diagnosis_result: "#F97316",  // 橙色
    };

    // 映射配置：field -> [block indices]
    const fieldMappings = Vue.ref({});
    // 已确认的手动编辑值：有此 key 即表示手动覆盖（含空字符串=已清空），
    // 无 key 才回退到映射 OCR 块文本。编辑中的内容只放在 editDraft 副本里，
    // 取消编辑丢弃副本，原值自然还原。
    const fieldEditValues = Vue.ref({});
    const editDraft = Vue.ref("");
    const editingField = Vue.ref(null);
    const activeField = Vue.ref(null);
    const selectedBlockIdx = Vue.ref(-1);

    // 模板保存
    const saveAsTemplate = Vue.ref(false);

    // 初始化：加载 OCR 数据
    Vue.onMounted(() => {
      window.addEventListener("resize", onWindowResize);
      if (props.visible && props.reportId) {
        resetWizardState();
        loadOCRBlocks();
      }
    });

    Vue.onUnmounted(() => {
      window.removeEventListener("resize", onWindowResize);
      if (resizeRaf) cancelAnimationFrame(resizeRaf);
      loadSeq++;
      destroyPdf();
    });

    Vue.watch(() => props.visible, (val) => {
      if (val && props.reportId) {
        resetWizardState();
        loadOCRBlocks();
      } else if (!val) {
        // 关闭：作废在途请求并销毁 PDF，旧响应不得回写
        loadSeq++;
        destroyPdf();
        isPanning = false;
        blocksLoading.value = false;
        pdfLoading.value = false;
      }
    });

    // 打开状态下切换到另一份报告：同样重置并重新加载
    Vue.watch(() => props.reportId, () => {
      if (props.visible && props.reportId) {
        resetWizardState();
        loadOCRBlocks();
      }
    });

    let resizeRaf = 0;
    function onWindowResize() {
      if (!props.visible || resizeRaf) return;
      resizeRaf = requestAnimationFrame(() => {
        resizeRaf = 0;
        if (!props.visible) return;
        renderCurrentCanvas();
      });
    }
    function renderCurrentCanvas() {
      if (step.value === 1) renderCanvas(canvasRef.value, canvasWrapRef.value);
      else if (step.value === 2) renderCanvas(canvasRef2.value, canvasWrapRef2.value);
    }

    function resetWizardState() {
      loadSeq++;
      destroyPdf();
      step.value = 1;
      ocrBlocks.value = [];
      fieldMappings.value = {};
      fieldEditValues.value = {};
      editDraft.value = "";
      editingField.value = null;
      activeField.value = null;
      selectedBlockIdx.value = -1;
      saveAsTemplate.value = false;
      imageError.value = "";
      loadError.value = "";
      zoomLevel.value = 1;
      panOffsetX = 0;
      panOffsetY = 0;
      isPanning = false;
      panMoved = false;
      loadedImage = null;
      imgNaturalW = 0;
      imgNaturalH = 0;
      canvasScale = 1;
      canvasOffX = 0;
      canvasOffY = 0;
      renderInfo.clear();
    }

    async function loadOCRBlocks() {
      const reportId = props.reportId;
      if (!reportId) return;
      const seq = ++loadSeq;
      blocksLoading.value = true;
      loadError.value = "";
      try {
        const r = ensureOk(
          await api.getImagingOCRBlocks(reportId),
          "加载 OCR 数据失败",
        );
        if (isStale(seq, reportId)) return; // 旧响应不覆盖新报告
        ocrBlocks.value = (r.data && r.data.blocks) || [];
        // 尝试加载医院模板（内部做结构校验，套用成功返回 true）
        let templateApplied = false;
        if (props.hospitalId) {
          templateApplied = await loadHospitalTemplate(seq, reportId);
          if (isStale(seq, reportId)) return;
        }
        // 模板未套用（无模板/结构不一致且用户取消）时自动关键词匹配
        if (!templateApplied) autoMapFields();
      } catch (e) {
        if (isStale(seq, reportId)) return;
        loadError.value = "加载 OCR 数据失败：" + (e.message || e);
        return;
      } finally {
        if (!isStale(seq, reportId)) blocksLoading.value = false;
      }

      // PDF 模式：加载 PDF 背景
      if (isPdf.value && ocrBlocks.value.length > 0) {
        pdfLoading.value = true;
        try {
          await loadPdfBackground(seq, reportId);
        } finally {
          if (!isStale(seq, reportId)) {
            pdfLoading.value = false;
            Vue.nextTick(renderCurrentCanvas);
          }
        }
      } else {
        Vue.nextTick(renderCurrentCanvas);
      }
    }

    // 自动关键词匹配
    function autoMapFields() {
      const keywords = {
        exam_item_name: [/检查项目/, /检查名称/],
        inspect_no: [/检查号/, /报告编号/, /编号/],
        sample_date: [/检查日期/, /报告日期/, /日期/],
        exam_site: [/检查部位/, /部位/],
        exam_description: [/影像表现/, /所见/, /描述/],
        diagnosis_result: [/诊断结论/, /印象/, /诊断意见/],
      };

      const mappings = {};
      ocrBlocks.value.forEach((block, idx) => {
        const text = block.text.toLowerCase();
        for (const [field, patterns] of Object.entries(keywords)) {
          if (patterns.some(p => p.test(text))) {
            if (!mappings[field]) mappings[field] = [];
            mappings[field].push(idx);
            break;
          }
        }
      });

      fieldMappings.value = mappings;
    }

    // 字段操作
    function getFieldLabel(key) {
      return fieldList.find(f => f.key === key)?.label || key;
    }

    function getFieldValue(key) {
      // 有手动编辑记录（含清空后的空字符串）时以编辑值为准，
      // 空值不回退 OCR 原文，否则字段永远清不掉。
      if (Object.prototype.hasOwnProperty.call(fieldEditValues.value, key)) {
        return fieldEditValues.value[key] ?? "";
      }
      // 否则使用映射的 OCR 块内容
      const indices = fieldMappings.value[key] || [];
      if (!indices.length) return "";
      const texts = indices
        .filter(idx => idx >= 0 && idx < ocrBlocks.value.length)
        .map(idx => ocrBlocks.value[idx].text)
        .filter(Boolean);
      return texts.join("\n");
    }

    function getFieldBlockCount(key) {
      return (fieldMappings.value[key] || []).length;
    }

    function getBlockColor(block, idx) {
      // 查找该块属于哪个字段
      for (const [field, indices] of Object.entries(fieldMappings.value)) {
        if (indices.includes(idx)) {
          return fieldColors[field] + "0D"; // 5% 透明度（十六进制 0D ≈ 5%）
        }
      }
      return "#E2E8F0"; // 默认灰色
    }

    function getBlockField(idx) {
      for (const [field, indices] of Object.entries(fieldMappings.value)) {
        if (indices.includes(idx)) return field;
      }
      return "";
    }

    // 模板按 OCR 块下标套用，跨报告时必须校验结构：
    // 保存模板时在 field_mappings 里附带 __block_count__（源报告块数，
    // 后端原样保存该 map、解析时跳过未知字段）；旧模板无此标记时
    // 退化为下标范围 + 字段名校验。不一致时警告并要求确认，
    // 用户取消则不套用、改走自动关键词匹配。返回是否已套用。
    async function loadHospitalTemplate(seq, reportId) {
      let data;
      try {
        const r = ensureOk(
          await api.getImagingMappingTemplate(props.hospitalId),
          "加载医院模板失败",
        );
        data = r.data;
      } catch (e) {
        if (isStale(seq, reportId)) return false;
        // 模板加载失败不阻断向导，但要让用户知道（改用自动匹配）
        loadError.value =
          "医院模板加载失败（" + (e.message || e) + "），已改用自动关键词匹配。";
        return false;
      }
      if (isStale(seq, reportId)) return false;
      if (!data || !data.field_mappings) return false; // 无模板

      const raw = data.field_mappings;
      const knownFields = new Set(fieldList.map((f) => f.key));
      const problems = [];
      const cleaned = {};
      let mappedCount = 0;
      const tplBlockCount =
        Array.isArray(raw.__block_count__) && raw.__block_count__.length
          ? raw.__block_count__[0]
          : null;
      if (tplBlockCount !== null && tplBlockCount !== ocrBlocks.value.length) {
        problems.push(
          "模板源报告有 " + tplBlockCount + " 个 OCR 块，当前报告有 " +
          ocrBlocks.value.length + " 个",
        );
      }
      for (const [field, indices] of Object.entries(raw)) {
        if (field === "__block_count__") continue;
        if (!knownFields.has(field)) {
          problems.push("模板含未知字段「" + field + "」");
          continue;
        }
        if (!Array.isArray(indices)) {
          problems.push("字段「" + getFieldLabel(field) + "」的映射格式异常");
          continue;
        }
        const valid = [];
        let dropped = 0;
        for (const idx of indices) {
          if (Number.isInteger(idx) && idx >= 0 && idx < ocrBlocks.value.length) {
            if (!valid.includes(idx)) valid.push(idx);
          } else {
            dropped++;
          }
        }
        if (dropped > 0) {
          problems.push(
            "字段「" + getFieldLabel(field) + "」有 " + dropped +
            " 个块下标超出当前报告范围",
          );
        }
        if (valid.length) {
          cleaned[field] = valid;
          mappedCount += valid.length;
        }
      }
      if (mappedCount === 0) {
        if (problems.length) {
          loadError.value =
            "医院模板与当前报告结构不一致（" + problems.join("；") +
            "），未自动套用，已改用自动关键词匹配。";
        }
        return false;
      }
      if (problems.length) {
        const ok = confirm(
          "医院模板与当前报告结构不一致：\n· " + problems.join("\n· ") +
          "\n\n模板按 OCR 块下标套用，结构不同可能导致字段错位。" +
          "\n仍要套用模板吗？取消将改用自动关键词匹配。",
        );
        if (!ok) return false;
      }
      fieldMappings.value = cleaned;
      return true;
    }

    async function loadPdfBackground(seq, reportId) {
      const url = props.reportImageUrl;
      let doc = null;
      try {
        doc = await pdfjsLib.getDocument(url).promise;
        if (isStale(seq, reportId)) {
          try { doc.destroy(); } catch (e) { /* 忽略 */ }
          return;
        }
        destroyPdf();
        pdfDoc = doc;
        doc = null;
        pdfPage = await pdfDoc.getPage(1);
        if (isStale(seq, reportId)) return;
        await renderPdfToBackground(seq, reportId);
        if (!isStale(seq, reportId)) imageError.value = "";
      } catch (e) {
        if (doc) { try { doc.destroy(); } catch (err) { /* 忽略 */ } }
        if (isStale(seq, reportId)) return;
        imageError.value = "PDF 渲染失败，已切换为 OCR 块分布图显示。";
        pdfPage = null;
        pdfBgCanvas = null;
      }
    }

    async function renderPdfToBackground(seq, reportId) {
      if (!pdfPage || ocrBlocks.value.length === 0) return;
      if (pdfRenderTask) {
        try { pdfRenderTask.cancel(); } catch (e) { /* 忽略 */ }
        pdfRenderTask = null;
      }

      const bbox = computeOcrBbox();
      const viewport = pdfPage.getViewport({ scale: 1 });
      const renderScale = bbox.w / viewport.width;
      const scaledViewport = pdfPage.getViewport({ scale: renderScale });

      pdfBgCanvas = document.createElement("canvas");
      pdfBgCanvas.width = Math.ceil(scaledViewport.width);
      pdfBgCanvas.height = Math.ceil(scaledViewport.height);

      const bgCtx = pdfBgCanvas.getContext("2d");
      bgCtx.fillStyle = "#ffffff";
      bgCtx.fillRect(0, 0, pdfBgCanvas.width, pdfBgCanvas.height);

      const task = pdfPage.render({
        canvasContext: bgCtx,
        viewport: scaledViewport,
        background: "#ffffff",
      });
      pdfRenderTask = task;
      await task.promise;
      if (pdfRenderTask === task) pdfRenderTask = null;
      if (seq !== undefined && isStale(seq, reportId)) pdfBgCanvas = null;
    }

    function selectBlock(idx) {
      selectedBlockIdx.value = idx;
      Vue.nextTick(() => {
        renderCanvas(canvasRef.value, canvasWrapRef.value);
        renderCanvas(canvasRef2.value, canvasWrapRef2.value);
      });
    }

    function selectField(key) {
      activeField.value = key;
      // 高亮对应 OCR 块
      selectedBlockIdx.value = -1;
      Vue.nextTick(() => {
        renderCanvas(canvasRef.value, canvasWrapRef.value);
        renderCanvas(canvasRef2.value, canvasWrapRef2.value);
      });
    }

    function startFieldEdit(key) {
      // 编辑副本：只动 editDraft，不碰已确认值，取消即可还原原值
      editDraft.value = getFieldValue(key);
      editingField.value = key;
    }

    function saveFieldEdit(key) {
      // 确认编辑：写入手动覆盖值，空字符串也保留（表示已清空）
      fieldEditValues.value = { ...fieldEditValues.value, [key]: editDraft.value };
      editingField.value = null;
      editDraft.value = "";
    }

    function cancelFieldEdit() {
      // 丢弃副本，fieldEditValues 未被改动，显示自动还原为原值
      editingField.value = null;
      editDraft.value = "";
    }

    // 手动增删映射块时，该字段改以 OCR 块文本为准，清除手动覆盖，
    // 否则界面值与映射不一致、增删块看似无效。
    function clearManualOverride(key) {
      if (Object.prototype.hasOwnProperty.call(fieldEditValues.value, key)) {
        const next = { ...fieldEditValues.value };
        delete next[key];
        fieldEditValues.value = next;
      }
    }

    // 拖拽状态
    const isDraggingOver = Vue.ref(null);

    // 拖拽（从 OCR 块列表到字段卡片）
    function onDragStart(idx, event) {
      if (event && event.dataTransfer) {
        event.dataTransfer.setData("text/plain", String(idx));
      }
    }

    function onDragOver(fieldKey) {
      isDraggingOver.value = fieldKey;
    }

    function onDragLeave(fieldKey) {
      isDraggingOver.value = null;
    }

    function onDrop(fieldKey, event) {
      event.preventDefault();
      isDraggingOver.value = null;
      const idx = parseInt(event.dataTransfer.getData("text/plain"));
      if (isNaN(idx) || idx < 0 || idx >= ocrBlocks.value.length) return;

      // 将 OCR 块添加到字段
      if (!fieldMappings.value[fieldKey]) {
        fieldMappings.value[fieldKey] = [];
      }
      if (!fieldMappings.value[fieldKey].includes(idx)) {
        fieldMappings.value[fieldKey].push(idx);
        clearManualOverride(fieldKey);
      }

      // 重新渲染 Canvas
      Vue.nextTick(() => {
        renderCanvas(canvasRef.value, canvasWrapRef.value);
        renderCanvas(canvasRef2.value, canvasWrapRef2.value);
      });
    }

    function removeBlockFromField(fieldKey, blockIdx) {
      if (!fieldMappings.value[fieldKey]) return;
      fieldMappings.value[fieldKey] = fieldMappings.value[fieldKey].filter(idx => idx !== blockIdx);
      clearManualOverride(fieldKey);
      // 如果字段没有块了，删除该字段
      if (fieldMappings.value[fieldKey].length === 0) {
        delete fieldMappings.value[fieldKey];
      }
      // 重新渲染 Canvas
      Vue.nextTick(() => {
        renderCanvas(canvasRef.value, canvasWrapRef.value);
        renderCanvas(canvasRef2.value, canvasWrapRef2.value);
      });
    }

    // 计算 OCR 块的包围盒（用于 PDF 背景缩放）
    function computeOcrBbox() {
      let minX = Infinity, minY = Infinity, maxX = -Infinity, maxY = -Infinity;
      for (const b of ocrBlocks.value) {
        const x1 = b.has_position ? b.left : b.left - b.width / 2;
        const y1 = b.has_position ? b.top : b.top - b.height / 2;
        const x2 = b.has_position ? b.left + b.width : b.left + b.width / 2;
        const y2 = b.has_position ? b.top + b.height : b.top + b.height / 2;
        if (x1 < minX) minX = x1;
        if (y1 < minY) minY = y1;
        if (x2 > maxX) maxX = x2;
        if (y2 > maxY) maxY = y2;
      }
      return { minX, minY, maxX, maxY,
        w: (maxX - minX) || 1, h: (maxY - minY) || 1 };
    }

    // Canvas 渲染（支持缩放和平移）
    function renderCanvas(canvas, wrapRef, retry) {
      if (!canvas || !wrapRef) return;
      const wrap = wrapRef;
      const w = wrap.clientWidth;
      const h = wrap.clientHeight;

      // 容器未布局完成时有限次重试；canvas 已卸载（切步/关闭）则放弃，
      // 避免对已销毁 DOM 无限 rAF 循环。
      if (w < 10 || h < 10) {
        if ((retry || 0) < 30 && canvas.isConnected) {
          requestAnimationFrame(() => renderCanvas(canvas, wrapRef, (retry || 0) + 1));
        }
        return;
      }

      const ctx = canvas.getContext("2d");
      canvas.width = w;
      canvas.height = h;

      ctx.clearRect(0, 0, w, h);
      ctx.fillStyle = isPdf.value ? "#f8fafc" : "#0f172a";
      ctx.fillRect(0, 0, w, h);
      canvasOffX = 0;
      canvasOffY = 0;

      // 应用缩放和平移
      ctx.save();
      ctx.translate(w / 2, h / 2);
      ctx.scale(zoomLevel.value, zoomLevel.value);
      ctx.translate(-w / 2, -h / 2);
      ctx.translate(panOffsetX, panOffsetY);

      if (loadedImage && imgNaturalW > 0 && imgNaturalH > 0) {
        // 图片模式：按当前容器尺寸重算缩放（resize/切步后仍正确）
        canvasScale = Math.min(w / imgNaturalW, h / imgNaturalH);
        const drawW = imgNaturalW * canvasScale;
        const drawH = imgNaturalH * canvasScale;
        canvasOffX = (w - drawW) / 2;
        canvasOffY = (h - drawH) / 2;
        ctx.drawImage(loadedImage, canvasOffX, canvasOffY, drawW, drawH);
      } else if (pdfBgCanvas && isPdf.value) {
        // PDF 模式：绘制 pdf.js 渲染的离屏 canvas
        const bbox = computeOcrBbox();
        canvasScale = Math.min((w * 0.92) / bbox.w, (h * 0.92) / bbox.h);
        canvasOffX = (w - bbox.w * canvasScale) / 2 - bbox.minX * canvasScale;
        canvasOffY = (h - bbox.h * canvasScale) / 2 - bbox.minY * canvasScale;
        const pdfDrawX = canvasOffX + bbox.minX * canvasScale;
        const pdfDrawY = canvasOffY + bbox.minY * canvasScale;
        const pdfDrawW = bbox.w * canvasScale;
        const pdfDrawH = bbox.h * canvasScale;
        ctx.save();
        ctx.shadowColor = "rgba(15, 23, 42, 0.14)";
        ctx.shadowBlur = 18;
        ctx.shadowOffsetY = 3;
        ctx.fillStyle = "#ffffff";
        ctx.fillRect(pdfDrawX, pdfDrawY, pdfDrawW, pdfDrawH);
        ctx.restore();
        ctx.drawImage(pdfBgCanvas, 0, 0, pdfBgCanvas.width, pdfBgCanvas.height,
          pdfDrawX, pdfDrawY, pdfDrawW, pdfDrawH);
      } else if (ocrBlocks.value.length > 0) {
        // 无背景回退模式：深色背景
        const bbox = computeOcrBbox();
        canvasScale = Math.min((w * 0.92) / bbox.w, (h * 0.92) / bbox.h);
        canvasOffX = (w - bbox.w * canvasScale) / 2 - bbox.minX * canvasScale;
        canvasOffY = (h - bbox.h * canvasScale) / 2 - bbox.minY * canvasScale;
        ctx.fillStyle = "#0f172a";
        ctx.fillRect(0, 0, w, h);
      }

      // 绘制 OCR 块（浅色底 + 边框），PDF 扫描件很浅时也能定位文字区域。
      // 支持两种坐标格式：has_position=true（左上角坐标）和 has_position=false（中心点坐标）
      ocrBlocks.value.forEach((block, idx) => {
        const bx = block.has_position
          ? canvasOffX + block.left * canvasScale
          : canvasOffX + (block.left - block.width / 2) * canvasScale;
        const by = block.has_position
          ? canvasOffY + block.top * canvasScale
          : canvasOffY + (block.top - block.height / 2) * canvasScale;
        const bw = block.width * canvasScale;
        const bh = block.height * canvasScale;
        const field = getBlockField(idx);
        const color = field ? fieldColors[field] : "#64748B";
        const isSelected = selectedBlockIdx.value === idx;
        const isActiveFieldBlock = activeField.value && field === activeField.value;

        ctx.globalAlpha = field ? 0.16 : 0.08;
        ctx.fillStyle = color;
        ctx.fillRect(bx, by, bw, bh);

        if (field || isSelected || isActiveFieldBlock) {
          ctx.globalAlpha = isSelected || isActiveFieldBlock ? 0.95 : 0.5;
          ctx.strokeStyle = isSelected ? "#2563EB" : color;
          ctx.lineWidth = isSelected || isActiveFieldBlock ? 2.5 : 1.2;
          ctx.strokeRect(bx, by, bw, bh);
        }
      });
      ctx.globalAlpha = 1;

      // 在预览上回绘 OCR 文本。部分影像 PDF 的原始扫描文字非常淡，
      // 仅展示 PDF 背景无法阅读，文本层作为可读性兜底。
      const shouldDrawText = isPdf.value || !loadedImage || canvasScale > 0.45;
      if (shouldDrawText) {
        const fontSize = Math.max(10, Math.min(15, 12 * canvasScale));
        ctx.font = `600 ${fontSize}px sans-serif`;
        ctx.textBaseline = "top";
        ctx.lineWidth = Math.max(2.5, fontSize / 3);
        ocrBlocks.value.forEach((block, idx) => {
          if (!block.text) return;
          const bx = block.has_position
            ? canvasOffX + block.left * canvasScale
            : canvasOffX + (block.left - block.width / 2) * canvasScale;
          const by = block.has_position
            ? canvasOffY + block.top * canvasScale
            : canvasOffY + (block.top - block.height / 2) * canvasScale;
          const bw = block.width * canvasScale;
          if (bw < 14) return;

          const maxChars = Math.max(4, Math.floor(bw / Math.max(fontSize * 0.55, 5)));
          const label = block.text.length > maxChars
            ? block.text.slice(0, Math.max(1, maxChars - 1)) + "…"
            : block.text;
          const field = getBlockField(idx);
          const fill = field ? fieldColors[field] : "#0f172a";

          ctx.globalAlpha = 1;
          ctx.strokeStyle = "rgba(255,255,255,0.96)";
          ctx.strokeText(label, bx + 2, by + 1);
          ctx.fillStyle = fill;
          ctx.fillText(label, bx + 2, by + 1);
        });
        ctx.globalAlpha = 1;
      }

      ctx.restore();
      renderInfo.set(canvas, {
        w, h, offX: canvasOffX, offY: canvasOffY, scale: canvasScale,
      });
    }

    // 鼠标滚轮缩放
    function onWheel(e) {
      e.preventDefault();
      const delta = e.deltaY > 0 ? 0.9 : 1.1;
      zoomLevel.value = Math.max(0.5, Math.min(5, zoomLevel.value * delta));
      Vue.nextTick(() => {
        renderCanvas(canvasRef.value, canvasWrapRef.value);
        renderCanvas(canvasRef2.value, canvasWrapRef2.value);
      });
    }

    // 鼠标/触摸拖拽平移（which: 1=Step1 画布，2=Step2 画布）
    function onMouseDown(e, which) {
      if (e.button !== undefined && e.button !== 0) return; // 只响应左键
      isPanning = true;
      panMoved = false;
      panStartX = lastMouseX = e.clientX;
      panStartY = lastMouseY = e.clientY;
    }

    function onMouseMove(e) {
      if (!isPanning) return;
      const dx = e.clientX - lastMouseX;
      const dy = e.clientY - lastMouseY;
      lastMouseX = e.clientX;
      lastMouseY = e.clientY;
      if (Math.abs(e.clientX - panStartX) + Math.abs(e.clientY - panStartY) > 4) {
        panMoved = true;
      }
      // pan 在缩放变换内侧，屏幕位移需除以 zoom 才能跟手
      panOffsetX += dx / zoomLevel.value;
      panOffsetY += dy / zoomLevel.value;
      Vue.nextTick(renderCurrentCanvas);
    }

    function onMouseUp() {
      isPanning = false;
    }

    // 触摸：单指拖动平移，轻点选块；preventDefault 防滚动与鼠标事件模拟
    function touchPoint(e) {
      const t = (e.changedTouches && e.changedTouches[0]) ||
                (e.touches && e.touches[0]);
      return t ? { clientX: t.clientX, clientY: t.clientY } : null;
    }
    function onTouchStart(e, which) {
      if (e.touches && e.touches.length > 1) return;
      e.preventDefault();
      const pt = touchPoint(e);
      if (pt) onMouseDown(pt, which);
    }
    function onTouchMove(e) {
      if (!isPanning) return;
      e.preventDefault();
      const pt = touchPoint(e);
      if (pt) onMouseMove(pt);
    }
    function onTouchEnd(e, which) {
      e.preventDefault();
      const pt = touchPoint(e);
      const wasTap = isPanning && !panMoved;
      onMouseUp();
      if (wasTap && pt) pickBlockAt(pt, which);
      panMoved = false;
    }

    function onSourceImageLoad() {
      if (!props.visible || isPdf.value) return;
      const img = sourceImgRef.value;
      if (!img || !img.naturalWidth) return;
      loadedImage = img;
      imgNaturalW = img.naturalWidth;
      imgNaturalH = img.naturalHeight;
      imageError.value = "";
      Vue.nextTick(renderCurrentCanvas);
    }

    function onSourceImageError() {
      if (!props.visible || isPdf.value) return;
      imageError.value = "报告图片加载失败，已切换为 OCR 块分布图显示。";
      loadedImage = null;
      Vue.nextTick(renderCurrentCanvas);
    }

    // 点击选块：用当前 step 的 canvas 及其最近一次渲染变换做逆变换。
    // 渲染变换：screen = center + zoom * (q + pan - center)，
    // 其中 q 为未缩放画布坐标；OCR 坐标 = (q - off) / scale。
    function pickBlockAt(e, which) {
      const canvas = which === 2 ? canvasRef2.value : canvasRef.value;
      if (!canvas) return;
      const info = renderInfo.get(canvas);
      if (!info || !info.scale) return;
      const rect = canvas.getBoundingClientRect();
      const sx = e.clientX - rect.left;
      const sy = e.clientY - rect.top;
      const qx = (sx - info.w / 2) / zoomLevel.value + info.w / 2 - panOffsetX;
      const qy = (sy - info.h / 2) / zoomLevel.value + info.h / 2 - panOffsetY;
      const x = (qx - info.offX) / info.scale;
      const y = (qy - info.offY) / info.scale;

      for (let i = ocrBlocks.value.length - 1; i >= 0; i--) {
        const block = ocrBlocks.value[i];
        const bx1 = block.has_position ? block.left : block.left - block.width / 2;
        const by1 = block.has_position ? block.top : block.top - block.height / 2;
        const bx2 = block.has_position ? block.left + block.width : block.left + block.width / 2;
        const by2 = block.has_position ? block.top + block.height : block.top + block.height / 2;
        if (x >= bx1 && x <= bx2 && y >= by1 && y <= by2) {
          selectedBlockIdx.value = i;
          Vue.nextTick(renderCurrentCanvas);
          break;
        }
      }
    }

    function onCanvasClick(e, which) {
      if (panMoved) { panMoved = false; return; } // 拖动平移后不误选
      pickBlockAt(e, which);
    }

    function onCanvasClick2(e) {
      onCanvasClick(e, 2);
    }

    // 步骤导航
    function goStep2() {
      step.value = 2;
      // 使用 requestAnimationFrame 确保 DOM 完全渲染和布局
      requestAnimationFrame(() => {
        requestAnimationFrame(() => {
          renderCanvas(canvasRef2.value, canvasWrapRef2.value);
        });
      });
    }

    function buildMappingConfig(includeFieldValues) {
      // 深拷贝映射，避免后续编辑污染已提交/已保存的配置对象
      const mappings = {};
      for (const [field, indices] of Object.entries(fieldMappings.value)) {
        mappings[field] = [...indices];
      }
      const config = {
        field_mappings: mappings,
        hospital_id: props.hospitalId || null,
      };

      if (includeFieldValues) {
        const values = {};
        for (const [field, value] of Object.entries(fieldEditValues.value)) {
          if (typeof value !== "string") continue;
          // 空字符串也提交（表示清空该字段），不跳过
          values[field] = value.trim();
        }
        if (Object.keys(values).length > 0) {
          config.field_values = values;
        }
      }

      return config;
    }

    // 应用映射并保存。顺序：apply-mapping（存映射配置+解析字段）
    // → updateImagingReport 以向导最终值覆盖（后端 apply 会跳过空
    //   field_values、且 sample_date 为空时保留旧值，只有这一步能真正清空）
    // → 可选保存医院模板。任一步失败提示并中止，不 emit done，可重试。
    async function doApplyAndFinish() {
      if (isSaving.value) return; // 防重复提交
      if (editingField.value) saveFieldEdit(editingField.value);
      const reportId = props.reportId;
      isSaving.value = true;
      try {
        ensureOk(
          await api.applyImagingMapping(reportId, buildMappingConfig(true)),
          "保存映射失败",
        );
        // 取现有报告以保留 hospital_id / report_type（update 接口全字段覆盖）
        const cur = ensureOk(
          await api.getImagingReport(reportId),
          "读取报告失败",
        ).data || {};
        const finalValues = {};
        for (const f of fieldList) finalValues[f.key] = getFieldValue(f.key);
        ensureOk(
          await api.updateImagingReport(reportId, {
            ...finalValues,
            hospital_id: cur.hospital_id ?? props.hospitalId ?? null,
            report_type: cur.report_type || "",
          }),
          "保存字段失败",
        );
        if (saveAsTemplate.value && props.hospitalId) {
          const tplConfig = buildMappingConfig(false);
          // 附带源报告块数，供跨报告套用时校验结构（见 loadHospitalTemplate）
          tplConfig.field_mappings.__block_count__ = [ocrBlocks.value.length];
          try {
            ensureOk(
              await api.saveImagingMappingTemplate(props.hospitalId, {
                name: "default",
                config: tplConfig,
              }),
              "保存医院模板失败",
            );
          } catch (e) {
            alert(
              "映射已保存，但医院模板保存失败：" + (e.message || e) +
              "。可再次点击「确认并保存」重试。",
            );
            return;
          }
        }
        if (String(props.reportId) === String(reportId) && props.visible) {
          emit("done");
        }
      } catch (e) {
        if (String(props.reportId) === String(reportId)) {
          alert("保存失败：" + (e.message || e));
        }
      } finally {
        isSaving.value = false;
      }
    }

    // 监听 step 变化：切步后 canvas DOM 重建，重新渲染当前步画布
    Vue.watch(step, (newVal) => {
      if (newVal === 1 || newVal === 2) {
        requestAnimationFrame(() => {
          requestAnimationFrame(renderCurrentCanvas);
        });
      }
    });

    return {
      steps, step,
      ocrBlocks, blocksLoading, pdfLoading, isPdf, isSaving, imageError, loadError,
      canvasRef, canvasWrapRef, sourceImgRef, canvasRef2, canvasWrapRef2,
      fieldList, fieldColors,
      fieldMappings, fieldEditValues, editDraft, editingField, activeField, selectedBlockIdx,
      saveAsTemplate, isDraggingOver, zoomLevel,
      getFieldLabel, getFieldValue, getFieldBlockCount, getBlockColor,
      selectBlock, selectField, startFieldEdit, saveFieldEdit, cancelFieldEdit,
      onDragStart, onDragOver, onDragLeave, onDrop, removeBlockFromField,
      onWheel, onMouseDown, onMouseMove, onMouseUp,
      onTouchStart, onTouchMove, onTouchEnd,
      onSourceImageLoad, onSourceImageError,
      onCanvasClick, onCanvasClick2,
      goStep2, doApplyAndFinish,
    };
  },
});
