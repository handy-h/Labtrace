// trend.js — 纵向趋势分析视图
const TrendView = Vue.defineComponent({
  template: `
  <div class="page">
    <h1 class="page-title">纵向趋势分析</h1>
    <div v-if="error" role="alert" class="error-banner" style="margin: 0 0 1rem">{{error}}
      <button type="button" class="btn-ghost" @click="loadTrend()">重试</button>
    </div>

    <!-- 筛选栏 -->
    <div class="card">
      <div class="form-row">
        <div class="form-group">
          <label class="form-label">受检者</label>
          <select v-model="filter.subject_id" class="form-select" style="width: 16rem">
            <option value="">请选择</option><option v-for="s in subjects" :key="s.id" :value="s.id">{{s.name}}</option>
          </select>
        </div>
        <div class="form-group">
          <label class="form-label">检验项目</label>
          <select v-model="filter.test_item_id" class="form-select" style="width: 16rem">
            <option value="">请选择</option><option v-for="it in testItems" :key="it.id" :value="it.id">{{it.standard_name}}</option>
          </select>
        </div>
        <button @click="loadTrend()" :disabled="loading" class="btn btn-primary">{{loading ? '查询中…' : '查询'}}</button>
        <button @click="exportTrendCsv" class="btn btn-secondary" v-if="trendData.length">导出CSV</button>
      </div>
    </div>

    <!-- 图表 -->
    <div class="card" style="margin-top: var(--card-gap)">
      <div id="trend-chart" style="height:400px;"></div>
    </div>

    <!-- 数据表 -->
    <div v-if="trendData.length" class="card" style="margin-top: var(--card-gap)">
      <div class="text-xs" style="color: var(--color-text-muted); margin-bottom: 0.5rem">共 {{trendData.length}} 条（同日多条均保留；定性/不可解析结果不绘制为 0）</div>
      <data-table :columns="trendColumns" :data="trendData" empty-text="暂无数据">
        <template #cell-converted_value="{ row }">
          <span class="cell-medium">{{row.converted_value != null ? row.converted_value : (row.original_value || '-')}}</span>
        </template>
        <template #cell-ref_interval="{ row }">
          <span class="cell-muted">{{row.ref_interval_text || (row.ref_min != null && row.ref_max != null ? row.ref_min + '-' + row.ref_max : '-')}}</span>
        </template>
        <template #cell-flag="{ row }">
          <span v-html="flagBadge(row.flag)"></span>
        </template>
        <template #cell-sparkline="{ row }">
          <sparkline-chart :data="sparklineData[row.test_item_name || ('item_' + row.report_item_id)] || []" :subject-id="filter.subject_id" :test-item-id="row.test_item_id" @navigate="onSparklineNavigate"></sparkline-chart>
        </template>
        <template #cell-actions="{ row }">
          <button @click="viewTrendReport(row.report_id)" class="btn-ghost">查看检查单</button>
        </template>
      </data-table>
    </div>

    <!-- 下钻浮窗 -->
    <drilldown-popup :visible="showDrilldown" :data-point="drilldownDataPoint" @close="showDrilldown = false"></drilldown-popup>

    <!-- 检验报告查看弹窗 -->
    <div v-if="trendReportView" class="modal-overlay">
      <div class="modal-content modal-full" style="display: flex; flex-direction: column">
        <div class="flex items-center justify-between px-6 py-3 shrink-0" style="border-bottom: 1px solid var(--table-border)">
          <h2 class="modal-title" style="margin-bottom: 0">检验报告 #{{ trendReportView.id }} &nbsp;<span style="font-size:0.875rem; font-weight:400; color: var(--color-text-muted)">{{ trendReportView.sample_date }} · {{ trendReportView.hospital_name }}</span></h2>
          <button @mousedown.stop @click="closeTrendReport" class="btn btn-secondary btn-sm">关闭</button>
        </div>
        <div class="flex-1 flex overflow-hidden min-h-0 split-pane">
          <div class="relative overflow-auto" style="width: 45%">
            <img :src="trendReportImageUrl" v-if="trendReportImageUrl && !isTrendReportPdf" style="max-width:100%; border:1px solid var(--table-border)">
            <embed :src="trendReportImageUrl" v-if="trendReportImageUrl && isTrendReportPdf" type="application/pdf" class="w-full" style="height:100%; min-height:100%; border:none">
          </div>
          <div class="overflow-auto" style="width: 55%; border-left: 1px solid var(--table-border)">
            <div style="padding: 1rem 1.5rem">
              <h3 class="page-subtitle">检验项目</h3>
              <table class="lt-table">
                <thead><tr><th>项目</th><th>结果</th><th>参考区间</th><th>单位</th><th>提示符</th></tr></thead>
                <tbody>
                  <tr v-for="item in trendReportView.items" :key="item.id">
                    <td class="cell-medium">{{ item.test_item_name || '-' }}</td>
                    <td>{{ item.original_value }}</td>
                    <td class="cell-muted">{{ item.ref_interval_text || '-' }}</td>
                    <td>{{ item.original_unit }}</td>
                    <td><span v-html="flagBadge(item.flag)"></span></td>
                  </tr>
                </tbody>
              </table>
            </div>
          </div>
        </div>
      </div>
    </div>
  </div>`,
  setup() {
    const subjects = Vue.ref([]);
    const testItems = Vue.ref([]);
    const filter = Vue.ref({ subject_id: '', test_item_id: '' });
    const trendData = Vue.ref([]);
    const showDrilldown = Vue.ref(false);
    const drilldownDataPoint = Vue.ref({});
    const sparklineData = Vue.ref({});
    const error = Vue.ref('');
    const loading = Vue.ref(false);
    let chartInstance = null;
    let seq = 0; // 竞态序号
    const _ctrl = new AbortController();

    const currentSubjectId = Vue.inject('currentSubjectId', null);

    const trendColumns = Vue.computed(() => {
      const cols = [{ key: 'sample_date', label: '采样日期', align: 'center' }];
      if (!filter.value.test_item_id) cols.push({ key: 'test_item_name', label: '检验项目' });
      cols.push(
        { key: 'converted_value', label: '数值', align: 'center', medium: true },
        { key: 'ref_interval', label: '参考区间', align: 'center', muted: true },
        { key: 'flag', label: '提示符', align: 'center' },
        { key: 'unit', label: '单位', align: 'center' },
        { key: 'sparkline', label: '趋势', width: '100px' },
        { key: 'hospital_name', label: '医院' },
        { key: 'actions', label: '' },
      );
      return cols;
    });

    function fail(prefix, e) { if (e) error.value = prefix + '：' + (e.message || '未知错误'); }

    Vue.onMounted(() => {
      fetchAllList((page, page_size) => api.listSubjects({ page, page_size }, _ctrl.signal)).then(list => { subjects.value = list; }).catch(e => fail('受检者加载失败', e));
      fetchAllList((page, page_size) => api.listTestItems({ page, page_size }, _ctrl.signal)).then(list => { testItems.value = list; }).catch(e => fail('检验项目加载失败', e));
      window.addEventListener('resize', onResize);
      window.addEventListener('labtrace:search-target', onSearchTarget);
      const t = consumeSearchTarget('trend');
      if (t) applySearchTarget(t);
      if (trendData.value.length) renderChart(); // immediate 带入时图表容器可能尚未挂载
    });
    Vue.onUnmounted(() => {
      window.removeEventListener('resize', onResize);
      window.removeEventListener('labtrace:search-target', onSearchTarget);
      if (chartInstance) { chartInstance.dispose(); chartInstance = null; }
      _ctrl.abort();
    });

    // 全局受检者带入（含挂载时已有值 immediate）
    if (currentSubjectId) {
      Vue.watch(currentSubjectId, (id) => {
        filter.value.subject_id = id != null ? id : '';
        // 切换受检者先清旧数据/图表，避免残留上一受检者
        clearTrend();
        if (id) loadTrend(true);
      }, { immediate: true });
    }

    function applySearchTarget(t) {
      if (!t || t.view !== 'trend') return;
      if (t.id != null) { filter.value.test_item_id = t.id; }
      if (filter.value.subject_id) loadTrend();
    }
    function onSearchTarget(e) { applySearchTarget(e.detail); }

    function onResize() { if (chartInstance) chartInstance.resize(); }

    function clearTrend() {
      trendData.value = [];
      sparklineData.value = {};
      showDrilldown.value = false;
      if (chartInstance) { chartInstance.clear(); }
    }

    async function loadTrend(silent) {
      if (!filter.value.subject_id) { alert('请选择受检者'); return; }
      const my = ++seq;
      loading.value = true;
      const params = { subject_id: filter.value.subject_id };
      if (filter.value.test_item_id) params.test_item_id = filter.value.test_item_id;
      try {
        const r = await api.getTrendData(params, _ctrl.signal);
        if (!r || my !== seq) return;
        const rows = unwrapList(r);
        error.value = '';
        if (!rows.length) {
          clearTrend(); // 无结果清图表，不残留上一受检者
          if (!silent) alert('未找到趋势数据，请确认该受检者有已导入的检验报告');
          return;
        }
        // 按日期排序（同日多条保留原相对顺序），表格与图表一致
        trendData.value = rows.slice().sort((a, b) =>
          String(a.sample_date || '').localeCompare(String(b.sample_date || '')));
        renderChart();
        loadSparklineData();
      } catch (e) {
        if (my !== seq) return;
        clearTrend();
        fail('趋势查询失败', e);
      } finally {
        if (my === seq) loading.value = false;
      }
    }

    function loadSparklineData() {
      const groups = {};
      trendData.value.forEach(d => {
        const key = d.test_item_name || ('item_' + d.report_item_id);
        if (!groups[key]) groups[key] = [];
        groups[key].push(d.converted_value != null ? d.converted_value : null);
      });
      sparklineData.value = groups;
    }

    // 数值点：converted_value 为 null/定性 -> null 断点，绝不画 0；0 保留
    function pointValue(d) {
      if (!d || d.converted_value === null || d.converted_value === undefined || d.converted_value === '') return null;
      const n = Number(d.converted_value);
      return isNaN(n) ? null : n;
    }
    function pointTime(d) {
      const t = Date.parse(d.sample_date);
      return isNaN(t) ? null : t;
    }

    // 参考带：以时间轴坐标对齐；单点带向两侧各扩半天保证可见
    function buildRefBands(data) {
      const bands = [];
      let cur = null;
      const DAY = 24 * 3600 * 1000;
      const flush = () => {
        if (!cur) return;
        let { start, end } = cur;
        if (end - start < DAY) { start -= DAY / 2; end += DAY / 2; }
        bands.push([
          { xAxis: start, yAxis: cur.refMin, itemStyle: { color: 'rgba(42, 157, 143, 0.12)' } },
          { xAxis: end, yAxis: cur.refMax },
        ]);
        cur = null;
      };
      data.forEach(d => {
        const t = pointTime(d);
        if (t === null || d.ref_min == null || d.ref_max == null) { flush(); return; }
        const key = d.ref_min + '-' + d.ref_max;
        if (!cur || cur.key !== key) {
          flush();
          cur = { key, refMin: d.ref_min, refMax: d.ref_max, start: t, end: t };
        } else {
          cur.end = Math.max(cur.end, t);
        }
      });
      flush();
      return bands;
    }

    function renderChart() {
      const el = document.getElementById('trend-chart');
      if (!el || typeof echarts === 'undefined') return;
      if (chartInstance) { chartInstance.dispose(); chartInstance = null; }
      chartInstance = echarts.init(el);

      const isAllItems = !filter.value.test_item_id;
      const series = [];
      const legendData = [];
      // series 名 -> 该系列数据行（下钻按所点系列定位）
      const seriesRows = {};

      if (isAllItems) {
        const groups = {};
        trendData.value.forEach(d => {
          const key = d.test_item_name || ('项目' + d.test_item_id);
          if (!groups[key]) groups[key] = [];
          groups[key].push(d);
        });
        const colors = ['#0F766E','#4A7EBB','#C27A3C','#C25151','#2A9D8F','#8B5CF6','#64748B','#D97706','#0D9488','#5B21B6'];
        let ci = 0;
        Object.keys(groups).forEach(name => {
          const rows = groups[name];
          seriesRows[name] = rows;
          // 时间轴多点：同日多条各自成点，不互相覆盖
          const data = rows.map(d => {
            const t = pointTime(d);
            return t === null ? null : { value: [t, pointValue(d)], row: d };
          }).filter(Boolean);
          const valid = data.filter(p => p.value[1] !== null).length;
          series.push({
            name, type: valid <= 1 ? 'scatter' : 'line', data,
            symbolSize: 6, connectNulls: false, color: colors[ci % colors.length],
          });
          legendData.push(name);
          ci++;
        });
      } else {
        const rows = trendData.value;
        const name = (rows[0] && rows[0].test_item_name) || '数值';
        seriesRows[name] = rows;
        const data = rows.map(d => {
          const t = pointTime(d);
          return t === null ? null : { value: [t, pointValue(d)], row: d };
        }).filter(Boolean);
        const valid = data.filter(p => p.value[1] !== null).length;
        series.push({
          name, type: valid <= 1 ? 'scatter' : 'line', data,
          symbolSize: 8, connectNulls: false,
        });
        legendData.push(name);
        const refBands = buildRefBands(rows);
        if (refBands.length) {
          series.push({
            name: '参考区间', type: 'line', data: [], silent: true,
            markArea: { silent: true, data: refBands,
              itemStyle: { borderWidth: 1, borderColor: 'rgba(42, 157, 143, 0.3)', borderType: 'dashed' } },
          });
          legendData.push('参考区间');
        }
      }

      chartInstance.setOption({
        tooltip: {
          trigger: 'item',
          formatter: (params) => {
            const row = params.data && params.data.row;
            if (!row) return params.seriesName || '';
            const v = row.converted_value != null ? row.converted_value : (row.original_value || '-');
            return [row.test_item_name || params.seriesName, row.sample_date,
              '结果: ' + v + (row.unit ? ' ' + row.unit : ''),
              row.hospital_name || ''].filter(Boolean).join('<br>');
          },
        },
        legend: { data: legendData },
        xAxis: { type: 'time' },
        yAxis: { type: 'value', scale: true },
        series,
      });

      chartInstance.on('click', (params) => {
        if (params.seriesName === '参考区间') return;
        // 优先用所点数据自带 row；否则按 series 名 + dataIndex 定位
        let d = params.data && params.data.row;
        if (!d && seriesRows[params.seriesName]) d = seriesRows[params.seriesName][params.dataIndex];
        if (d) { drilldownDataPoint.value = d; showDrilldown.value = true; }
      });
    }

    function exportTrendCsv() {
      const isAllItems = !filter.value.test_item_id;
      const columns = [
        ...(isAllItems ? [{ label: '检验项目', key: 'test_item_name' }] : []),
        { label: '采样日期', key: 'sample_date' },
        { label: '医院', key: 'hospital_name' },
        { label: '原始值', key: 'original_value' },
        { label: '转换值', key: 'converted_value' },
        { label: '单位', key: 'unit' },
        { label: '提示符', key: 'flag' },
        { label: '参考区间', key: 'ref_range' },
      ];
      const rows = trendData.value.map(d => ({
        test_item_name: d.test_item_name || '',
        sample_date: d.sample_date || '',
        hospital_name: d.hospital_name || '',
        original_value: d.original_value != null ? d.original_value : '',
        converted_value: d.converted_value != null ? d.converted_value : '',
        unit: d.unit || '',
        flag: d.flag || '',
        ref_range: d.ref_interval_text || (d.ref_min != null && d.ref_max != null ? d.ref_min + '-' + d.ref_max : ''),
      }));
      exportCsv('趋势数据', columns, rows);
    }

    function onSparklineNavigate({ subjectId, testItemId }) {
      filter.value.subject_id = subjectId;
      filter.value.test_item_id = testItemId;
      loadTrend();
    }

    const trendReportView = Vue.ref(null);
    const trendReportImageUrl = Vue.ref('');
    const viewing = Vue.ref(false);
    const isTrendReportPdf = Vue.computed(() =>
      trendReportView.value && trendReportView.value.file_path
        ? trendReportView.value.file_path.toLowerCase().endsWith('.pdf')
        : false
    );

    async function viewTrendReport(reportId) {
      if (!reportId || viewing.value) return;
      viewing.value = true;
      try {
        const r = await api.getReport(reportId);
        if (r && r.data) {
          trendReportView.value = r.data;
          trendReportImageUrl.value = api.getReportImage(r.data.id) + '?t=' + Date.now();
        }
      } catch (e) { notifyError(e, '报告加载失败'); }
      finally { viewing.value = false; }
    }
    function closeTrendReport() {
      trendReportView.value = null;
      trendReportImageUrl.value = '';
    }

    return { subjects, testItems, filter, trendData, trendColumns, showDrilldown, drilldownDataPoint,
      sparklineData, error, loading, loadTrend, exportTrendCsv, onSparklineNavigate, flagBadge,
      trendReportView, trendReportImageUrl, isTrendReportPdf, viewTrendReport, closeTrendReport };
  }
});
