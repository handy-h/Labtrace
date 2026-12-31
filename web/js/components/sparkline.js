// sparkline.js — 迷你趋势图组件（null 为断点，不画 0）
const SparklineChart = Vue.defineComponent({
  name: 'SparklineChart',
  props: {
    data: { type: Array, default: () => [] },
    subjectId: { type: [Number, String], default: null },
    testItemId: { type: [Number, String], default: null },
  },
  emits: ['navigate'],
  template: `
  <div class="mini-sparkline inline-block cursor-pointer" ref="container" @click="onClick">
    <span v-if="validCount < 2" class="text-slate-400 text-xs">—</span>
  </div>`,
  setup(props, { emit }) {
    const container = Vue.ref(null);
    let chartInstance = null;
    // 归一化：null/undefined/NaN/定性字符串 -> null 断点；0 保留
    const points = Vue.computed(() => (props.data || []).map(v => {
      if (v === null || v === undefined || v === '') return null;
      const n = Number(v);
      return isNaN(n) ? null : n;
    }));
    const validCount = Vue.computed(() => points.value.filter(v => v !== null).length);

    function initChart() {
      if (!container.value || validCount.value < 2 || typeof echarts === 'undefined') return;
      chartInstance = echarts.init(container.value, null, { width: 80, height: 24 });
      chartInstance.setOption({
        animation: false,
        grid: { left: 0, right: 0, top: 2, bottom: 2 },
        xAxis: { type: 'category', show: false, data: points.value.map((_, i) => i), boundaryGap: false },
        yAxis: { type: 'value', show: false, scale: true },
        series: [{
          type: 'line',
          data: points.value,
          symbol: 'none',
          connectNulls: false,
          lineStyle: { width: 1.5, color: '#3b82f6' },
          areaStyle: { color: 'rgba(59,130,246,0.1)' }
        }]
      });
    }
    function dispose() {
      if (chartInstance) { chartInstance.dispose(); chartInstance = null; }
    }
    function onClick() {
      if (props.subjectId && props.testItemId) {
        emit('navigate', { subjectId: props.subjectId, testItemId: props.testItemId });
      }
    }
    Vue.onMounted(() => Vue.nextTick(initChart));
    Vue.watch(() => props.data, () => { dispose(); Vue.nextTick(initChart); });
    Vue.onUnmounted(dispose);
    return { container, onClick, validCount };
  }
});
