// subjects.js — 受检者管理视图
const SubjectsView = Vue.defineComponent({
  template: `
  <div class="page">
    <h1 class="page-title">受检者管理</h1>
    <div v-if="error" role="alert" class="error-banner" style="margin: 0 0 1rem">{{error}}
      <button type="button" class="btn-ghost" @click="load">重试</button>
    </div>

    <!-- 搜索 + 新增 -->
    <div class="card" style="margin-bottom: var(--card-gap)">
      <div class="form-row">
        <input v-model="search" placeholder="搜索姓名" class="form-input" style="max-width: 16rem" @keyup.enter="load">
        <button @click="showForm = !showForm" class="btn btn-primary">+ 新增受检者</button>
      </div>
    </div>

    <!-- 表格 -->
    <div class="card">
      <data-table
        :columns="columns"
        :data="subjects"
        :highlight-id="highlightId"
        :empty-text="error ? '加载失败' : '暂无受检者'"
      >
        <template #cell-name="{ row }">
          <span class="cell-medium">{{row.name}}</span>
        </template>
        <template #cell-last_report_date="{ row }">
          <span class="cell-muted">{{row.last_report_date || '-'}}</span>
        </template>
        <template #cell-actions="{ row }">
          <button @click="viewDetail(row)" class="btn-ghost">详情</button>
          <button @click="openEdit(row)" class="btn-ghost">编辑</button>
          <button @click="deleteSubject(row.id)" :disabled="deletingId === row.id" class="btn-ghost danger">删除</button>
        </template>
      </data-table>
    </div>

    <!-- 新增表单 -->
    <div v-if="showForm" class="modal-overlay" @mousedown.self="showForm = false">
      <div class="modal-content w-96">
        <h2 class="modal-title">新增受检者</h2>
        <label class="form-label" :for="'subj-form-name'">姓名</label><input :id="'subj-form-name'" v-model="form.name" placeholder="姓名" class="form-input mb-2">
        <label class="form-label" :for="'subj-form-gender'">性别</label><select :id="'subj-form-gender'" v-model="form.gender" class="form-select mb-2"><option value="男">男</option><option value="女">女</option></select>
        <label class="form-label" :for="'subj-form-birth'">出生日期</label><input :id="'subj-form-birth'" v-model="form.birth_date" type="date" class="form-input mb-4">
        <div class="modal-footer" style="border-top: none; padding-top: 0">
          <button @click="showForm = false" class="btn btn-secondary">取消</button>
          <button @click="create" :disabled="saving" class="btn btn-primary">{{saving ? '保存中…' : '保存'}}</button>
        </div>
      </div>
    </div>

    <!-- 编辑弹窗 -->
    <div v-if="showEditForm" class="modal-overlay" @mousedown.self="showEditForm = false">
      <div class="modal-content w-96">
        <h2 class="modal-title">编辑受检者</h2>
        <label class="form-label" :for="'subj-editForm-name'">姓名</label><input :id="'subj-editForm-name'" v-model="editForm.name" placeholder="姓名" class="form-input mb-2">
        <label class="form-label" :for="'subj-editForm-gender'">性别</label><select :id="'subj-editForm-gender'" v-model="editForm.gender" class="form-select mb-2"><option value="男">男</option><option value="女">女</option></select>
        <label class="form-label" :for="'subj-editForm-birth'">出生日期</label><input :id="'subj-editForm-birth'" v-model="editForm.birth_date" type="date" class="form-input mb-4">
        <div class="modal-footer" style="border-top: none; padding-top: 0">
          <button @click="showEditForm = false" class="btn btn-secondary">取消</button>
          <button @click="saveEdit" :disabled="saving" class="btn btn-primary">{{saving ? '保存中…' : '保存'}}</button>
        </div>
      </div>
    </div>

    <!-- 详情弹窗 -->
    <div v-if="detail" class="modal-overlay" @mousedown.self="detail=null">
      <div class="modal-content w-[600px]">
        <h2 class="modal-title">{{detail.name}} 的档案</h2>
        <div class="grid grid-cols-3 gap-2 mb-4 text-sm">
          <div>性别: {{detail.gender}}</div>
          <div>出生日期: {{detail.birth_date}}</div>
          <div>当前年龄: {{calcAge(detail.birth_date)}}岁</div>
        </div>
        <div style="margin-bottom: 0.75rem" v-if="detailReports.length">
          <button @click="exportDetailCsv" class="btn btn-secondary btn-sm">导出CSV</button>
        </div>
        <h3 class="page-subtitle">检验记录</h3>
        <div v-if="detailReports.length">
          <data-table
            :columns="reportColumns"
            :data="detailReports"
            compact
            empty-text="暂无检验记录"
          />
        </div>
        <div v-else class="empty-state">暂无检验记录</div>
      </div>
    </div>
  </div>`,
  setup() {
    const subjects = Vue.ref([]);
    const search = Vue.ref('');
    const showForm = Vue.ref(false);
    const form = Vue.ref({ name: '', gender: '男', birth_date: '' });
    const showEditForm = Vue.ref(false);
    const editForm = Vue.ref({ name: '', gender: '男', birth_date: '' });
    const editingId = Vue.ref(null);
    const detail = Vue.ref(null);
    const detailReports = Vue.ref([]);
    const error = Vue.ref('');
    const saving = Vue.ref(false);
    const deletingId = Vue.ref(null);
    const highlightId = Vue.ref(null);
    let seq = 0;

    const columns = [
      { key: 'name', label: '姓名', medium: true },
      { key: 'gender', label: '性别' },
      { key: 'birth_date', label: '出生日期' },
      { key: 'report_count', label: '报告数', align: 'center' },
      { key: 'last_report_date', label: '最近检验', muted: true },
      { key: 'actions', label: '操作', width: '10rem' },
    ];
    const reportColumns = [
      { key: 'sample_date', label: '采样日期' },
      { key: 'hospital_name', label: '医院' },
      { key: 'ocr_status', label: '状态' },
    ];

    function dispatchChanged() {
      window.dispatchEvent(new CustomEvent('labtrace:subjects-changed'));
    }
    async function load() {
      const my = ++seq;
      try {
        const list = await fetchAllList((page, page_size) =>
          api.listSubjects({ search: search.value || null, page, page_size }));
        if (my !== seq) return;
        subjects.value = list;
        error.value = '';
        if (highlightId.value != null) scrollToHighlighted();
      } catch (e) {
        if (my !== seq) return;
        subjects.value = [];
        error.value = '受检者列表加载失败：' + ((e && e.message) || '未知错误');
      }
    }
    async function create() {
      if (saving.value) return;
      if (!form.value.name.trim()) return alert('请输入姓名');
      saving.value = true;
      try {
        await api.createSubject(form.value);
        showForm.value = false;
        form.value = { name: '', gender: '男', birth_date: '' };
        dispatchChanged();
        await load();
      } catch (e) { notifyError(e, '新增失败'); }
      finally { saving.value = false; }
    }
    function openEdit(s) {
      editingId.value = s.id;
      editForm.value = deepClone({ name: s.name, gender: s.gender, birth_date: s.birth_date });
      showEditForm.value = true;
    }
    async function saveEdit() {
      if (saving.value) return;
      saving.value = true;
      try {
        await api.updateSubject(editingId.value, editForm.value);
        showEditForm.value = false;
        dispatchChanged();
        await load();
      } catch (e) { notifyError(e, '更新失败'); }
      finally { saving.value = false; }
    }
    async function deleteSubject(id) {
      if (deletingId.value != null) return;
      if (!confirm('确认删除？')) return;
      deletingId.value = id;
      try {
        await api.deleteSubject(id);
        dispatchChanged();
        await load();
      } catch (e) { notifyError(e, '删除失败'); }
      finally { deletingId.value = null; }
    }
    async function viewDetail(s) {
      detail.value = s;
      detailReports.value = [];
      try {
        const r = await api.listReports({ subject_id: s.id, page: 1, page_size: 100 });
        detailReports.value = unwrapList(r);
      } catch (e) { notifyError(e, '检验记录加载失败'); }
    }
    function exportDetailCsv() {
      exportCsv(detail.value.name + '_检验记录', [
        { label: '采样日期', key: 'sample_date' },
        { label: '医院', key: 'hospital_name' },
        { label: '状态', key: 'ocr_status' },
      ], detailReports.value);
    }

    // 搜索定位：挂载时消费待定位信息，已挂载时监听事件
    function applySearchTarget(t) {
      if (!t || t.view !== 'subjects') return;
      highlightId.value = t.id;
      search.value = t.name || '';
      load();
    }
    function onSearchTarget(e) { applySearchTarget(e.detail); }
    Vue.onMounted(() => {
      window.addEventListener('labtrace:search-target', onSearchTarget);
      const t = consumeSearchTarget('subjects');
      if (t) applySearchTarget(t); else load();
    });
    Vue.onUnmounted(() => window.removeEventListener('labtrace:search-target', onSearchTarget));

    return { subjects, search, showForm, form, showEditForm, editForm, detail, detailReports,
      error, saving, deletingId, highlightId, columns, reportColumns,
      load, create, openEdit, saveEdit, deleteSubject, viewDetail, exportDetailCsv, calcAge };
  }
});
