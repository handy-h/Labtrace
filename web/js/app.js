// app.js — Vue 3 应用入口（重构：仅保留路由+全局状态+组件注册）
const {
  createApp,
  ref,
  computed,
  reactive,
  onMounted,
  watch,
  nextTick,
  provide,
  inject,
} = Vue;

// ===== 应用实例 =====
const app = createApp({
  data() {
    return {
      appVersion: "0.0.0",
      currentView: "dashboard",
      navItems: [
        { hash: "dashboard", label: "仪表盘", icon: "📊" },
        { hash: "ocr", label: "上传 OCR", icon: "📷" },
        { hash: "batch-import", label: "批量导入", icon: "📦" },
        { hash: "batch-import-imaging", label: "批量导入影像", icon: "🩻" },
        { hash: "reports", label: "报告单", icon: "📄" },
        { hash: "subjects", label: "受检者", icon: "👤" },
        { hash: "test-items", label: "项目库", icon: "🧪" },
        { hash: "trend", label: "趋势分析", icon: "📈" },
        { hash: "settings", label: "设置", icon: "⚙️" },
      ],
      // 全局状态
      currentSubjectId: null,
      currentSubjectName: "未选择",
      globalSearchQuery: "",
      allSubjects: [],
      sidebarOpen: false,
      subjectsError: "",
    };
  },
  computed: {
    currentComponent() {
      const map = {
        dashboard: "DashboardView",
        ocr: "OCRImportView",
        "batch-import": "BatchImportView",
        "batch-import-imaging": "BatchImportImagingView",
        reports: "ReportsView",
        subjects: "SubjectsView",
        "test-items": "TestItemsView",
        trend: "TrendView",
        settings: "SettingsView",
      };
      return map[this.currentView] || "DashboardView";
    },
  },
  provide() {
    return {
      currentSubjectId: Vue.computed(() => this.currentSubjectId),
    };
  },
  mounted() {
    const hash = window.location.hash.replace("#", "") || "dashboard";
    this.currentView = hash;
    window.addEventListener("hashchange", () => {
      this.currentView = window.location.hash.replace("#", "") || "dashboard";
      this.sidebarOpen = false;
    });
    // 全局刷新：受检者增删改 / 备份恢复成功后由各视图 dispatch
    this._onSubjectsChanged = () => this.loadSubjects();
    window.addEventListener("labtrace:subjects-changed", this._onSubjectsChanged);
    this.loadSubjects();
    // 动态获取版本号
    api.ping().then((r) => {
      if (r && r.data && r.data.version) this.appVersion = r.data.version;
    }).catch((e) => { this.appVersion = "未知"; console.error("ping 失败", e); });
  },
  beforeUnmount() {
    if (this._onSubjectsChanged) window.removeEventListener("labtrace:subjects-changed", this._onSubjectsChanged);
  },
  methods: {
    loadSubjects() {
      return fetchAllList((page, page_size) => api.listSubjects({ page, page_size })).then((list) => {
        this.allSubjects = list;
        this.subjectsError = "";
        // 当前受检者已被删除/恢复后不存在时清除选择
        if (this.currentSubjectId != null &&
            !this.allSubjects.some((s) => String(s.id) === String(this.currentSubjectId))) {
          this.currentSubjectId = null;
          this.currentSubjectName = "未选择";
        }
      }).catch((e) => {
        this.subjectsError = "受检者列表加载失败：" + ((e && e.message) || "未知错误");
      });
    },
    onSubjectChange(id, name) {
      this.currentSubjectId = id != null ? id : null;
      this.currentSubjectName = id != null ? (name || "未选择") : "未选择";
    },
    onSearchNavigate(view, id, name) {
      // 保存待定位信息，目标视图挂载时 consumeSearchTarget(view) 消费；
      // 若目标视图已挂载（同视图内搜索），靠事件通知它立即定位。
      const target = { view, id, name, ts: Date.now() };
      window.__labtraceSearchTarget = target;
      this.globalSearchQuery = "";
      this.sidebarOpen = false;
      const sameView = this.currentView === view;
      this.currentView = view;
      if (window.location.hash.replace("#", "") !== view) window.location.hash = view;
      if (sameView) window.dispatchEvent(new CustomEvent("labtrace:search-target", { detail: target }));
    },
  },
});

// 注册视图组件
app.component("DashboardView", DashboardView);
app.component("OCRImportView", OCRImportView);
app.component("BatchImportView", BatchImportView);
app.component("BatchImportImagingView", BatchImportImagingView);
app.component("ReportsView", ReportsView);
app.component("SubjectsView", SubjectsView);
app.component("TestItemsView", TestItemsView);
app.component("TrendView", TrendView);
app.component("SettingsView", SettingsView);

// 注册可复用组件
app.component("DataTable", DataTable);
app.component("OcrMappingWizard", OCRMappingWizard);
app.component("ImagingMappingWizard", ImagingMappingWizard);
app.component("CrudModal", CrudModal);
app.component("SearchDropdown", SearchDropdown);
app.component("SubjectSelector", SubjectSelector);
app.component("SparklineChart", SparklineChart);
app.component("DrilldownPopup", DrilldownPopup);

app.mount("#app");
