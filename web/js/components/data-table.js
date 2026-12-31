// data-table.js — 通用数据表格组件
const DataTable = Vue.defineComponent({
  name: 'DataTable',
  props: {
    columns: { type: Array, required: true },
    // columns: [{ key, label, align?, mono?, muted?, truncate?, width?, sortable? }]
    data: { type: Array, default: () => [] },
    striped: { type: Boolean, default: false },
    compact: { type: Boolean, default: false },
    emptyText: { type: String, default: '暂无数据' },
    rowKey: { type: String, default: 'id' },
    sortField: { type: String, default: '' },
    sortOrder: { type: String, default: '' },
    highlightId: { type: [Number, String], default: null },
  },
  emits: ['row-click', 'update:sortField', 'update:sortOrder', 'sort'],
  template: `
    <div class="table-wrap">
      <table :class="['lt-table', { striped, compact }]">
        <thead>
          <tr>
            <th v-for="col in columns" :key="col.key"
                :style="col.width ? { width: col.width } : {}"
                :class="{ 'cell-center': col.align === 'center', 'cell-right': col.align === 'right' }"
                :aria-sort="col.sortable && sortField === col.key ? (sortOrder === 'asc' ? 'ascending' : 'descending') : undefined">
              <button v-if="col.sortable" type="button" class="sort-btn" @click="toggleSort(col.key)"
                      :aria-label="'按' + col.label + '排序'">
                {{ col.label }}
                <span v-if="sortField === col.key" style="margin-left: 4px; font-size: 0.75rem" aria-hidden="true">
                  {{ sortOrder === 'asc' ? '▲' : '▼' }}
                </span>
              </button>
              <template v-else>{{ col.label }}</template>
            </th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="!data.length">
            <td :colspan="columns.length" class="empty-state">{{ emptyText }}</td>
          </tr>
          <tr v-for="(row, idx) in data" :key="row[rowKey] ?? idx"
              :data-row-id="row[rowKey]"
              @click="$emit('row-click', row)"
              :class="{ 'cursor-pointer': $attrs.onRowClick, 'row-highlighted': highlightId != null && String(row[rowKey]) === String(highlightId) }">
            <td v-for="col in columns" :key="col.key"
                :class="{
                  'cell-mono': col.mono,
                  'cell-medium': col.medium,
                  'cell-center': col.align === 'center',
                  'cell-right': col.align === 'right',
                  'cell-muted': col.muted,
                  'cell-truncate': col.truncate,
                }">
              <slot :name="'cell-' + col.key" :row="row" :value="row[col.key]" :index="idx">
                {{ row[col.key] ?? '-' }}
              </slot>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  `,
  methods: {
    toggleSort(key) {
      const order = this.sortField === key ? (this.sortOrder === 'asc' ? 'desc' : 'asc') : 'desc';
      this.$emit('update:sortField', key);
      this.$emit('update:sortOrder', order);
      // 单一 sort 事件：父组件只监听它即可，避免 field/order 两次触发两次请求
      this.$emit('sort', { field: key, order });
    }
  }
});
