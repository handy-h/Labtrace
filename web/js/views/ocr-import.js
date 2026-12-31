// ocr-import.js — OCR上传与沉浸式比对视图
const OCRImportView = Vue.defineComponent({
  template: `
  <div class="page">
    <h1 class="page-title">检验单上传与 OCR</h1>

    <!-- 上传表单 -->
    <div class="card">
      <!-- 报告类型选择 -->
      <div class="form-row" style="margin-bottom: 1rem; padding-bottom: 1rem; border-bottom: 1px solid var(--table-border)">
        <div class="form-group" style="flex: none">
          <label class="form-label">报告类型</label>
          <div class="flex gap-4">
            <label class="flex items-center gap-2 cursor-pointer">
              <input type="radio" v-model="form.report_category" value="lab" @change="onReportCategoryChange">
              <span>实验室检查</span>
            </label>
            <label class="flex items-center gap-2 cursor-pointer">
              <input type="radio" v-model="form.report_category" value="imaging" @change="onReportCategoryChange">
              <span>影像检查</span>
            </label>
          </div>
        </div>
      </div>

      <!-- 实验室检查表单 -->
      <div v-if="form.report_category === 'lab'" class="form-row">
        <div class="form-group">
          <label class="form-label">受检者</label>
          <select v-model="form.subject_id" class="form-select" style="width: 16rem">
            <option value="">请选择</option><option v-for="s in subjects" :key="s.id" :value="s.id">{{s.name}}</option>
          </select>
        </div>
        <div class="form-group">
          <label class="form-label">医院</label>
          <select v-model="form.hospital_id" class="form-select" style="width: 16rem">
            <option value="">请选择</option><option v-for="h in hospitals" :key="h.id" :value="h.id">{{h.name}}</option>
          </select>
        </div>
        <div class="form-group">
          <label class="form-label">文件</label>
          <input type="file" @change="onFileChange" accept="image/*,.pdf" multiple class="text-sm">
          <div v-if="selectedFiles.length >= 1" class="flex flex-col gap-1 mt-1" style="max-height: 6rem; overflow-y: auto; font-size: 0.75rem">
            <div v-for="(f, i) in selectedFiles" :key="f.name + '-' + f.size + '-' + i" class="flex items-center gap-2">
              <span style="color: var(--color-text-muted)">#{{i + 1}}</span>
              <span class="truncate" style="max-width: 14rem">{{ f.name }}</span>
              <span style="color: var(--color-text-muted)">{{ (f.size / 1024).toFixed(0) }}KB</span>
              <button @click="removeFile(i)" style="color: var(--color-danger); font-size: 0.65rem; background: none; border: none; cursor: pointer" onmouseover="this.style.opacity='0.7'" onmouseout="this.style.opacity='1'">x</button>
            </div>
          </div>
        </div>
        <button @click="upload" class="btn btn-primary" :disabled="uploading || batchUploading">{{ batchUploading ? '正在上传 (' + (batchCurrent + 1) + '/' + batchQueue.length + ')' : uploading ? '上传中...' : '上传' }}</button>
      </div>

      <!-- 影像检查表单 -->
      <div v-else class="form-row">
        <div class="form-group">
          <label class="form-label">受检者</label>
          <select v-model="form.subject_id" class="form-select" style="width: 16rem">
            <option value="">请选择</option><option v-for="s in subjects" :key="s.id" :value="s.id">{{s.name}}</option>
          </select>
        </div>
        <div class="form-group">
          <label class="form-label">医院</label>
          <select v-model="form.hospital_id" class="form-select" style="width: 16rem">
            <option value="">请选择</option><option v-for="h in hospitals" :key="h.id" :value="h.id">{{h.name}}</option>
          </select>
        </div>
        <div class="form-group">
          <label class="form-label">文件</label>
          <input type="file" @change="onFileChange" accept="image/*,.pdf" multiple class="text-sm">
          <div v-if="selectedFiles.length >= 1" class="flex flex-col gap-1 mt-1" style="max-height: 6rem; overflow-y: auto; font-size: 0.75rem">
            <div v-for="(f, i) in selectedFiles" :key="f.name + '-' + f.size + '-' + i" class="flex items-center gap-2">
              <span style="color: var(--color-text-muted)">#{{i + 1}}</span>
              <span class="truncate" style="max-width: 14rem">{{ f.name }}</span>
              <span style="color: var(--color-text-muted)">{{ (f.size / 1024).toFixed(0) }}KB</span>
              <button @click="removeFile(i)" style="color: var(--color-danger); font-size: 0.65rem; background: none; border: none; cursor: pointer" onmouseover="this.style.opacity='0.7'" onmouseout="this.style.opacity='1'">x</button>
            </div>
          </div>
        </div>
        <button @click="upload" class="btn btn-primary" :disabled="uploading || batchUploading">{{ batchUploading ? '正在上传 (' + (batchCurrent + 1) + '/' + batchQueue.length + ')' : uploading ? '上传中...' : '上传' }}</button>
      </div>
    </div>

    <div v-if="listError" class="card" style="margin-top: var(--card-gap); color: var(--color-danger)">{{ listError }} <button @click="retryLoad" class="btn-ghost">重试</button></div>

    <!-- 报告列表 - 实验室检查 -->
    <div v-if="labReports.length && form.report_category === 'lab'" class="card" style="margin-top: var(--card-gap)">
      <h2 class="page-subtitle">实验室检查报告列表</h2>
      <data-table :columns="reportListColumns" :data="labReports" empty-text="暂无报告">
        <template #cell-subject_name="{ row }">
          <span v-if="row.subject_name">{{ row.subject_name }}</span>
          <span v-else style="color: var(--color-text-muted)">—</span>
        </template>
        <template #cell-hospital_name="{ row }">
          <span v-if="row.hospital_name">{{ row.hospital_name }}</span>
          <span v-else style="color: var(--color-text-muted)">—</span>
        </template>
        <template #cell-ocr_status="{ row }">
          <span :class="statusClass(row.ocr_status)">{{statusText(row.ocr_status)}}</span>
        </template>
        <template #cell-categories="{ row }">
          <span v-if="row.categories" style="max-width: 8rem; display: inline-block; white-space: normal;">{{ row.categories }}</span>
          <span v-else style="color: var(--color-text-muted)">—</span>
        </template>
        <template #cell-actions="{ row }">
          <button @click="viewReport(row.id)" class="btn-ghost">查看</button>
          <button v-if="row.ocr_status==='review'" @click="openMappingWizard(row)" class="btn-ghost info">自定义映射</button>
          <button v-if="row.ocr_status==='review'" @click="doImport(row.id, row)" :disabled="isBusy('lab-' + row.id)" class="btn-ghost success">入库</button>
          <button v-if="row.ocr_status!=='processing'" @click="doReOCR(row.id)" :disabled="isBusy('lab-' + row.id)" class="btn-ghost warning">重新识别</button>
        </template>
      </data-table>
    </div>

    <!-- 报告列表 - 影像检查 -->
    <div v-if="imagingReports.length && form.report_category === 'imaging'" class="card" style="margin-top: var(--card-gap)">
      <h2 class="page-subtitle">影像检查报告列表</h2>
      <data-table :columns="imagingReportListColumns" :data="imagingReports" empty-text="暂无影像报告">
        <template #cell-subject_name="{ row }">
          <span v-if="row.subject_name">{{ row.subject_name }}</span>
          <span v-else style="color: var(--color-text-muted)">—</span>
        </template>
        <template #cell-hospital_name="{ row }">
          <span v-if="row.hospital_name">{{ row.hospital_name }}</span>
          <span v-else style="color: var(--color-text-muted)">—</span>
        </template>
        <template #cell-sample_date="{ row }">
          {{ formatDate(row.sample_date) }}
        </template>
        <template #cell-report_type="{ row }">
          <span class="px-2 py-0.5 rounded text-xs" style="background: var(--color-primary); color: white">{{ getImagingTypeName(row.report_type) }}</span>
        </template>
        <template #cell-exam_site="{ row }">
          <span v-if="row.exam_site">{{ row.exam_site }}</span>
          <span v-else style="color: var(--color-text-muted)">—</span>
        </template>
        <template #cell-diagnosis_result="{ row }">
          <span v-if="row.diagnosis_result" class="truncate" style="max-width: 20rem; display: block" :title="row.diagnosis_result">{{ row.diagnosis_result.substring(0, 50) }}{{ row.diagnosis_result.length > 50 ? '...' : '' }}</span>
          <span v-else style="color: var(--color-text-muted)">—</span>
        </template>
        <template #cell-ocr_status="{ row }">
          <span :class="statusClass(row.ocr_status)">{{statusText(row.ocr_status)}}</span>
        </template>
        <template #cell-actions="{ row }">
          <button @click="viewImagingReport(row.id)" class="btn-ghost">查看</button>
          <button v-if="row.ocr_status==='review'" @click="openImagingMappingWizard(row)" class="btn-ghost info">自定义映射</button>
          <button v-if="row.ocr_status==='review'" @click="doImportImaging(row.id)" :disabled="isBusy('imaging-' + row.id)" class="btn-ghost success">入库</button>
          <button v-if="row.ocr_status!=='processing'" @click="doReOCRImaging(row.id)" :disabled="isBusy('imaging-' + row.id)" class="btn-ghost warning">重新识别</button>
        </template>
      </data-table>
    </div>

    <!-- 报告详情弹窗（沉浸式） -->
    <div v-if="selectedReport" class="modal-overlay">
      <div class="modal-content modal-full" style="display: flex; flex-direction: column">
        <!-- Header -->
        <div class="flex items-center justify-between px-6 py-3 shrink-0" style="border-bottom: 1px solid var(--table-border)">
          <h2 class="modal-title" style="margin-bottom: 0">报告详情 #{{selectedReport.id}} <span :class="statusClass(selectedReport.ocr_status)">({{statusText(selectedReport.ocr_status)}})</span></h2>
          <span class="text-xs" style="color: var(--color-text-muted)">点击单元格即可编辑</span>
          <div class="flex gap-2">
            <button v-if="selectedReport.ocr_status === 'review'" @click="doConfirm(selectedReport.id)" :disabled="isBusy('lab-' + selectedReport.id)"
                    class="btn btn-primary btn-sm" style="background: var(--color-warning); border-color: var(--color-warning)">确认核效</button>
            <button @click="closeReport" class="btn btn-secondary btn-sm">关闭</button>
          </div>
        </div>

        <!-- Main content area -->
        <div class="flex-1 flex overflow-hidden min-h-0">
          <!-- Left: file preview -->
          <div class="relative overflow-auto" style="width: 45%" ref="imageContainer">
            <img :src="reportImageUrl" ref="imageEl" v-if="reportImageUrl && !isPdf"
                 :style="zoomLevel > 1 ? { width: 'auto', maxWidth: 'none' } : { maxWidth: '100%' }"
                 style="border: 1px solid var(--table-border); display: block" @load="onImageLoad">
            <embed :src="reportImageUrl" v-if="reportImageUrl && isPdf"
                   type="application/pdf" class="w-full" style="height: 100%; min-height: 100%; border: none">
            <div v-if="highlightRect && !isPdf" class="highlight-breathe absolute pointer-events-none border-2 border-blue-500 rounded"
                 :style="highlightStyle"></div>
            <canvas v-if="highlightRect && !isPdf" ref="magnifier"
                    class="absolute pointer-events-none border-2 border-blue-400 rounded shadow-lg"
                    :style="magnifierStyle" width="120" height="80"></canvas>
          </div>

          <!-- Right: data table -->
          <div class="overflow-auto" style="width: 55%; border-left: 1px solid var(--table-border)">
            <div class="px-4 py-2 flex items-center gap-2" style="border-bottom: 1px solid var(--table-border); background: var(--color-bg-secondary)">
              <label class="form-label" style="white-space: nowrap">检验项目分类：</label>
              <input v-model="selectedReport.categories"
                     class="form-input"
                     style="flex: 1; max-width: 200px"
                     placeholder="如：血常规、生化、免疫等"
                     @blur="saveReportCategory">
              <span v-if="!selectedReport.categories" class="text-xs" style="color: var(--color-danger)">*</span>
            </div>
            <table class="lt-table">
              <thead><tr>
                <th>项目</th><th>结果</th><th>参考区间</th><th>单位</th><th>提示符</th>
              </tr></thead>
              <tbody>
                <tr v-for="(it, idx) in selectedReport.items" :key="it.id"
                    :class="{ 'bg-blue-50': selectedRowIndex === idx }"
                    @click="selectRow(idx)" style="cursor: pointer">
                  <td class="cell-medium group relative" style="cursor: text"
                      @click.stop="startEdit(it, idx)">
                    <input v-if="editingItemId === it.id" v-model="editForm.test_item_name"
                           class="form-input" style="padding: 2px 6px; width: 100%" @keydown.enter="saveEdit(it)"
                           @keydown.escape="cancelEdit" @blur="onEditBlur" ref="editInput" autofocus>
                    <div v-else class="flex items-center gap-1 rounded border border-transparent hover:border-blue-300 hover:bg-blue-50/50 px-1 transition-all">
                      <span>{{it.test_item_name || '-'}}</span>
                      <button v-if="!it.test_item_id && it.test_item_name"
                              @click.stop="openLinkModal(it)"
                              class="text-blue-500 hover:text-blue-700 border border-blue-200 rounded px-1 hover:bg-blue-50 transition-all opacity-0 group-hover:opacity-100"
                              style="font-size: 10px">关联</button>
                      <span class="opacity-0 group-hover:opacity-100 text-blue-400" style="font-size: 10px">✎</span>
                    </div>
                  </td>
                  <td class="group relative" :class="confClass(it.confidence)"
                      style="cursor: text" @click.stop="startEdit(it, idx)">
                    <input v-if="editingItemId === it.id" v-model="editForm.original_value"
                           class="form-input" style="padding: 2px 6px; width: 5rem" @keydown.enter="saveEdit(it)"
                           @keydown.escape="cancelEdit" @blur="onEditBlur" autofocus>
                    <div v-else class="flex items-center gap-1 rounded border border-transparent hover:border-blue-300 hover:bg-blue-50/50 px-1 transition-all">
                      <span>{{it.original_value}}</span>
                      <span class="opacity-0 group-hover:opacity-100 text-blue-400" style="font-size: 10px">✎</span>
                    </div>
                  </td>
                  <td class="cell-muted group relative" style="cursor: text"
                      @click.stop="startEdit(it, idx)">
                    <input v-if="editingItemId === it.id" v-model="editForm.ref_interval_text"
                           class="form-input" style="padding: 2px 6px; width: 5rem" @keydown.enter="saveEdit(it)"
                           @keydown.escape="cancelEdit" @blur="onEditBlur" autofocus>
                    <div v-else class="flex items-center gap-1 rounded border border-transparent hover:border-blue-300 hover:bg-blue-50/50 px-1 transition-all">
                      <span>{{it.ref_interval_text || it.row_notes || '-'}}</span>
                      <span class="opacity-0 group-hover:opacity-100 text-blue-400" style="font-size: 10px">✎</span>
                    </div>
                  </td>
                  <td class="group relative" style="cursor: text"
                      @click.stop="startEdit(it, idx)">
                    <input v-if="editingItemId === it.id" v-model="editForm.original_unit"
                           class="form-input" style="padding: 2px 6px; width: 4rem" @keydown.enter="saveEdit(it)"
                           @keydown.escape="cancelEdit" @blur="onEditBlur" autofocus>
                    <div v-else class="flex items-center gap-1 rounded border border-transparent hover:border-blue-300 hover:bg-blue-50/50 px-1 transition-all">
                      <span>{{it.original_unit}}</span>
                      <span class="opacity-0 group-hover:opacity-100 text-blue-400" style="font-size: 10px">✎</span>
                    </div>
                  </td>
                  <td class="group relative" style="cursor: text"
                      @click.stop="startEdit(it, idx)">
                    <input v-if="editingItemId === it.id" v-model="editForm.flag"
                           class="form-input" style="padding: 2px 6px; width: 3rem" @keydown.enter="saveEdit(it)"
                           @keydown.escape="cancelEdit" @blur="onEditBlur" autofocus>
                    <div v-else class="flex items-center gap-1 rounded border border-transparent hover:border-blue-300 hover:bg-blue-50/50 px-1 transition-all">
                      <span v-html="flagBadge(it.flag)"></span>
                      <span class="opacity-0 group-hover:opacity-100 text-blue-400" style="font-size: 10px">✎</span>
                    </div>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
      </div>
    </div>

    <!-- 影像报告详情弹窗 -->
    <div v-if="selectedImagingReport" class="modal-overlay">
      <div class="modal-content modal-full" style="display: flex; flex-direction: column; max-width: 95vw">
        <!-- Header -->
        <div class="flex items-center justify-between px-6 py-3 shrink-0" style="border-bottom: 1px solid var(--table-border)">
          <h2 class="modal-title" style="margin-bottom: 0">
            影像报告 #{{selectedImagingReport.id}}
            <span class="px-2 py-0.5 rounded text-xs ml-2" style="background: var(--color-primary); color: white">{{ getImagingTypeName(selectedImagingReport.report_type) }}</span>
            <span :class="statusClass(selectedImagingReport.ocr_status)">({{statusText(selectedImagingReport.ocr_status)}})</span>
          </h2>
          <div class="flex gap-2">
            <button v-if="selectedImagingReport.ocr_status === 'review'" @click="doImportImaging(selectedImagingReport.id)" :disabled="isBusy('imaging-' + selectedImagingReport.id)"
                    class="btn btn-primary btn-sm" style="background: var(--color-success); border-color: var(--color-success)">确认入库</button>
            <button @click="closeImagingReport" class="btn btn-secondary btn-sm">关闭</button>
          </div>
        </div>

        <!-- Main content area -->
        <div class="flex-1 flex overflow-hidden min-h-0">
          <!-- Left: file preview -->
          <div class="relative overflow-auto" style="width: 55%; background: #1a1a2e" ref="imagingContainer">
            <img :src="imagingImageUrl" ref="imagingEl" v-if="imagingImageUrl && !isImagingPdf"
                 style="max-width: 100%; display: block; margin: 0 auto"
                 @load="onImagingImageLoad">
            <embed :src="imagingImageUrl" v-if="imagingImageUrl && isImagingPdf"
                   type="application/pdf" class="w-full" style="height: 100%; min-height: 100%; border: none">
          </div>

          <!-- Right: imaging info -->
          <div class="overflow-auto" style="width: 45%; border-left: 1px solid var(--table-border)">
            <div style="padding: 1.5rem">
              <h3 class="text-lg font-medium mb-4" style="color: var(--color-text)">基本信息</h3>
              
              <div class="info-grid mb-6">
                <div class="info-item">
                  <span class="info-label">检查日期:&nbsp;&nbsp;</span>
                  <span class="info-value">{{ formatDate(selectedImagingReport.sample_date) }}</span>
                </div>
                <div class="info-item">
                  <span class="info-label">医院:&nbsp;&nbsp;</span>
                  <span class="info-value">{{ selectedImagingReport.hospital_name || '-' }}</span>
                </div>
                <div class="info-item">
                  <span class="info-label">检查项目</span>
                  <input v-model="imagingEditForm.exam_item_name" class="form-input" style="width: 100%" @blur="saveImagingReport">
                </div>
                <div class="info-item">
                  <span class="info-label">检查号</span>
                  <input v-model="imagingEditForm.inspect_no" class="form-input" style="width: 100%" @blur="saveImagingReport">
                </div>
                <div class="info-item">
                  <span class="info-label">检查部位</span>
                  <input v-model="imagingEditForm.exam_site" class="form-input" style="width: 100%" @blur="saveImagingReport">
                </div>
              </div>

              <h3 class="text-lg font-medium mb-4" style="color: var(--color-text)">诊断结论</h3>
              <textarea v-model="imagingEditForm.diagnosis_result" class="form-input" rows="4" style="width: 100%; resize: vertical" @blur="saveImagingReport"
                        placeholder="从OCR自动提取，可手动修改"></textarea>

              <h3 class="text-lg font-medium mb-4 mt-6" style="color: var(--color-text)">影像表现</h3>
              <textarea v-model="imagingEditForm.exam_description" class="form-input" rows="6" style="width: 100%; resize: vertical" @blur="saveImagingReport"
                        placeholder="从OCR自动提取，可手动修改"></textarea>
            </div>
          </div>
        </div>
      </div>
    </div>

    <!-- 快捷键提示条 -->
    <div v-if="selectedReport" class="shortcut-hint">
      <kbd>Tab</kbd> 切换 | <kbd>Enter</kbd> 保存跳转 | <kbd>Space</kbd> 缩放
    </div>

    <!-- OCR 配额条 -->
    <div class="fixed bottom-3 left-3 z-50 card flex items-center gap-3"
         v-if="quota" style="padding: 0.5rem 1rem; font-size: 0.75rem">
      <span class="font-medium" style="color: var(--color-text-secondary)">本月 OCR</span>
      <span :class="quotaClass">{{quota.used_count}}/{{quota.total_quota}}</span>
      <div class="progress-bar" style="width: 6rem">
        <div class="progress-bar-fill" :class="quotaBarClass" :style="{width: quotaPct + '%'}"></div>
      </div>
      <span style="color: var(--color-text-muted)">成功{{quota.success_count}} 失败{{quota.fail_count}}</span>
    </div>

    <!-- 批量上传队列 -->
    <div class="fixed bottom-3 right-3 z-50 card"
         v-if="batchQueue.length > 0"
         style="padding: 0.6rem 1rem; font-size: 0.75rem; min-width: 14rem; max-width: 20rem">
      <div class="flex items-center justify-between mb-1">
        <span class="font-medium" style="color: var(--color-text-secondary)">批量上传队列</span>
        <span style="color: var(--color-text-muted)">{{ batchDoneCount }}/{{ batchQueue.length }} 已完成</span>
      </div>
      <div class="progress-bar" style="width: 100%; margin-bottom: 0.4rem">
        <div class="progress-bar-fill bg-blue-500" :style="{ width: batchPct + '%' }"></div>
      </div>
      <div style="max-height: 5rem; overflow-y: auto">
        <div v-for="(item, qi) in batchQueue" :key="qi" class="flex items-center gap-2" style="padding: 1px 0">
          <span v-if="item.status === 'done'" style="color: var(--color-success)">&#10003;</span>
          <span v-else-if="item.status === 'error'" style="color: var(--color-danger)">&#10007;</span>
          <span v-else-if="item.status === 'uploading'" style="color: var(--color-warning)">&#9679;</span>
          <span v-else style="color: var(--color-text-muted)">&#9675;</span>
          <span class="truncate" style="max-width: 12rem">{{ item.file.name }}</span>
        </div>
      </div>
    </div>

    <!-- 自定义列映射向导 -->
    <ocr-mapping-wizard
      :visible="wizardVisible"
      :report-id="wizardReportId"
      :hospital-id="wizardHospitalId"
      :report-image-url="wizardImageUrl"
      :file-path="wizardFilePath"
      @close="wizardVisible=false"
      @done="onWizardDone">
    </ocr-mapping-wizard>

    <!-- 关联标准项目弹窗 -->
    <div v-if="showLinkModal" class="modal-overlay" @mousedown.self="showLinkModal=false">
      <div class="modal-content w-[420px]">
        <h2 class="modal-title">关联标准项目</h2>
        <div class="card" style="background: var(--color-bg); margin-bottom: 0.75rem">
          <span class="text-sm" style="color: var(--color-text-secondary)">OCR 识别名：</span>
          <span class="font-medium">{{linkingItem.test_item_name}}</span>
        </div>
        <div style="margin-bottom: 0.75rem">
          <label class="form-label">选择标准项目</label>
          <input v-model="linkSearch" placeholder="输入关键字搜索..."
                 class="form-input mb-1" @input="filterLinkItems">
          <div class="table-wrap" style="max-height: 12rem; overflow-y: auto">
            <div v-for="it in filteredLinkItems" :key="it.id"
                 class="px-3 py-2 text-sm cursor-pointer hover:bg-blue-50"
                 :class="{'bg-blue-100': linkSelectedId === it.id}"
                 @click="linkSelectedId = it.id">
              {{it.standard_name}} <span style="color: var(--color-text-muted); font-size: 0.75rem; margin-left: 0.5rem">{{it.category}}</span>
            </div>
            <div v-if="!filteredLinkItems.length" class="empty-state">无匹配项目</div>
          </div>
        </div>
        <label class="flex items-center gap-2 text-sm" style="margin-bottom: 1rem; cursor: pointer">
          <input type="checkbox" v-model="linkCreateAlias" class="rounded">
          同时创建别名（今后该 OCR 名称自动匹配）
        </label>
        <div class="modal-footer">
          <button @click="showLinkModal=false" class="btn btn-secondary">取消</button>
          <button @click="doLinkItem" :disabled="!linkSelectedId || isBusy('link')"
                  class="btn btn-primary" :class="{ 'opacity-50': !linkSelectedId }">关联</button>
        </div>
      </div>
    </div>

    <!-- 影像自定义列映射向导 -->
    <imaging-mapping-wizard
      :visible="imagingWizardVisible"
      :report-id="imagingWizardReportId"
      :hospital-id="imagingWizardHospitalId"
      :report-image-url="imagingWizardImageUrl"
      :file-path="imagingWizardFilePath"
      @close="imagingWizardVisible=false"
      @done="onImagingWizardDone">
    </imaging-mapping-wizard>

  </div>`,
  setup() {
    const subjects = Vue.ref([]);
    const hospitals = Vue.ref([]);
    const labReports = Vue.ref([]);
    const imagingReports = Vue.ref([]);
    const imagingTypes = Vue.ref([]);
    const form = Vue.ref({ subject_id: "", hospital_id: "", sample_date: "", report_category: "lab", report_type: "" });
    const uploading = Vue.ref(false);
    const selectedReport = Vue.ref(null);
    const selectedImagingReport = Vue.ref(null);
    const _ctrl = new AbortController();
    const reportImageUrl = Vue.ref("");
    const imagingImageUrl = Vue.ref("");
    const selectedRowIndex = Vue.ref(-1);
    const editingItemId = Vue.ref(null);
    const editForm = Vue.ref({ test_item_name: "", original_value: "", original_unit: "", ref_interval_text: "", flag: "" });
    const imagingEditForm = Vue.ref({ exam_item_name: "", inspect_no: "", exam_site: "", exam_description: "", diagnosis_result: "" });
    const isPdf = Vue.computed(() => !!(selectedReport.value && selectedReport.value.file_path && selectedReport.value.file_path.toLowerCase().endsWith(".pdf")));
    const isImagingPdf = Vue.computed(() => !!(selectedImagingReport.value && selectedImagingReport.value.file_path && selectedImagingReport.value.file_path.toLowerCase().endsWith(".pdf")));
    const zoomLevel = Vue.ref(1);
    const quota = Vue.ref(null);
    const listError = Vue.ref("");
    const highlightRaw = Vue.ref(null);   // OCR 原图坐标 bbox
    const imageSize = Vue.ref(null);      // {clientWidth,clientHeight,naturalWidth,naturalHeight,offsetLeft,offsetTop}
    const magnifierReady = Vue.ref(false);
    const imageEl = Vue.ref(null);
    const imagingEl = Vue.ref(null);
    const magnifier = Vue.ref(null);
    const editInput = Vue.ref(null);
    const selectedFiles = Vue.ref([]);
    const batchQueue = Vue.ref([]);
    const batchUploading = Vue.ref(false);
    const batchCurrent = Vue.ref(0);
    const busy = Vue.ref({});

    const reportListColumns = [
      { key: 'id', label: 'ID', align: 'center' },
      { key: 'subject_name', label: '受检者', align: 'center' },
      { key: 'hospital_name', label: '医院', align: 'center' },
      { key: 'sample_date', label: '采样日期', align: 'center' },
      { key: 'categories', label: '分类', align: 'center' },
      { key: 'ocr_status', label: '状态', align: 'center' },
      { key: 'actions', label: '操作', align: 'center', width: '16rem' },
    ];
    const imagingReportListColumns = [
      { key: 'id', label: 'ID', align: 'center' },
      { key: 'subject_name', label: '受检者', align: 'center' },
      { key: 'hospital_name', label: '医院', align: 'center' },
      { key: 'sample_date', label: '检查日期', align: 'center' },
      { key: 'report_type', label: '影像类型', align: 'center' },
      { key: 'exam_item_name', label: '检查项目', align: 'center' },
      { key: 'exam_site', label: '检查部位', align: 'center' },
      { key: 'diagnosis_result', label: '诊断结论', align: 'left' },
      { key: 'ocr_status', label: '状态', align: 'center' },
      { key: 'actions', label: '操作', align: 'center', width: '12rem' },
    ];

    const showLinkModal = Vue.ref(false);
    const linkingItem = Vue.ref(null);
    const linkSearch = Vue.ref('');
    const allTestItems = Vue.ref([]);
    const filteredLinkItems = Vue.ref([]);
    const linkSelectedId = Vue.ref(null);
    const linkCreateAlias = Vue.ref(true);

    const wizardVisible = Vue.ref(false);
    const wizardReportId = Vue.ref(null);
    const wizardHospitalId = Vue.ref(null);
    const wizardImageUrl = Vue.ref("");
    const wizardFilePath = Vue.ref("");
    const imagingWizardVisible = Vue.ref(false);
    const imagingWizardReportId = Vue.ref(null);
    const imagingWizardHospitalId = Vue.ref(null);
    const imagingWizardImageUrl = Vue.ref("");
    const imagingWizardFilePath = Vue.ref("");

    const currentSubjectId = Vue.inject("currentSubjectId", null);
    if (currentSubjectId) {
      Vue.watch(currentSubjectId, (id) => { form.value.subject_id = id || ""; }, { immediate: true });
    }

    // ---- 通用：错误提示 / 防重复 / 竞态序号 / 待保存编辑 ----
    function errMsg(e, fallback) { return (e && e.message) || fallback || "未知错误"; }
    function notifyOnce(prefix, e) {
      if (e && e._notified) return;
      if (e && typeof e === "object") e._notified = true;
      alert(prefix + "：" + errMsg(e));
    }
    function normalizeList(r) {
      if (!r) return null;
      const d = r.data;
      if (Array.isArray(d)) return d;
      if (d && Array.isArray(d.items)) return d.items;
      if (d && Array.isArray(d.list)) return d.list;
      return [];
    }
    function isBusy(key) { return !!busy.value[key]; }
    async function runBusy(key, fn) {
      if (busy.value[key]) return;
      busy.value = { ...busy.value, [key]: true };
      try { return await fn(); }
      finally { const b = { ...busy.value }; delete b[key]; busy.value = b; }
    }
    let labSeq = 0, imagingSeq = 0, quotaSeq = 0, viewSeq = 0, imagingViewSeq = 0, metaSeq = 0, linkSeq = 0;
    const pendingSaves = new Set();       // {key, promise}，key 形如 "lab:12"
    const pendingSaveByDedupe = new Map();
    function trackSave(key, promise) {
      const entry = { key, promise };
      pendingSaves.add(entry);
      promise.then(() => pendingSaves.delete(entry), () => pendingSaves.delete(entry));
      return promise;
    }
    // 相同目标+相同内容的并发保存只发一次（blur 保存与入库前 flush 会撞车）
    function dedupedSave(key, dedupeKey, makePromise) {
      const existing = pendingSaveByDedupe.get(dedupeKey);
      if (existing) return existing;
      const promise = trackSave(key, makePromise());
      pendingSaveByDedupe.set(dedupeKey, promise);
      promise.then(() => pendingSaveByDedupe.delete(dedupeKey), () => pendingSaveByDedupe.delete(dedupeKey));
      return promise;
    }
    async function awaitPendingSaves(key) {
      const ps = [...pendingSaves].filter((e) => e.key === key).map((e) => e.promise);
      if (!ps.length) return;
      const results = await Promise.allSettled(ps);
      const bad = results.find((r) => r.status === "rejected");
      if (bad) throw bad.reason;
    }
    function saveItem(reportId, itemId, data) {
      return dedupedSave("lab:" + reportId, "item:" + reportId + ":" + itemId + ":" + JSON.stringify(data),
        () => api.updateReportItem(reportId, itemId, data));
    }
    function saveCategoryRaw(reportId, categories) {
      return dedupedSave("lab:" + reportId, "cat:" + reportId + ":" + categories,
        () => api.updateReport(reportId, { categories }));
    }
    function saveImagingRaw(reportId, data) {
      return dedupedSave("imaging:" + reportId, "imaging:" + reportId + ":" + JSON.stringify(data),
        () => api.updateImagingReport(reportId, data));
    }
    // 入库/确认前：把当前正在编辑的行与分类真正落库，并等待该报告全部待保存编辑；任一失败抛错中止
    async function flushEditsFor(reportId) {
      if (selectedReport.value && selectedReport.value.id === reportId) {
        if (editingItemId.value) {
          flushEditFormToLocal();
          const item = (selectedReport.value.items || []).find((it) => it.id === editingItemId.value);
          if (item) { await saveItem(reportId, item.id, { ...editForm.value }); editingItemId.value = null; }
        }
        await saveCategoryRaw(reportId, selectedReport.value.categories || "");
      }
      await awaitPendingSaves("lab:" + reportId);
    }
    async function flushImagingEditsFor(reportId) {
      if (selectedImagingReport.value && selectedImagingReport.value.id === reportId) {
        await saveImagingRaw(reportId, { ...imagingEditForm.value });
      }
      await awaitPendingSaves("imaging:" + reportId);
    }

    Vue.onMounted(() => {
      loadMeta();
      loadLabReports();
      loadImagingReports();
      loadQuota();
      document.addEventListener("keydown", onKeyDown);
      window.addEventListener("resize", onWindowResize);
    });
    Vue.onUnmounted(() => {
      document.removeEventListener("keydown", onKeyDown);
      window.removeEventListener("resize", onWindowResize);
      labSeq++; imagingSeq++; quotaSeq++; viewSeq++; imagingViewSeq++; metaSeq++; linkSeq++;
      _ctrl.abort();
    });
    function onWindowResize() { updateImageSize(); }

    async function loadMeta() {
      const seq = ++metaSeq;
      const jobs = [
        ["受检者", api.listSubjects(null, _ctrl.signal), (v) => { subjects.value = v; }],
        ["医院", api.listHospitals(_ctrl.signal), (v) => { hospitals.value = v; }],
        ["影像类型", api.listImagingReportTypes(_ctrl.signal), (v) => { imagingTypes.value = v; }],
      ];
      const failed = [];
      await Promise.all(jobs.map(async ([label, promise, apply]) => {
        try { const r = await promise; if (seq !== metaSeq || !r) return; apply(normalizeList(r)); }
        catch (e) { failed.push(label + "加载失败：" + errMsg(e)); }
      }));
      if (seq === metaSeq && failed.length) listError.value = failed.join("；");
    }
    function retryLoad() { listError.value = ""; loadMeta(); loadLabReports(); loadImagingReports(); loadQuota(); }

    function onReportCategoryChange() {
      selectedFiles.value = [];
      clearFileInput();
      if (form.value.report_category === 'lab') loadLabReports(); else loadImagingReports();
    }
    function getImagingTypeName(code) {
      const type = imagingTypes.value.find(t => t.code === code);
      return type ? type.name : code;
    }

    async function loadLabReports() {
      const seq = ++labSeq;
      try {
        const r = await api.listReports({ ocr_status: "", page: 1, page_size: 100 });
        if (seq !== labSeq || !r) return;
        labReports.value = normalizeList(r);
        listError.value = "";
      } catch (e) { if (seq === labSeq) listError.value = "实验室报告列表加载失败：" + errMsg(e) + "（下方仍为上次数据）"; }
    }
    async function loadImagingReports() {
      const seq = ++imagingSeq;
      try {
        const r = await api.listImagingReports({ page: 1, page_size: 100 });
        if (seq !== imagingSeq || !r) return;
        imagingReports.value = normalizeList(r);
        listError.value = "";
      } catch (e) { if (seq === imagingSeq) listError.value = "影像报告列表加载失败：" + errMsg(e) + "（下方仍为上次数据）"; }
    }
    async function loadQuota() {
      const seq = ++quotaSeq;
      try {
        const r = await api.getOCRQuota();
        if (seq !== quotaSeq || !r) return;
        if (r.data) quota.value = r.data;
      } catch (e) { if (seq === quotaSeq) listError.value = "OCR 配额加载失败：" + errMsg(e); }
    }

    function onFileChange(e) {
      selectedFiles.value = Array.from(e.target.files || []);
      if (!batchUploading.value) { batchQueue.value = []; batchCurrent.value = 0; }
    }
    function removeFile(index) { selectedFiles.value.splice(index, 1); if (!selectedFiles.value.length) clearFileInput(); }
    function clearFileInput() { document.querySelectorAll('input[type="file"]').forEach((input) => { input.value = ''; }); }

    async function upload() {
      if (uploading.value || batchUploading.value) return;
      if (!selectedFiles.value.length || !form.value.subject_id) return alert("请选择文件和受检者");
      const files = [...selectedFiles.value];
      const snap = { ...form.value };
      const makeFd = (file) => {
        const fd = new FormData();
        fd.append("file", file);
        fd.append("subject_id", snap.subject_id);
        fd.append("hospital_id", snap.hospital_id);
        fd.append("sample_date", snap.sample_date);
        if (snap.report_category !== 'lab') fd.append("report_type", snap.report_type);
        return fd;
      };
      const doUpload = (file) => snap.report_category === 'lab' ? api.ocrUpload(makeFd(file)) : api.uploadImagingReport(makeFd(file));
      const reload = () => { if (snap.report_category === 'lab') loadLabReports(); else loadImagingReports(); loadQuota(); };

      if (files.length === 1) {
        uploading.value = true;
        try {
          const r = await doUpload(files[0]);
          if (!r) return;
          if (r.code !== 0) throw new Error(r.message || "上传失败");
          alert("上传成功，OCR识别中");
          selectedFiles.value = [];
          clearFileInput();
          reload();
        } catch (e) { notifyOnce("上传失败", e); }
        finally { uploading.value = false; }
        return;
      }

      batchUploading.value = true;
      batchCurrent.value = 0;
      batchQueue.value = files.map(f => ({ file: f, status: 'pending', reportId: null, errorMsg: '' }));
      try {
        for (let i = 0; i < batchQueue.value.length; i++) {
          batchCurrent.value = i;
          batchQueue.value[i].status = 'uploading';
          try {
            const r = await doUpload(batchQueue.value[i].file);
            if (!r) throw new Error("上传被取消");
            if (r.code !== 0) throw new Error(r.message || "上传失败");
            batchQueue.value[i].status = 'done';
            batchQueue.value[i].reportId = r.data && r.data.report_id;
          } catch (e) {
            batchQueue.value[i].status = 'error';
            batchQueue.value[i].errorMsg = errMsg(e, "网络错误");
          }
        }
        reload();
        const doneCount = batchQueue.value.filter(x => x.status === 'done').length;
        const failCount = batchQueue.value.filter(x => x.status === 'error').length;
        alert(`批量上传完成：${doneCount} 成功` + (failCount ? `，${failCount} 失败（失败文件已保留，可重试）` : ""));
        // 只保留失败文件供重试，成功的清掉
        selectedFiles.value = batchQueue.value.filter(x => x.status === 'error').map(x => x.file);
        clearFileInput();
      } finally { batchUploading.value = false; }
    }

    async function viewReport(id) {
      const seq = ++viewSeq;
      try {
        const r = await api.getReport(id);
        if (seq !== viewSeq || !r || !r.data) return;
        selectedReport.value = r.data;
        reportImageUrl.value = api.getReportImage(r.data.id) + '?t=' + Date.now();
        selectedRowIndex.value = -1;
        editingItemId.value = null;
        highlightRaw.value = null;
        imageSize.value = null;
        const items = r.data.items || [];
        const lowConfItem = items.find((it) => it.confidence < 80);
        if (lowConfItem) startEdit(lowConfItem, items.indexOf(lowConfItem));
      } catch (e) { if (seq === viewSeq) notifyOnce("报告加载失败", e); }
    }
    async function viewImagingReport(id) {
      const seq = ++imagingViewSeq;
      try {
        const r = await api.getImagingReport(id);
        if (seq !== imagingViewSeq || !r || !r.data) return;
        selectedImagingReport.value = r.data;
        imagingImageUrl.value = api.getImagingReportImage(r.data.id) + '?t=' + Date.now();
        imagingEditForm.value = {
          exam_item_name: r.data.exam_item_name || "",
          inspect_no: r.data.inspect_no || "",
          exam_site: r.data.exam_site || "",
          exam_description: r.data.exam_description || "",
          diagnosis_result: r.data.diagnosis_result || "",
        };
      } catch (e) { if (seq === imagingViewSeq) notifyOnce("影像报告加载失败", e); }
    }
    function closeReport() { selectedReport.value = null; editingItemId.value = null; selectedRowIndex.value = -1; highlightRaw.value = null; magnifierReady.value = false; viewSeq++; }
    function closeImagingReport() { selectedImagingReport.value = null; imagingViewSeq++; }

    function saveReportCategory() {
      if (!selectedReport.value) return;
      saveCategoryRaw(selectedReport.value.id, selectedReport.value.categories || "")
        .catch((e) => notifyOnce("分类保存失败", e));
    }
    function saveImagingReport() {
      if (!selectedImagingReport.value) return;
      saveImagingRaw(selectedImagingReport.value.id, { ...imagingEditForm.value })
        .catch((e) => notifyOnce("影像报告保存失败", e));
    }

    // 分类校验只看目标报告本身：已打开的正是它 -> 用详情；列表行有分类 -> 用行数据；否则拉取目标报告
    async function targetCategories(id, row) {
      if (selectedReport.value && selectedReport.value.id === id) return selectedReport.value.categories || "";
      if (row && row.categories && String(row.categories).trim()) return row.categories;
      const r = await api.getReport(id);
      if (!r) return null;
      return (r.data && r.data.categories) || "";
    }

    async function doImport(id, row) {
      return runBusy("lab-" + id, async () => {
        if (!confirm("确认入库？")) return;
        try {
          const categories = await targetCategories(id, row);
          if (categories === null) return;
          if (!String(categories).trim()) { alert("请填写检验项目分类后再入库（在报告详情中填写）"); return; }
          await flushEditsFor(id);
          const r = await api.importReport(id);
          if (!r) return;
          if (r.code !== 0) throw new Error(r.message || "入库失败");
          alert("入库成功");
          await loadLabReports();
          if (selectedReport.value && selectedReport.value.id === id) await viewReport(id);
        } catch (e) { alert("入库已中止：" + errMsg(e)); }
      });
    }
    async function doConfirm(id) {
      return runBusy("lab-" + id, async () => {
        if (!confirm("确认核效？")) return;
        try {
          const categories = await targetCategories(id, null);
          if (categories === null) return;
          if (!String(categories).trim()) { alert("请填写检验项目分类后再入库"); return; }
          await flushEditsFor(id);
          const r = await api.confirmReport(id);
          if (!r) return;
          if (r.code !== 0) throw new Error(r.message || "确认失败");
          await loadLabReports();
          const currentIdx = labReports.value.findIndex(rep => rep.id === id);
          let nextReport = null;
          for (let i = currentIdx + 1; i < labReports.value.length; i++) {
            if (labReports.value[i].ocr_status === 'review' && labReports.value[i].id !== id) { nextReport = labReports.value[i]; break; }
          }
          if (nextReport) await viewReport(nextReport.id); else closeReport();
        } catch (e) { alert("确认核效已中止：" + errMsg(e)); }
      });
    }
    async function doImportImaging(id) {
      return runBusy("imaging-" + id, async () => {
        if (!confirm("确认入库？")) return;
        try {
          await flushImagingEditsFor(id);
          const r = await api.importImagingReport(id);
          if (!r) return;
          if (r.code !== 0) throw new Error(r.message || "入库失败");
          alert("入库成功");
          await loadImagingReports();
          if (selectedImagingReport.value && selectedImagingReport.value.id === id) closeImagingReport();
        } catch (e) { alert("入库已中止：" + errMsg(e)); }
      });
    }
    async function doReOCR(id) {
      return runBusy("lab-" + id, async () => {
        if (!confirm("确认重新识别？现有数据将被替换。")) return;
        try {
          await awaitPendingSaves("lab:" + id);
          const r = await api.reOCR(id);
          if (!r) return;
          if (r.code !== 0) throw new Error(r.message || "重新识别失败");
          alert("重新识别完成，请查看结果");
          await loadLabReports(); loadQuota();
          if (selectedReport.value && selectedReport.value.id === id) await viewReport(id);
        } catch (e) { notifyOnce("重新识别失败", e); }
      });
    }
    async function doReOCRImaging(id) {
      return runBusy("imaging-" + id, async () => {
        if (!confirm("确认重新识别？现有数据将被替换。")) return;
        try {
          await awaitPendingSaves("imaging:" + id);
          const r = await api.reOCRImaging(id);
          if (!r) return;
          if (r.code !== 0) throw new Error(r.message || "重新识别失败");
          alert("重新识别完成，请查看结果");
          await loadImagingReports(); loadQuota();
          if (selectedImagingReport.value && selectedImagingReport.value.id === id) await viewImagingReport(id);
        } catch (e) { notifyOnce("重新识别失败", e); }
      });
    }

    const quotaPct = Vue.computed(() => {
      if (!quota.value || quota.value.total_quota === 0) return 0;
      return Math.min(100, Math.round((quota.value.used_count / quota.value.total_quota) * 100));
    });
    const quotaClass = Vue.computed(() => {
      if (!quota.value || quota.value.total_quota === 0) return "font-bold text-slate-600";
      const remain = quota.value.total_quota - quota.value.used_count;
      if (remain > 50) return "font-bold text-green-600";
      if (remain > 10) return "font-bold text-orange-500";
      return "font-bold text-red-600";
    });
    const quotaBarClass = Vue.computed(() => {
      if (!quota.value || quota.value.total_quota === 0) return "bg-green-500";
      const remain = quota.value.total_quota - quota.value.used_count;
      if (remain > 50) return "bg-green-500";
      if (remain > 10) return "bg-orange-500";
      return "bg-red-500";
    });
    const batchDoneCount = Vue.computed(() => batchQueue.value.filter(item => item.status === 'done' || item.status === 'error').length);
    const batchPct = Vue.computed(() => batchQueue.value.length ? Math.round((batchDoneCount.value / batchQueue.value.length) * 100) : 0);

    // ---- 行内编辑 ----
    function startEdit(item, idx) {
      if (editingItemId.value === item.id) { selectedRowIndex.value = idx; updateHighlight(idx); return; }
      // 切换行前先把上一行编辑落库（失败提示，且入库时会等它并中止）
      if (editingItemId.value && selectedReport.value) {
        flushEditFormToLocal();
        saveItem(selectedReport.value.id, editingItemId.value, { ...editForm.value })
          .catch((e) => notifyOnce("编辑保存失败", e));
      }
      editingItemId.value = item.id;
      editForm.value = {
        test_item_name: item.test_item_name || "",
        original_value: item.original_value || "",
        original_unit: item.original_unit || "",
        ref_interval_text: item.ref_interval_text || item.row_notes || "",
        flag: item.flag || "",
      };
      selectedRowIndex.value = idx;
      updateHighlight(idx);
      Vue.nextTick(() => { const el = Array.isArray(editInput.value) ? editInput.value[0] : editInput.value; if (el) el.focus(); });
    }
    function flushEditFormToLocal() {
      if (!editingItemId.value || !selectedReport.value || !selectedReport.value.items) return;
      const item = selectedReport.value.items.find(it => it.id === editingItemId.value);
      if (!item) return;
      item.test_item_name = editForm.value.test_item_name;
      item.original_value = editForm.value.original_value;
      item.original_unit = editForm.value.original_unit;
      item.ref_interval_text = editForm.value.ref_interval_text;
      item.flag = editForm.value.flag;
    }
    async function saveEdit(item) {
      if (!selectedReport.value) return;
      flushEditFormToLocal();
      try {
        await saveItem(selectedReport.value.id, item.id, { ...editForm.value });
        if (editingItemId.value === item.id) editingItemId.value = null;
      } catch (e) { notifyOnce("保存失败", e); }
    }
    function onEditBlur() {
      if (!editingItemId.value || !selectedReport.value) return;
      flushEditFormToLocal();
      saveItem(selectedReport.value.id, editingItemId.value, { ...editForm.value })
        .catch((e) => notifyOnce("编辑保存失败", e));
    }
    function cancelEdit() { editingItemId.value = null; }
    function selectRow(idx) { selectedRowIndex.value = idx; updateHighlight(idx); }

    // ---- OCR 高亮框 / 放大镜：原图坐标按显示尺寸比例换算 ----
    function imgElement() { const el = imageEl.value; return Array.isArray(el) ? el[0] : el; }
    function updateImageSize() {
      const img = imgElement();
      if (!img || !img.naturalWidth || !img.naturalHeight) { imageSize.value = null; return; }
      imageSize.value = {
        clientWidth: img.clientWidth, clientHeight: img.clientHeight,
        naturalWidth: img.naturalWidth, naturalHeight: img.naturalHeight,
        offsetLeft: img.offsetLeft, offsetTop: img.offsetTop,
      };
    }
    // 返回显示坐标 rect + 原图坐标 n*；bbox 若为 0~1 归一化坐标则先还原为原图像素
    function scaledRect() {
      const b = highlightRaw.value, s = imageSize.value;
      if (!b || !s) return null;
      const normalized = b.x <= 1 && b.y <= 1 && b.w <= 1 && b.h <= 1;
      const nx = normalized ? b.x * s.naturalWidth : b.x;
      const ny = normalized ? b.y * s.naturalHeight : b.y;
      const nw = normalized ? b.w * s.naturalWidth : b.w;
      const nh = normalized ? b.h * s.naturalHeight : b.h;
      const sx = s.clientWidth / s.naturalWidth;
      const sy = s.clientHeight / s.naturalHeight;
      return { left: s.offsetLeft + nx * sx, top: s.offsetTop + ny * sy, width: nw * sx, height: nh * sy, nx, ny, nw, nh };
    }
    const highlightRect = Vue.computed(() => {
      const r = scaledRect();
      return r ? { x: r.left, y: r.top, w: r.width, h: r.height } : null;
    });
    const highlightStyle = Vue.computed(() => {
      const r = scaledRect();
      return r ? { left: r.left + "px", top: r.top + "px", width: r.width + "px", height: r.height + "px" } : {};
    });
    const magnifierStyle = Vue.computed(() => {
      const r = scaledRect();
      return r ? { left: r.left + r.width + 8 + "px", top: Math.max(0, r.top - 20) + "px" } : {};
    });
    function updateHighlight(idx) {
      if (!selectedReport.value || !selectedReport.value.items || idx < 0 || idx >= selectedReport.value.items.length) {
        highlightRaw.value = null; magnifierReady.value = false; return;
      }
      const item = selectedReport.value.items[idx];
      let bbox = null;
      if (item.ocr_bbox) {
        try { bbox = typeof item.ocr_bbox === "string" ? JSON.parse(item.ocr_bbox) : item.ocr_bbox; } catch (e) { bbox = null; }
      }
      if (bbox && bbox.x != null && bbox.y != null) {
        const normalized = bbox.x <= 1 && bbox.y <= 1 && (bbox.w == null || bbox.w <= 1) && (bbox.h == null || bbox.h <= 1);
        highlightRaw.value = {
          x: Number(bbox.x), y: Number(bbox.y),
          w: bbox.w != null ? Number(bbox.w) : (normalized ? 0.1 : 100),
          h: bbox.h != null ? Number(bbox.h) : (normalized ? 0.03 : 30),
        };
        Vue.nextTick(() => { updateImageSize(); drawMagnifier(); });
      } else { highlightRaw.value = null; magnifierReady.value = false; }
    }
    function drawMagnifier(retried) {
      const r = scaledRect();
      const img = imgElement();
      const canvasEl = Array.isArray(magnifier.value) ? magnifier.value[0] : magnifier.value;
      if (!r || !img) { magnifierReady.value = false; return; }
      if (!canvasEl) { // canvas 随 highlightRect 出现，下一帧再画
        if (!retried) Vue.nextTick(() => drawMagnifier(true));
        return;
      }
      const ctx = canvasEl.getContext("2d");
      const sx = Math.max(0, r.nx - 10), sy = Math.max(0, r.ny - 10);
      const sw = Math.min(img.naturalWidth - sx, r.nw + 20);
      const sh = Math.min(img.naturalHeight - sy, r.nh + 20);
      if (sw <= 0 || sh <= 0) { magnifierReady.value = false; return; }
      ctx.clearRect(0, 0, 120, 80);
      try { ctx.drawImage(img, sx, sy, sw, sh, 0, 0, 120, 80); magnifierReady.value = true; }
      catch (e) { magnifierReady.value = false; }
    }
    Vue.watch(zoomLevel, () => Vue.nextTick(() => { updateImageSize(); drawMagnifier(); }));

    // ---- 快捷键：编辑态（input/textarea/select/contentEditable）一律不拦截 ----
    function onKeyDown(e) {
      if (!selectedReport.value || showLinkModal.value) return;
      if (e.ctrlKey || e.metaKey || e.altKey) return;
      const t = e.target;
      if (t && (t.isContentEditable || (t.closest && t.closest("input, textarea, select, [contenteditable]")))) return;
      if (e.key === "Tab") { e.preventDefault(); moveToNextCell(); }
      else if (e.key === "Enter") { e.preventDefault(); saveAndJumpNext(); }
      else if (e.key === " ") { e.preventDefault(); zoomLevel.value = zoomLevel.value === 1 ? 2 : 1; }
    }
    function moveToNextCell() {
      if (!selectedReport.value || !selectedReport.value.items) return;
      const nextIdx = selectedRowIndex.value + 1;
      if (nextIdx < selectedReport.value.items.length) startEdit(selectedReport.value.items[nextIdx], nextIdx);
    }
    async function saveAndJumpNext() {
      if (!editingItemId.value || !selectedReport.value) return;
      const item = (selectedReport.value.items || []).find((it) => it.id === editingItemId.value);
      if (!item) return;
      flushEditFormToLocal();
      try {
        await saveItem(selectedReport.value.id, item.id, { ...editForm.value });
        editingItemId.value = null;
        const items = selectedReport.value.items;
        for (let i = items.indexOf(item) + 1; i < items.length; i++) {
          if (items[i].confidence < 95) { startEdit(items[i], i); return; }
        }
      } catch (e) { notifyOnce("保存失败", e); }
    }

    // ---- 映射向导 ----
    function openMappingWizard(report) {
      wizardReportId.value = report.id; wizardHospitalId.value = report.hospital_id || null;
      wizardImageUrl.value = api.getReportImage(report.id); wizardFilePath.value = report.file_path || "";
      wizardVisible.value = true;
    }
    function onWizardDone({ reportId }) { wizardVisible.value = false; loadLabReports(); loadQuota(); viewReport(reportId); }
    function openImagingMappingWizard(row) {
      imagingWizardReportId.value = row.id;
      imagingWizardHospitalId.value = row.hospital_id;
      imagingWizardImageUrl.value = api.getImagingReportImage(row.id) + '?t=' + Date.now();
      imagingWizardFilePath.value = row.file_path || "";
      imagingWizardVisible.value = true;
    }
    function onImagingWizardDone() { imagingWizardVisible.value = false; loadImagingReports(); }

    // ---- 关联标准项目 ----
    async function openLinkModal(item) {
      linkingItem.value = item; linkSearch.value = ''; linkSelectedId.value = null; linkCreateAlias.value = true;
      showLinkModal.value = true;
      if (!allTestItems.value.length) {
        const seq = ++linkSeq;
        try {
          const r = await api.listTestItems();
          if (seq !== linkSeq || !r) return;
          allTestItems.value = normalizeList(r);
        } catch (e) { if (seq === linkSeq) notifyOnce("标准项目加载失败", e); return; }
      }
      filterLinkItems();
    }
    function filterLinkItems() {
      const q = linkSearch.value.toLowerCase();
      filteredLinkItems.value = allTestItems.value.filter(it =>
        (it.standard_name || "").toLowerCase().includes(q) || (it.code || "").toLowerCase().includes(q));
    }
    async function doLinkItem() {
      if (!linkSelectedId.value || !linkingItem.value || !selectedReport.value) return;
      return runBusy("link", async () => {
        const reportId = selectedReport.value.id;
        const item = linkingItem.value;
        try {
          await trackSave("lab:" + reportId,
            api.updateReportItem(reportId, item.id, Object.assign({}, item, { test_item_id: linkSelectedId.value })));
        } catch (e) { notifyOnce("关联失败", e); return; }
        if (linkCreateAlias.value) {
          try {
            await api.createAlias(linkSelectedId.value, { alias_name: item.test_item_name, hospital_id: selectedReport.value.hospital_id || null });
          } catch (e) { notifyOnce("已关联，但创建别名失败", e); }
        }
        item.test_item_id = linkSelectedId.value;
        const matched = allTestItems.value.find(it => it.id === linkSelectedId.value);
        if (matched) item.test_item_name = matched.standard_name;
        showLinkModal.value = false;
      });
    }

    function statusClass(s) {
      return { pending: "text-slate-500", processing: "text-yellow-600", review: "text-orange-600", imported: "text-green-600", failed: "text-red-600" }[s] || "";
    }
    function statusText(s) {
      return { pending: "待识别", processing: "识别中", review: "待核效", imported: "已入库", failed: "失败" }[s] || s;
    }
    function onImageLoad() { updateImageSize(); Vue.nextTick(drawMagnifier); }
    function onImagingImageLoad() { /* 影像图片加载完成 */ }
    function formatDate(raw) {
      if (!raw) return '-';
      const m = String(raw).trim().match(/(\d{4})[-\/\.](\d{1,2})[-\/\.](\d{1,2})/);
      if (!m) return String(raw).trim().split(/[\sT]+/)[0];
      return m[1] + "-" + m[2].padStart(2, "0") + "-" + m[3].padStart(2, "0");
    }

    return {
      subjects, hospitals, labReports, imagingReports, imagingTypes, form, uploading, selectedReport, selectedImagingReport, reportImageUrl, imagingImageUrl, selectedRowIndex,
      editingItemId, editForm, imagingEditForm, zoomLevel, quota, quotaPct, quotaClass, quotaBarClass,
      highlightRect, highlightStyle, magnifierReady, magnifierStyle, imageEl, imagingEl, magnifier, editInput,
      reportListColumns, imagingReportListColumns, onFileChange, upload, viewReport, viewImagingReport, closeReport, closeImagingReport,
      doImport, doImportImaging, doConfirm, doReOCR, doReOCRImaging, saveReportCategory, saveImagingReport,
      loadQuota, startEdit, saveEdit, onEditBlur, flushEditFormToLocal, cancelEdit, selectRow,
      onImageLoad, onImagingImageLoad, statusClass, statusText, confClass, flagBadge, isPdf, isImagingPdf,
      wizardVisible, wizardReportId, wizardHospitalId, wizardImageUrl, wizardFilePath, openMappingWizard, onWizardDone,
      showLinkModal, linkingItem, linkSearch, filteredLinkItems, linkSelectedId, linkCreateAlias,
      openLinkModal, filterLinkItems, doLinkItem,
      imagingWizardVisible, imagingWizardReportId, imagingWizardHospitalId, imagingWizardImageUrl, imagingWizardFilePath,
      openImagingMappingWizard, onImagingWizardDone,
      selectedFiles, batchQueue, batchUploading, batchCurrent, batchDoneCount, batchPct, removeFile,
      onReportCategoryChange, getImagingTypeName, formatDate, listError, retryLoad, isBusy,
    };
  },
});
