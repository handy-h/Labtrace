// test-items.js — 检验项目库视图
const TestItemsView = Vue.defineComponent({
  template: `
  <div class="page">
    <h1 class="page-title">检验项目库</h1>
    <div v-if="error" role="alert" class="error-banner" style="margin: 0 0 1rem">{{error}}
      <button type="button" class="btn-ghost" @click="load">重试</button>
    </div>

    <!-- 统计卡片 -->
    <div class="stats-grid">
      <div class="stat-card">
        <div class="stat-label">标准项目（当前筛选）</div>
        <div class="stat-value">{{items.length}}</div>
      </div>
      <div class="stat-card">
        <div class="stat-label">单位转换</div>
        <div class="stat-value">{{conversions.length}}</div>
      </div>
      <div class="stat-card">
        <div class="stat-label">计算规则</div>
        <div class="stat-value">{{calcRules.length}}</div>
      </div>
      <div class="stat-card">
        <div class="stat-label">医院规则</div>
        <div class="stat-value">{{hospitalRules.length}}</div>
      </div>
    </div>

    <!-- 检验项目表 -->
    <div class="card">
      <div class="toolbar">
        <select v-model="category" @change="loadItems" class="form-select" style="width: auto" aria-label="按分类筛选">
          <option value="">全部分类</option><option v-for="cat in categories" :key="cat" :value="cat">{{cat}}</option>
        </select>
        <span class="text-xs" style="color: var(--color-text-muted)">当前筛选 {{items.length}} 项</span>
        <button @click="showAddItem = true" class="btn btn-primary btn-sm">+ 新增项目</button>
      </div>
      <data-table :columns="itemColumns" :data="items" :highlight-id="highlightId" :empty-text="error ? '加载失败' : '暂无项目'">
        <template #cell-code="{ row }">
          <span class="cell-mono">{{row.code}}</span>
        </template>
        <template #cell-standard_name="{ row }">
          <span class="cell-medium">{{row.standard_name}}</span>
        </template>
        <template #cell-actions="{ row }">
          <button @click="viewAliases(row)" class="btn-ghost">别名</button>
          <button @click="viewRefIntervals(row)" class="btn-ghost">参考区间</button>
          <button @click="openEditItem(row)" class="btn-ghost">编辑</button>
          <button @click="deleteItem(row.id)" class="btn-ghost danger">删除</button>
        </template>
      </data-table>
    </div>

    <!-- 单位转换 -->
    <div class="card" style="margin-top: var(--card-gap)">
      <div class="toolbar">
        <h2 class="page-subtitle" style="margin-bottom: 0">单位转换规则</h2>
        <button @click="openUcModal(null)" class="btn btn-primary btn-sm">+ 新增</button>
      </div>
      <data-table :columns="ucColumns" :data="conversions" empty-text="暂无转换规则">
        <template #cell-formula="{ row }">
          <span class="cell-mono">{{row.formula}}</span>
        </template>
        <template #cell-example="{ row }">
          {{row.example_input}} → {{row.example_output}}
        </template>
        <template #cell-actions="{ row }">
          <button @click="openUcModal(row)" class="btn-ghost">编辑</button>
          <button @click="deleteUc(row.id)" class="btn-ghost danger">删除</button>
        </template>
      </data-table>
    </div>

    <!-- 计算规则 -->
    <div class="card" style="margin-top: var(--card-gap)">
      <div class="toolbar">
        <h2 class="page-subtitle" style="margin-bottom: 0">计算校验规则</h2>
        <button @click="openCrModal(null)" class="btn btn-primary btn-sm">+ 新增</button>
      </div>
      <data-table :columns="crColumns" :data="calcRules" empty-text="暂无规则">
        <template #cell-formula="{ row }">
          <span class="cell-mono">{{row.formula}}</span>
        </template>
        <template #cell-actions="{ row }">
          <button @click="openCrModal(row)" class="btn-ghost">编辑</button>
          <button @click="deleteCr(row.id)" class="btn-ghost danger">删除</button>
        </template>
      </data-table>
    </div>

    <!-- 医院解析规则 -->
    <div class="card" style="margin-top: var(--card-gap)">
      <div class="toolbar">
        <h2 class="page-subtitle" style="margin-bottom: 0">医院解析规则</h2>
        <select v-model="hrHospitalId" @change="loadHospitalRules" class="form-select" style="width: auto">
          <option value="">全部医院</option><option v-for="h in hospitals" :key="h.id" :value="h.id">{{h.name}}</option>
        </select>
        <button @click="openHrModal(null)" class="btn btn-primary btn-sm">+ 新增</button>
      </div>
      <data-table :columns="hrColumns" :data="hospitalRules" empty-text="暂无规则">
        <template #cell-hospital_name="{ row }">
          {{row.hospital_name || row.hospital_id}}
        </template>
        <template #cell-column_mappings="{ row }">
          <span class="cell-mono text-xs cell-truncate">{{row.column_mappings}}</span>
        </template>
        <template #cell-actions="{ row }">
          <button @click="openHrModal(row)" class="btn-ghost">编辑</button>
          <button @click="deleteHr(row.id)" class="btn-ghost danger">删除</button>
        </template>
      </data-table>
    </div>

    <!-- ===== 弹窗区域 ===== -->

    <datalist id="test-item-categories"><option v-for="cat in categories" :key="cat" :value="cat"></option></datalist>
    <!-- 新增项目 -->
    <crud-modal title="新增检验项目" :visible="showAddItem" :saving="saving" @close="showAddItem=false" @save="addItem">
      <input v-model="newItem.code" placeholder="编码" class="form-input mb-2">
      <input v-model="newItem.standard_name" placeholder="标准名称" class="form-input mb-2">
      <input v-model="newItem.category" placeholder="分类（可输入新分类）" class="form-input mb-2" list="test-item-categories" aria-label="分类">
      <input v-model="newItem.default_unit" placeholder="默认单位" class="form-input mb-2">
      <select v-model="newItem.value_type" class="form-select">
        <option value="numeric">数值型</option><option value="titer">滴度型</option><option value="qualitative">半定量</option>
      </select>
    </crud-modal>

    <!-- 编辑项目 -->
    <crud-modal title="编辑检验项目" :visible="showEditItem" :saving="saving" @close="showEditItem=false" @save="saveEditItem">
      <input v-model="editItemForm.code" placeholder="编码" class="form-input mb-2">
      <input v-model="editItemForm.standard_name" placeholder="标准名称" class="form-input mb-2">
      <input v-model="editItemForm.category" placeholder="分类（可输入新分类）" class="form-input mb-2" list="test-item-categories" aria-label="分类">
      <input v-model="editItemForm.default_unit" placeholder="默认单位" class="form-input mb-2">
      <select v-model="editItemForm.value_type" class="form-select">
        <option value="numeric">数值型</option><option value="titer">滴度型</option><option value="qualitative">半定量</option>
      </select>
    </crud-modal>

    <!-- 别名管理 -->
    <div v-if="showAliasModal" class="modal-overlay" @mousedown.self="showAliasModal=false">
      <div class="modal-content w-[500px]">
        <h2 class="modal-title">别名管理 — {{aliasTargetItem.standard_name}}</h2>
        <data-table :columns="aliasTableColumns" :data="aliasList" compact empty-text="暂无别名">
          <template #cell-actions="{ row }">
            <button @click="deleteAlias(row.id)" class="btn-ghost danger">删除</button>
          </template>
        </data-table>
        <div class="form-row" style="margin-top: 0.75rem">
          <input v-model="aliasForm.alias_name" placeholder="别名名称" class="form-input" style="flex:1">
          <select v-model="aliasForm.hospital_id" class="form-select" style="width: auto">
            <option value="">无医院</option><option v-for="h in hospitals" :key="h.id" :value="h.id">{{h.name}}</option>
          </select>
          <button @click="addAlias" :disabled="saving" class="btn btn-primary btn-sm">{{saving ? '新增中…' : '新增'}}</button>
        </div>
        <div class="modal-footer">
          <button @click="showAliasModal=false" class="btn btn-secondary">关闭</button>
        </div>
      </div>
    </div>

    <!-- 参考区间管理 -->
    <div v-if="showRefModal" class="modal-overlay" @mousedown.self="showRefModal=false">
      <div class="modal-content w-[600px]">
        <h2 class="modal-title">参考区间 — {{refTargetItem.standard_name}}</h2>
        <data-table :columns="refTableColumns" :data="refList" compact empty-text="暂无参考区间">
          <template #cell-age_range="{ row }">
            {{row.age_min != null ? row.age_min : '不限'}}-{{row.age_max != null ? row.age_max : '不限'}}{{row.age_unit || '岁'}}
          </template>
          <template #cell-value_min="{ row }">
            {{row.value_min != null ? row.value_min : '-'}}
          </template>
          <template #cell-value_max="{ row }">
            {{row.value_max != null ? row.value_max : '-'}}
          </template>
          <template #cell-actions="{ row }">
            <button @click="openEditRef(row)" class="btn-ghost">编辑</button>
            <button @click="deleteRef(row.id)" class="btn-ghost danger">删除</button>
          </template>
        </data-table>

        <div class="modal-footer" style="flex-direction: column; align-items: stretch">
          <h3 class="text-sm font-semibold mb-2">{{editingRefId ? '编辑' : '新增'}}参考区间</h3>
          <div class="grid grid-cols-3 gap-2 mb-2">
            <select v-model="refForm.gender" class="form-select">
              <option value="不限">不限</option><option value="男">男</option><option value="女">女</option>
            </select>
            <input v-model.number="refForm.age_min" type="number" step="any" placeholder="年龄下限（留空=不限）" class="form-input">
            <input v-model.number="refForm.age_max" type="number" step="any" placeholder="年龄上限（留空=不限）" class="form-input">
          </div>
          <div class="grid grid-cols-3 gap-2 mb-2">
            <input v-model.number="refForm.value_min" type="number" step="any" placeholder="下限值（留空=不限）" class="form-input">
            <input v-model.number="refForm.value_max" type="number" step="any" placeholder="上限值（留空=不限）" class="form-input">
            <select v-model="refForm.value_type" class="form-select">
              <option value="numeric">数值型</option><option value="titer">滴度型</option><option value="qualitative">半定量</option>
            </select>
          </div>
          <div v-if="refForm.value_type === 'qualitative'" class="mb-2">
            <input v-model="refForm.qualitative_value" placeholder="定性值(如: 阴性)" class="form-input">
          </div>
          <div class="flex gap-2 justify-end">
            <button v-if="editingRefId" @click="cancelEditRef" class="btn btn-secondary btn-sm">取消编辑</button>
            <button @click="saveRef" :disabled="saving" class="btn btn-primary btn-sm">{{saving ? '保存中…' : (editingRefId ? '更新' : '新增')}}</button>
          </div>
        </div>
        <div class="modal-footer">
          <button @click="showRefModal=false" class="btn btn-secondary">关闭</button>
        </div>
      </div>
    </div>

    <!-- 单位转换弹窗 -->
    <crud-modal :title="(editingUcId ? '编辑' : '新增') + '单位转换'" :visible="showUcModal" :saving="saving" @close="showUcModal=false" @save="saveUc">
      <select v-model="ucForm.test_item_id" class="form-select mb-2">
        <option value="">选择项目</option><option v-for="it in items" :key="it.id" :value="it.id">{{it.standard_name}}</option>
      </select>
      <input v-model="ucForm.source_unit" placeholder="源单位" class="form-input mb-2">
      <input v-model="ucForm.target_unit" placeholder="目标单位" class="form-input mb-2">
      <input v-model="ucForm.formula" placeholder="公式 (如: x*18)" class="form-input mb-2">
      <input v-model.number="ucForm.example_input" type="number" step="any" placeholder="示例输入（数字）" class="form-input mb-2">
      <input v-model.number="ucForm.example_output" type="number" step="any" placeholder="示例输出（数字）" class="form-input">
    </crud-modal>

    <!-- 计算规则弹窗 -->
    <crud-modal :title="(editingCrId ? '编辑' : '新增') + '计算规则'" :visible="showCrModal" :saving="saving" @close="showCrModal=false" @save="saveCr">
      <input v-model="crForm.name" placeholder="规则名称" class="form-input mb-2">
      <input v-model="crForm.formula" placeholder="公式 (如: TP=ALB+GLOB)" class="form-input mb-2">
      <input v-model.number="crForm.threshold" type="number" step="any" placeholder="偏差阈值（数字）" class="form-input mb-2">
    </crud-modal>

    <!-- 医院规则弹窗 -->
    <crud-modal :title="(editingHrId ? '编辑' : '新增') + '医院解析规则'" :visible="showHrModal" :saving="saving" @close="showHrModal=false" @save="saveHr">
      <select v-model="hrForm.hospital_id" class="form-select mb-2">
        <option value="">选择医院</option><option v-for="h in hospitals" :key="h.id" :value="h.id">{{h.name}}</option>
      </select>
      <input v-model="hrForm.rule_name" placeholder="规则名称" class="form-input mb-2">
      <textarea v-model="hrForm.column_mappings" placeholder="列映射 (JSON)" class="form-input mb-2" rows="3"></textarea>
    </crud-modal>
  </div>`,
  setup() {
    const items = Vue.ref([]);
    const allItems = Vue.ref([]); // 全量（生成分类下拉）
    const conversions = Vue.ref([]);
    const calcRules = Vue.ref([]);
    const hospitalRules = Vue.ref([]);
    const hospitals = Vue.ref([]);
    const category = Vue.ref('');
    const error = Vue.ref('');
    const saving = Vue.ref(false);
    const highlightId = Vue.ref(null);
    let itemSeq = 0;

    const categories = Vue.computed(() => {
      const cats = [...new Set(allItems.value.map(it => it.category).filter(Boolean))];
      cats.sort();
      return cats;
    });

    const itemColumns = [
      { key: 'code', label: '编码', mono: true },
      { key: 'standard_name', label: '标准名称', medium: true },
      { key: 'category', label: '分类' },
      { key: 'default_unit', label: '默认单位' },
      { key: 'value_type', label: '类型' },
      { key: 'actions', label: '操作', width: '14rem' },
    ];
    const ucColumns = [
      { key: 'test_item_id', label: '项目ID', align: 'center' },
      { key: 'source_unit', label: '源单位' },
      { key: 'target_unit', label: '目标单位' },
      { key: 'formula', label: '公式', mono: true },
      { key: 'example', label: '示例' },
      { key: 'actions', label: '操作', width: '8rem' },
    ];
    const crColumns = [
      { key: 'name', label: '名称' },
      { key: 'formula', label: '公式', mono: true },
      { key: 'threshold', label: '阈值', align: 'center' },
      { key: 'actions', label: '操作', width: '8rem' },
    ];
    const hrColumns = [
      { key: 'hospital_name', label: '医院' },
      { key: 'rule_name', label: '规则名称' },
      { key: 'column_mappings', label: '列映射', truncate: true },
      { key: 'actions', label: '操作', width: '8rem' },
    ];
    const aliasTableColumns = [
      { key: 'alias_name', label: '别名' },
      { key: 'hospital_name', label: '来源医院' },
      { key: 'actions', label: '操作', width: '6rem' },
    ];
    const refTableColumns = [
      { key: 'gender', label: '性别', align: 'center' },
      { key: 'age_range', label: '年龄范围' },
      { key: 'value_min', label: '下限', align: 'center' },
      { key: 'value_max', label: '上限', align: 'center' },
      { key: 'value_type', label: '类型' },
      { key: 'actions', label: '操作', width: '8rem' },
    ];

    const showAddItem = Vue.ref(false);
    const newItem = Vue.ref({ code: '', standard_name: '', category: '', default_unit: '', value_type: 'numeric' });
    const showEditItem = Vue.ref(false);
    const editItemForm = Vue.ref({});
    const editingItemId = Vue.ref(null);

    const showAliasModal = Vue.ref(false);
    const aliasTargetItem = Vue.ref({});
    const aliasList = Vue.ref([]);
    const aliasForm = Vue.ref({ alias_name: '', hospital_id: '' });

    const showRefModal = Vue.ref(false);
    const refTargetItem = Vue.ref({});
    const refList = Vue.ref([]);
    const emptyRefForm = () => ({ gender: '不限', age_min: '', age_max: '', value_min: '', value_max: '', value_type: 'numeric', qualitative_value: '' });
    const refForm = Vue.ref(emptyRefForm());
    const editingRefId = Vue.ref(null);

    const showUcModal = Vue.ref(false);
    const ucForm = Vue.ref({ test_item_id: '', source_unit: '', target_unit: '', formula: '', example_input: '', example_output: '' });
    const editingUcId = Vue.ref(null);

    const showCrModal = Vue.ref(false);
    const crForm = Vue.ref({ name: '', formula: '', threshold: '' });
    const editingCrId = Vue.ref(null);

    const showHrModal = Vue.ref(false);
    const hrForm = Vue.ref({ hospital_id: '', rule_name: '', column_mappings: '{}' });
    const editingHrId = Vue.ref(null);
    const hrHospitalId = Vue.ref('');

    function fail(prefix, e) { if (e) error.value = prefix + '：' + (e.message || '未知错误'); }

    async function loadItems() {
      const my = ++itemSeq;
      try {
        const list = await fetchAllList((page, page_size) =>
          api.listTestItems({ category: category.value || null, page, page_size }));
        if (my !== itemSeq) return;
        items.value = list;
        if (!category.value) allItems.value = items.value;
        error.value = '';
        if (highlightId.value != null) scrollToHighlighted();
      } catch (e) {
        if (my !== itemSeq) return;
        items.value = [];
        fail('检验项目加载失败', e);
      }
    }
    function load() {
      loadItems();
      api.listUnitConversions().then(r => { conversions.value = unwrapList(r); }).catch(e => fail('单位转换加载失败', e));
      api.listCalcRules().then(r => { calcRules.value = unwrapList(r); }).catch(e => fail('计算规则加载失败', e));
      api.listHospitals().then(r => { hospitals.value = unwrapList(r); }).catch(e => fail('医院加载失败', e));
      loadHospitalRules();
    }
    function loadHospitalRules() {
      api.listHospitalRules(hrHospitalId.value || null)
        .then(r => { hospitalRules.value = unwrapList(r); })
        .catch(e => fail('医院规则加载失败', e));
    }

    // 通用保存包装：防重复 + catch 提示
    async function guard(fn, failText) {
      if (saving.value) return false;
      saving.value = true;
      try { await fn(); return true; }
      catch (e) { notifyError(e, failText); return false; }
      finally { saving.value = false; }
    }

    async function addItem() {
      const ok = await guard(async () => {
        await api.createTestItem(newItem.value);
        showAddItem.value = false;
        newItem.value = { code: '', standard_name: '', category: '', default_unit: '', value_type: 'numeric' };
        category.value = '';
        load();
      }, '新增项目失败');
      return ok;
    }
    function openEditItem(it) {
      editingItemId.value = it.id;
      editItemForm.value = deepClone(it);
      showEditItem.value = true;
    }
    async function saveEditItem() {
      await guard(async () => {
        await api.updateTestItem(editingItemId.value, editItemForm.value);
        showEditItem.value = false; load();
      }, '更新项目失败');
    }
    async function deleteItem(id) {
      if (!confirm('确认删除？')) return;
      await guard(async () => { await api.deleteTestItem(id); load(); }, '删除项目失败');
    }

    async function viewAliases(it) {
      aliasTargetItem.value = it;
      aliasForm.value = { alias_name: '', hospital_id: '' };
      aliasList.value = [];
      showAliasModal.value = true;
      try { aliasList.value = unwrapList(await api.listAliases(it.id)); }
      catch (e) { notifyError(e, '别名加载失败'); }
    }
    async function refreshAliases() {
      aliasList.value = unwrapList(await api.listAliases(aliasTargetItem.value.id));
    }
    async function addAlias() {
      if (!aliasForm.value.alias_name.trim()) return alert('请输入别名');
      await guard(async () => {
        await api.createAlias(aliasTargetItem.value.id, {
          alias_name: aliasForm.value.alias_name.trim(),
          hospital_id: aliasForm.value.hospital_id === '' ? null : Number(aliasForm.value.hospital_id),
        });
        aliasForm.value = { alias_name: '', hospital_id: '' };
        await refreshAliases();
      }, '新增别名失败');
    }
    async function deleteAlias(id) {
      if (!confirm('确认删除？')) return;
      await guard(async () => { await api.deleteAlias(id); await refreshAliases(); }, '删除别名失败');
    }

    async function viewRefIntervals(it) {
      refTargetItem.value = it;
      refForm.value = emptyRefForm();
      editingRefId.value = null;
      refList.value = [];
      showRefModal.value = true;
      try { refList.value = unwrapList(await api.listRefIntervals(it.id)); }
      catch (e) { notifyError(e, '参考区间加载失败'); }
    }
    function openEditRef(ri) {
      editingRefId.value = ri.id;
      refForm.value = {
        gender: ri.gender || '不限',
        age_min: ri.age_min != null ? ri.age_min : '',
        age_max: ri.age_max != null ? ri.age_max : '',
        value_min: ri.value_min != null ? ri.value_min : '',
        value_max: ri.value_max != null ? ri.value_max : '',
        value_type: ri.value_type || 'numeric',
        qualitative_value: ri.qualitative_value || '',
      };
    }
    function cancelEditRef() {
      editingRefId.value = null;
      refForm.value = emptyRefForm();
    }
    async function refreshRefs() {
      refList.value = unwrapList(await api.listRefIntervals(refTargetItem.value.id));
    }
    async function saveRef() {
      const f = refForm.value;
      const payload = {
        gender: f.gender,
        age_min: toNumberOrNull(f.age_min),
        age_max: toNumberOrNull(f.age_max),
        value_min: toNumberOrNull(f.value_min),
        value_max: toNumberOrNull(f.value_max),
        value_type: f.value_type,
        qualitative_value: f.qualitative_value || '',
      };
      for (const [k, label] of [['age_min','年龄下限'],['age_max','年龄上限'],['value_min','下限值'],['value_max','上限值']]) {
        if (payload[k] !== null && isNaN(payload[k])) return alert(label + '必须是数字');
      }
      // 年龄相等允许，仅 min>max 不允许
      if (payload.age_min !== null && payload.age_max !== null && payload.age_min > payload.age_max) {
        return alert('年龄下限不能大于上限');
      }
      if (payload.value_min !== null && payload.value_max !== null && payload.value_min > payload.value_max) {
        return alert('参考区间下限不能大于上限');
      }
      await guard(async () => {
        if (editingRefId.value) await api.updateRefInterval(editingRefId.value, payload);
        else await api.createRefInterval(refTargetItem.value.id, payload);
        cancelEditRef();
        await refreshRefs();
      }, '保存参考区间失败');
    }
    async function deleteRef(id) {
      if (!confirm('确认删除？')) return;
      await guard(async () => { await api.deleteRefInterval(id); await refreshRefs(); }, '删除参考区间失败');
    }

    function openUcModal(uc) {
      if (uc) { editingUcId.value = uc.id; ucForm.value = deepClone(uc); }
      else { editingUcId.value = null; ucForm.value = { test_item_id: '', source_unit: '', target_unit: '', formula: '', example_input: '', example_output: '' }; }
      showUcModal.value = true;
    }
    async function saveUc() {
      const payload = {
        test_item_id: ucForm.value.test_item_id === '' ? null : Number(ucForm.value.test_item_id),
        source_unit: ucForm.value.source_unit,
        target_unit: ucForm.value.target_unit,
        formula: ucForm.value.formula,
        example_input: toNumberOrNull(ucForm.value.example_input),
        example_output: toNumberOrNull(ucForm.value.example_output),
      };
      if (payload.example_input !== null && isNaN(payload.example_input)) return alert('示例输入必须是数字');
      if (payload.example_output !== null && isNaN(payload.example_output)) return alert('示例输出必须是数字');
      await guard(async () => {
        if (editingUcId.value) await api.updateUnitConversion(editingUcId.value, payload);
        else await api.createUnitConversion(payload);
        showUcModal.value = false; load();
      }, '保存单位转换失败');
    }
    async function deleteUc(id) {
      if (!confirm('确认删除？')) return;
      await guard(async () => { await api.deleteUnitConversion(id); load(); }, '删除单位转换失败');
    }

    function openCrModal(cr) {
      if (cr) { editingCrId.value = cr.id; crForm.value = { name: cr.name, formula: cr.formula, threshold: cr.threshold != null ? cr.threshold : '' }; }
      else { editingCrId.value = null; crForm.value = { name: '', formula: '', threshold: '' }; }
      showCrModal.value = true;
    }
    async function saveCr() {
      const threshold = toNumberOrNull(crForm.value.threshold);
      if (threshold !== null && isNaN(threshold)) return alert('偏差阈值必须是数字');
      const payload = { name: crForm.value.name, formula: crForm.value.formula, threshold };
      await guard(async () => {
        if (editingCrId.value) await api.updateCalcRule(editingCrId.value, payload);
        else await api.createCalcRule(payload);
        showCrModal.value = false; load();
      }, '保存计算规则失败');
    }
    async function deleteCr(id) {
      if (!confirm('确认删除？')) return;
      await guard(async () => { await api.deleteCalcRule(id); load(); }, '删除计算规则失败');
    }

    function openHrModal(hr) {
      if (hr) {
        editingHrId.value = hr.id;
        hrForm.value = { hospital_id: hr.hospital_id, rule_name: hr.rule_name, column_mappings: hr.column_mappings };
      } else {
        editingHrId.value = null;
        hrForm.value = { hospital_id: '', rule_name: '', column_mappings: '{}' };
      }
      showHrModal.value = true;
    }
    async function saveHr() {
      const payload = {
        hospital_id: hrForm.value.hospital_id === '' ? null : Number(hrForm.value.hospital_id),
        rule_name: hrForm.value.rule_name,
        column_mappings: hrForm.value.column_mappings,
      };
      await guard(async () => {
        if (editingHrId.value) await api.updateHospitalRule(editingHrId.value, payload);
        else await api.createHospitalRule(payload);
        showHrModal.value = false; loadHospitalRules();
      }, '保存医院规则失败');
    }
    async function deleteHr(id) {
      if (!confirm('确认删除？')) return;
      await guard(async () => { await api.deleteHospitalRule(id); loadHospitalRules(); }, '删除医院规则失败');
    }

    // 搜索定位：清分类筛选后高亮目标项目行
    function applySearchTarget(t) {
      if (!t || t.view !== 'test-items') return;
      highlightId.value = t.id;
      category.value = '';
      loadItems();
    }
    function onSearchTarget(e) { applySearchTarget(e.detail); }
    Vue.onMounted(() => {
      window.addEventListener('labtrace:search-target', onSearchTarget);
      load();
      const t = consumeSearchTarget('test-items');
      if (t) applySearchTarget(t);
    });
    Vue.onUnmounted(() => window.removeEventListener('labtrace:search-target', onSearchTarget));

    return {
      items, conversions, calcRules, hospitalRules, hospitals, category, categories,
      error, saving, highlightId,
      itemColumns, ucColumns, crColumns, hrColumns, aliasTableColumns, refTableColumns,
      showAddItem, newItem, addItem,
      showEditItem, editItemForm, openEditItem, saveEditItem, deleteItem,
      showAliasModal, aliasTargetItem, aliasList, aliasForm, viewAliases, addAlias, deleteAlias,
      showRefModal, refTargetItem, refList, refForm, editingRefId, viewRefIntervals, openEditRef, cancelEditRef, saveRef, deleteRef,
      showUcModal, ucForm, editingUcId, openUcModal, saveUc, deleteUc,
      showCrModal, crForm, editingCrId, openCrModal, saveCr, deleteCr,
      showHrModal, hrForm, editingHrId, hrHospitalId, openHrModal, saveHr, deleteHr, loadHospitalRules,
      load, loadItems
    };
  }
});
