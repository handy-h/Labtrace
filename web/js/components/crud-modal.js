// crud-modal.js — 通用CRUD弹窗组件
const CrudModal = Vue.defineComponent({
  name: 'CrudModal',
  props: {
    title: { type: String, default: '' },
    visible: { type: Boolean, default: false },
    width: { type: String, default: 'w-96' },
    hideFooter: { type: Boolean, default: false },
    saving: { type: Boolean, default: false },
  },
  emits: ['close', 'save'],
  template: `
  <div v-if="visible" class="modal-overlay" @mousedown.self="tryClose">
    <div ref="rootEl" :class="['modal-content', width]" role="dialog" aria-modal="true" :aria-label="title">
      <h2 class="modal-title">{{title}}</h2>
      <slot></slot>
      <div v-if="!hideFooter" class="modal-footer">
        <button type="button" @click="tryClose" :disabled="saving" class="btn btn-secondary">取消</button>
        <button type="button" @click="trySave" :disabled="saving" class="btn btn-primary">{{saving ? '保存中…' : '保存'}}</button>
      </div>
    </div>
  </div>`,
  setup(props, { emit }) {
    const rootEl = Vue.ref(null);
    // 内部防重复：父组件未传 saving 时，短时间内重复点击只发一次 save
    let saveLockUntil = 0;
    function trySave() {
      if (props.saving) return;
      const now = Date.now();
      if (now < saveLockUntil) return;
      saveLockUntil = now + 800;
      emit('save');
    }
    function tryClose() { if (!props.saving) emit('close'); }
    function onKeydown(e) {
      if (e.key === 'Escape' && props.visible) tryClose();
    }
    // label 关联：为无 id/aria-label 的表单字段补 id 与 aria-label（取 placeholder 或相邻 label）
    function enhanceFields() {
      if (!rootEl.value) return;
      const fields = rootEl.value.querySelectorAll('input, select, textarea');
      fields.forEach((el, i) => {
        if (!el.id) el.id = 'crud-field-' + Math.random().toString(36).slice(2, 8) + '-' + i;
        const hasLabel = rootEl.value.querySelector('label[for="' + el.id + '"]');
        if (!hasLabel && !el.getAttribute('aria-label')) {
          const hint = el.getAttribute('placeholder') || el.getAttribute('name');
          if (hint) el.setAttribute('aria-label', hint);
        }
      });
      const first = rootEl.value.querySelector('input, select, textarea');
      if (first) first.focus();
    }
    Vue.watch(() => props.visible, (v) => { if (v) Vue.nextTick(enhanceFields); });
    Vue.onMounted(() => document.addEventListener('keydown', onKeydown));
    Vue.onUnmounted(() => document.removeEventListener('keydown', onKeydown));
    return { rootEl, trySave, tryClose };
  }
});
