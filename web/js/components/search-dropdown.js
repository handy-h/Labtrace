// search-dropdown.js — 全局搜索下拉面板组件
const SearchDropdown = Vue.defineComponent({
  name: 'SearchDropdown',
  props: {
    query: { type: String, default: '' },
  },
  emits: ['navigate'],
  template: `
  <div ref="rootEl" v-if="visible && query" class="absolute top-full left-0 right-0 mt-1 bg-white rounded-lg shadow-lg border max-h-80 overflow-auto z-50" role="listbox" aria-label="搜索结果">
    <div v-if="loading" class="p-3 text-sm text-slate-400">搜索中...</div>
    <div v-else-if="error" class="p-3 text-sm text-red-500">{{error}}</div>
    <template v-else>
      <div v-if="results.subjects.length" class="border-b">
        <div class="px-3 py-1.5 text-xs text-slate-500 bg-slate-50 font-semibold">受检者</div>
        <div v-for="s in results.subjects" :key="'s-'+s.id"
             @click="clickItem('subjects', s.id, s.name)"
             class="px-3 py-2 text-sm hover:bg-blue-50 cursor-pointer flex items-center gap-2">
          <span class="text-slate-400">👤</span><span>{{s.name}}</span>
        </div>
      </div>
      <div v-if="results.testItems.length" class="border-b">
        <div class="px-3 py-1.5 text-xs text-slate-500 bg-slate-50 font-semibold">检验项目</div>
        <div v-for="it in results.testItems" :key="'t-'+it.id"
             @click="clickItem('test-items', it.id, it.standard_name)"
             class="px-3 py-2 text-sm hover:bg-blue-50 cursor-pointer flex items-center gap-2">
          <span class="text-slate-400">🧪</span><span>{{it.standard_name}}</span>
          <span v-if="it.code" class="text-slate-400 text-xs">{{it.code}}</span>
        </div>
      </div>
      <div v-if="!results.subjects.length && !results.testItems.length" class="p-3 text-sm text-slate-400">未找到匹配结果</div>
    </template>
  </div>`,
  setup(props, { emit }) {
    const results = Vue.reactive({ subjects: [], testItems: [] });
    const loading = Vue.ref(false);
    const visible = Vue.ref(false);
    const error = Vue.ref('');
    const rootEl = Vue.ref(null);
    let seq = 0; // 竞态序号：只接受最后一次搜索的结果

    const doSearch = debounce(async (q) => {
      const my = ++seq;
      if (!q || !q.trim()) {
        results.subjects = []; results.testItems = [];
        visible.value = false; loading.value = false; error.value = '';
        return;
      }
      loading.value = true;
      visible.value = true;
      error.value = '';
      try {
        const [subjects, items] = await Promise.all([
          fetchAllList((page, page_size) => api.listSubjects({ search: q, page, page_size })),
          fetchAllList((page, page_size) => api.listTestItems({ page, page_size }))
        ]);
        if (my !== seq) return;
        results.subjects = subjects;
        const needle = q.trim().toLowerCase();
        results.testItems = items.filter(it => {
          const name = (it.standard_name || '').toLowerCase();
          const code = (it.code || '').toLowerCase(); // code 可为 null，不抛错
          return name.includes(needle) || code.includes(needle);
        });
      } catch (e) {
        if (my !== seq) return;
        results.subjects = []; results.testItems = [];
        error.value = '搜索失败：' + ((e && e.message) || '未知错误');
      } finally {
        if (my === seq) loading.value = false;
      }
    }, 300);

    Vue.watch(() => props.query, (q) => doSearch(q));

    function clickItem(view, id, name) {
      emit('navigate', view, id, name);
      visible.value = false;
    }
    function onClickOutside(e) {
      // 下拉自身之外的点击（含搜索框）关闭；搜索框重新输入会经 watch 再打开
      if (rootEl.value && !rootEl.value.contains(e.target)) visible.value = false;
    }
    Vue.onMounted(() => document.addEventListener('click', onClickOutside, true));
    Vue.onUnmounted(() => document.removeEventListener('click', onClickOutside, true));

    return { results, loading, visible, error, rootEl, clickItem };
  }
});
