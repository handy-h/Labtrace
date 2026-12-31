// subject-selector.js — 受检者切换选择器组件
const SubjectSelector = Vue.defineComponent({
  name: 'SubjectSelector',
  props: {
    subjects: { type: Array, default: () => [] },
    currentId: { type: [Number, String], default: null },
    currentName: { type: String, default: '未选择' },
  },
  emits: ['change'],
  template: `
  <div ref="rootEl" class="relative">
    <button type="button" class="cursor-pointer hover:text-white bg-transparent border-0 text-inherit" @click="open = !open" aria-haspopup="listbox" :aria-expanded="open">
      受检者: <span :class="currentId ? 'text-blue-400' : ''">{{currentId ? currentName : '未选择'}}</span>
    </button>
    <div v-if="open" class="absolute right-0 top-full mt-2 w-56 bg-white rounded-lg shadow-lg border z-50 text-slate-800" role="listbox" aria-label="选择受检者">
      <div class="p-2">
        <input v-model="filterText" placeholder="搜索受检者..." aria-label="搜索受检者" class="w-full border rounded px-2 py-1 text-sm" @click.stop>
      </div>
      <div class="max-h-60 overflow-auto">
        <div v-if="currentId" @click="clearSelection"
             class="px-3 py-2 text-sm cursor-pointer hover:bg-blue-50 text-slate-500 border-b">
          ✕ 取消选择（未选择）
        </div>
        <div v-for="s in filteredSubjects" :key="s.id"
             @click="select(s)"
             :class="['px-3 py-2 text-sm cursor-pointer hover:bg-blue-50', s.id == currentId ? 'bg-blue-100 font-medium' : '']">
          {{s.name}} <span class="text-slate-400 text-xs">({{s.gender}})</span>
        </div>
        <div v-if="!filteredSubjects.length" class="px-3 py-2 text-sm text-slate-400">无匹配结果</div>
      </div>
    </div>
  </div>`,
  setup(props, { emit }) {
    const open = Vue.ref(false);
    const filterText = Vue.ref('');
    const rootEl = Vue.ref(null);

    const filteredSubjects = Vue.computed(() => {
      const list = props.subjects || [];
      if (!filterText.value) return list;
      const q = filterText.value.toLowerCase();
      return list.filter(s => (s.name || '').toLowerCase().includes(q));
    });

    function select(s) {
      emit('change', s.id, s.name);
      open.value = false;
      filterText.value = '';
    }
    function clearSelection() {
      emit('change', null, '未选择');
      open.value = false;
      filterText.value = '';
    }
    function close() { open.value = false; }
    // 外部点击：以组件根元素 contains 判断（不用 closest('.relative') 误判其他 relative 元素）
    function onClickDocument(e) {
      if (open.value && rootEl.value && !rootEl.value.contains(e.target)) open.value = false;
    }
    Vue.onMounted(() => document.addEventListener('click', onClickDocument));
    Vue.onUnmounted(() => document.removeEventListener('click', onClickDocument));

    return { open, filterText, filteredSubjects, select, clearSelection, close, rootEl };
  }
});
