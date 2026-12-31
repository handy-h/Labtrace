// dashboard.js — 仪表盘视图
const DashboardView = Vue.defineComponent({
  template: `
  <div class="page">
    <h1 class="page-title">仪表盘</h1>
    <div v-if="error" role="alert" class="error-banner" style="margin: 0 0 1rem">{{error}}
      <button type="button" class="btn-ghost" @click="reloadAll">重试</button>
    </div>

    <!-- 统计卡片 -->
    <div class="stats-grid">
      <div class="stat-card">
        <div class="stat-label">总受检者</div>
        <div class="stat-value">{{summary.subjects}}</div>
      </div>
      <div class="stat-card">
        <div class="stat-label">待核效</div>
        <div class="stat-value" style="color: var(--color-warning)">{{summary.pending}}</div>
      </div>
      <div class="stat-card">
        <div class="stat-label">异常条目</div>
        <div class="stat-value" style="color: var(--color-danger)">{{summary.anomalies}}</div>
      </div>
      <div class="stat-card">
        <div class="stat-label">最近医院</div>
        <div class="stat-value">{{summary.hospitals}}</div>
      </div>
    </div>

    <!-- OCR 配额 + 最近操作 -->
    <div class="stats-grid stats-grid-2">
      <div class="card">
        <div class="stat-label mb-1">本月OCR调用次数</div>
        <div class="flex items-center gap-3">
          <span class="text-sm" :class="quotaTextClass">
            {{quota ? quota.used_count : '-'}} / {{quota ? quota.total_quota : '-'}}
          </span>
          <div class="progress-bar flex-1" v-if="quota">
            <div class="progress-bar-fill" :class="quotaBarClass" :style="{width: quotaBarWidth + '%'}"></div>
          </div>
        </div>
        <div class="text-xs mt-1" style="color: var(--color-text-muted)" v-if="quota">
          成功 {{quota.success_count}} 次，失败 {{quota.fail_count}} 次
        </div>
      </div>
      <div class="card">
        <div class="stat-label mb-1">最近操作</div>
        <div class="text-xs" style="color: var(--color-text-secondary); line-height: 1.6" v-if="recentLog">
          {{recentLog.action}} · {{recentLog.entity_type}}#{{recentLog.entity_id}} · {{recentLog.created_at}}
        </div>
        <div class="text-xs" style="color: var(--color-text-muted)" v-else>暂无记录</div>
      </div>
    </div>

    <!-- 异常筛选 -->
    <div class="card">
      <h2 class="page-subtitle">异常筛选</h2>
      <div class="toolbar">
        <select v-model="filter.flag" class="form-select" style="width: auto">
          <option value="">全部提示符</option><option value="H">H(偏高)</option><option value="L">L(偏低)</option>
        </select>
        <button @click="applyFilter" class="btn btn-primary btn-sm">筛选</button>
        <button @click="exportAnomaliesCsv" class="btn btn-secondary btn-sm" :disabled="exporting || !anomalyTotal">{{exporting ? '导出中…' : '导出全部CSV'}}</button>
      </div>

      <data-table
        :columns="anomalyColumns"
        :data="anomalies"
        :empty-text="anomalyError ? '加载失败' : '暂无异常数据'"
      >
        <template #cell-value="{ row }">
          <span class="cell-medium" :class="confClass(row.confidence)">{{row.value}}</span>
        </template>
        <template #cell-flag="{ row }">
          <span v-html="flagBadge(row.flag)"></span>
        </template>
      </data-table>
      <div v-if="anomalyError" role="alert" class="text-sm" style="color: var(--color-danger); margin-top: 0.5rem">{{anomalyError}}</div>
      <div class="pagination-bar" v-if="anomalyTotal > 0">
        <span>共 {{anomalyTotal}} 条 · 第 {{page}} / {{totalPages}} 页</span>
        <button class="btn btn-secondary btn-sm" :disabled="page <= 1" @click="goPage(page - 1)">上一页</button>
        <button class="btn btn-secondary btn-sm" :disabled="page >= totalPages" @click="goPage(page + 1)">下一页</button>
      </div>
    </div>
  </div>`,
  setup() {
    const summary = Vue.ref({ subjects: '-', pending: '-', anomalies: '-', hospitals: '-' });
    const anomalies = Vue.ref([]);
    const anomalyTotal = Vue.ref(0);
    const page = Vue.ref(1);
    const pageSize = 20;
    const filter = Vue.ref({ flag: '' });
    const quota = Vue.ref(null);
    const recentLog = Vue.ref(null);
    const error = Vue.ref('');
    const anomalyError = Vue.ref('');
    const exporting = Vue.ref(false);
    let anomalySeq = 0;

    const anomalyColumns = [
      { key: 'subject_name', label: '受检者', align: 'center' },
      { key: 'sample_date', label: '采样日期', align: 'center' },
      { key: 'test_item_name', label: '项目', align: 'center' },
      { key: 'value', label: '结果', align: 'center', medium: true },
      { key: 'hospital_name', label: '医院' },
      { key: 'flag', label: '提示符', align: 'center' },
    ];
    const totalPages = Vue.computed(() => Math.max(1, Math.ceil(anomalyTotal.value / pageSize)));

    const quotaTextClass = Vue.computed(() => {
      if (!quota.value) return 'text-slate-500';
      const remain = quota.value.total_quota - quota.value.used_count;
      if (remain > 50) return 'text-green-600 font-bold';
      if (remain > 10) return 'text-orange-500 font-bold';
      return 'text-red-600 font-bold';
    });
    const quotaBarClass = Vue.computed(() => {
      if (!quota.value) return 'bg-green-500';
      const remain = quota.value.total_quota - quota.value.used_count;
      if (remain > 50) return 'bg-green-500';
      if (remain > 10) return 'bg-orange-500';
      return 'bg-red-500';
    });
    const quotaBarWidth = Vue.computed(() => {
      if (!quota.value || quota.value.total_quota === 0) return 0;
      return Math.min(100, Math.round(quota.value.used_count / quota.value.total_quota * 100));
    });

    const _ctrl = new AbortController();
    function fail(prefix, e) {
      if (!e) return;
      error.value = prefix + '：' + (e.message || '未知错误');
    }

    function loadSummary() {
      api.dashboardSummary(_ctrl.signal)
        .then(r => { if (r && r.data) summary.value = r.data; })
        .catch(e => fail('概览加载失败', e));
    }
    function loadAnomalies() {
      const my = ++anomalySeq;
      const params = { page: page.value, page_size: pageSize };
      if (filter.value.flag) params.flag = filter.value.flag;
      api.dashboardAnomalies(params, _ctrl.signal).then(r => {
        if (!r || my !== anomalySeq) return;
        const pg = unwrapPage(r);
        anomalies.value = pg.items;
        anomalyTotal.value = pg.total;
        anomalyError.value = '';
      }).catch(e => {
        if (my !== anomalySeq) return;
        anomalies.value = []; anomalyTotal.value = 0;
        anomalyError.value = '异常列表加载失败：' + ((e && e.message) || '未知错误');
      });
    }
    function applyFilter() { page.value = 1; loadAnomalies(); }
    function goPage(p) {
      page.value = Math.min(Math.max(1, p), totalPages.value);
      loadAnomalies();
    }
    function loadQuota() {
      api.getOCRQuota(_ctrl.signal)
        .then(r => { if (r && r.data) quota.value = r.data; })
        .catch(e => fail('OCR 配额加载失败', e));
    }
    function loadRecentLog() {
      api.listAuditLogs({ action: 'ocr_upload', page: 1, page_size: 1 }, _ctrl.signal).then(r => {
        const items = unwrapList(r);
        if (items.length) recentLog.value = items[0];
      }).catch(e => fail('最近操作加载失败', e));
    }
    function reloadAll() { error.value = ''; loadSummary(); loadAnomalies(); loadQuota(); loadRecentLog(); }

    // 导出全部（按当前筛选分页拉全，page_size 取 100，受服务端上限约束靠 total 循环）
    async function exportAnomaliesCsv() {
      if (exporting.value) return;
      exporting.value = true;
      try {
        const all = [];
        let p = 1;
        for (;;) {
          const params = { page: p, page_size: 100 };
          if (filter.value.flag) params.flag = filter.value.flag;
          const r = await api.dashboardAnomalies(params);
          const pg = unwrapPage(r);
          all.push(...pg.items);
          if (!pg.items.length || all.length >= pg.total) break;
          p++;
          if (p > 1000) break;
        }
        exportCsv('异常数据', [
          { label: '受检者', key: 'subject_name' },
          { label: '采样日期', key: 'sample_date' },
          { label: '项目', key: 'test_item_name' },
          { label: '结果', key: 'value' },
          { label: '医院', key: 'hospital_name' },
          { label: '提示符', key: 'flag' },
        ], all);
      } catch (e) {
        notifyError(e, '导出失败');
      } finally {
        exporting.value = false;
      }
    }

    Vue.onMounted(() => { loadSummary(); loadAnomalies(); loadQuota(); loadRecentLog(); });
    Vue.onUnmounted(() => _ctrl.abort());
    return { summary, anomalies, anomalyTotal, page, totalPages, filter, quota, recentLog, error, anomalyError, exporting, anomalyColumns, quotaTextClass, quotaBarClass, quotaBarWidth, loadAnomalies, applyFilter, goPage, reloadAll, exportAnomaliesCsv, confClass, flagBadge };
  }
});
