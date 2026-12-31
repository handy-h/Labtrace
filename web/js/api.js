// api.js — HTTP 请求封装
// 契约：HTTP 错误或 code!==0 时抛 Error（message 优先服务端 message）；
// AbortError 返回 null；写请求 CSRF token 获取失败抛错不静默发送；
// 403 时清缓存刷新 token 重试一次；upload 同样查 code。
const API_BASE = "/api/v1";

const api = {
  _csrfToken: null,

  /** 拼 query string：过滤 null/undefined/空字符串，绝不出现 ?null= */
  _qs(params) {
    if (!params || typeof params !== "object") return "";
    const q = new URLSearchParams();
    Object.keys(params).forEach((k) => {
      const v = params[k];
      if (v === null || v === undefined || v === "") return;
      q.append(k, v);
    });
    const str = q.toString();
    return str ? "?" + str : "";
  },

  async _ensureCSRFToken(signal) {
    if (this._csrfToken) return this._csrfToken;
    const res = await fetch("/api/csrf-token", signal ? { signal } : undefined);
    const json = await this._parse(res);
    const token = json && json.data && json.data.token;
    if (!token) throw new Error("获取 CSRF token 失败");
    this._csrfToken = token;
    return token;
  },

  /** 解析响应：HTTP 错误或 code!==0 抛 Error（message 优先服务端 message） */
  async _parse(res) {
    const text = await res.text().catch(() => "");
    let json = null;
    if (text) { try { json = JSON.parse(text); } catch (e) { /* 非 JSON */ } }
    if (!res.ok) {
      const err = new Error((json && json.message) || text || ("HTTP " + res.status));
      err.status = res.status;
      throw err;
    }
    if (!json || typeof json !== "object") throw new Error("服务端响应格式异常");
    if (json.code !== 0) {
      const err = new Error(json.message || ("请求失败 (code=" + json.code + ")"));
      err.code = json.code;
      err.status = res.status;
      throw err;
    }
    return json;
  },

  async request(method, path, body, signal) {
    const isWrite = method !== "GET" && method !== "HEAD";
    const attempt = async () => {
      const opts = { method, headers: { "Content-Type": "application/json" } };
      if (isWrite) {
        // 获取失败直接抛错，绝不无 token 静默发送
        opts.headers["X-CSRF-Token"] = await this._ensureCSRFToken(signal);
      }
      if (body !== null && body !== undefined) opts.body = JSON.stringify(body);
      if (signal) opts.signal = signal;
      const res = await fetch(API_BASE + path, opts);
      return this._parse(res);
    };
    try {
      return await attempt();
    } catch (e) {
      if (e && e.name === "AbortError") return null;
      if (isWrite && e && e.status === 403) {
        // token 可能过期：清缓存、刷新后重试一次
        this._csrfToken = null;
        try {
          return await attempt();
        } catch (e2) {
          if (e2 && e2.name === "AbortError") return null;
          throw e2;
        }
      }
      throw e;
    }
  },

  async upload(path, formData, signal) {
    const attempt = async () => {
      const opts = { method: "POST", body: formData, headers: {} };
      opts.headers["X-CSRF-Token"] = await this._ensureCSRFToken(signal);
      if (signal) opts.signal = signal;
      const res = await fetch(API_BASE + path, opts);
      return this._parse(res);
    };
    try {
      return await attempt();
    } catch (e) {
      if (e && e.name === "AbortError") return null;
      if (e && e.status === 403) {
        this._csrfToken = null;
        try {
          return await attempt();
        } catch (e2) {
          if (e2 && e2.name === "AbortError") return null;
          throw e2;
        }
      }
      throw e;
    }
  },

  get(path, signal) {
    return this.request("GET", path, null, signal);
  },
  post(path, b, signal) {
    return this.request("POST", path, b, signal);
  },
  put(path, b, signal) {
    return this.request("PUT", path, b, signal);
  },
  del(path, signal) {
    return this.request("DELETE", path, null, signal);
  },

  // Health
  ping() {
    return this.get("/ping");
  },

  // Subjects
  listSubjects(search, signal) {
    const params = (search && typeof search === "object") ? search : { search };
    return this.get("/subjects" + this._qs(params), signal);
  },
  createSubject(data) {
    return this.post("/subjects", data);
  },
  getSubject(id) {
    return this.get("/subjects/" + id);
  },
  updateSubject(id, d) {
    return this.put("/subjects/" + id, d);
  },
  deleteSubject(id) {
    return this.del("/subjects/" + id);
  },

  // Hospitals
  listHospitals(signal) {
    return this.get("/hospitals", signal);
  },
  createHospital(data) {
    return this.post("/hospitals", data);
  },
  updateHospital(id, d) {
    return this.put("/hospitals/" + id, d);
  },
  deleteHospital(id) {
    return this.del("/hospitals/" + id);
  },

  // Test Items
  listTestItems(category, signal) {
    const params = (category && typeof category === "object") ? category : { category };
    return this.get("/test-items" + this._qs(params), signal);
  },
  createTestItem(data) {
    return this.post("/test-items", data);
  },
  updateTestItem(id, d) {
    return this.put("/test-items/" + id, d);
  },
  deleteTestItem(id) {
    return this.del("/test-items/" + id);
  },

  // Aliases
  listAliases(itemId) {
    return this.get("/test-items/" + itemId + "/aliases");
  },
  createAlias(itemId, d) {
    return this.post("/test-items/" + itemId + "/aliases", d);
  },
  deleteAlias(id) {
    return this.del("/test-item-aliases/" + id);
  },

  // Reference Intervals
  listRefIntervals(itemId) {
    return this.get("/test-items/" + itemId + "/reference-intervals");
  },
  createRefInterval(itemId, d) {
    return this.post("/test-items/" + itemId + "/reference-intervals", d);
  },
  updateRefInterval(id, d) {
    return this.put("/reference-intervals/" + id, d);
  },
  deleteRefInterval(id) {
    return this.del("/reference-intervals/" + id);
  },

  // Unit Conversions
  listUnitConversions(itemId) {
    const params = (itemId && typeof itemId === "object") ? itemId : { test_item_id: itemId };
    return this.get("/unit-conversions" + this._qs(params));
  },
  createUnitConversion(d) {
    return this.post("/unit-conversions", d);
  },
  updateUnitConversion(id, d) {
    return this.put("/unit-conversions/" + id, d);
  },
  deleteUnitConversion(id) {
    return this.del("/unit-conversions/" + id);
  },

  // Calculation Rules
  listCalcRules() {
    return this.get("/calculation-rules");
  },
  createCalcRule(d) {
    return this.post("/calculation-rules", d);
  },
  updateCalcRule(id, d) {
    return this.put("/calculation-rules/" + id, d);
  },
  deleteCalcRule(id) {
    return this.del("/calculation-rules/" + id);
  },

  // Reports
  listReports(params, signal) {
    return this.get("/reports" + this._qs(params), signal);
  },
  getReport(id) {
    return this.get("/reports/" + id);
  },
  updateReportItem(reportId, itemId, d) {
    return this.put("/reports/" + reportId + "/items/" + itemId, d);
  },
  deleteReportItem(reportId, itemId) {
    return this.del("/reports/" + reportId + "/items/" + itemId);
  },
  confirmReport(id) {
    return this.post("/reports/" + id + "/confirm");
  },
  importReport(id) {
    return this.post("/reports/" + id + "/import");
  },
  getReportImage(id) {
    return API_BASE + "/reports/" + id + "/image";
  },

  // OCR
  ocrUpload(formData) {
    return this.upload("/ocr/upload", formData);
  },
  reOCR(id) {
    return this.post("/reports/" + id + "/re-ocr");
  },
  getOCRQuota(signal) {
    return this.get("/ocr/quota", signal);
  },
  updateOCRQuota(d) {
    return this.put("/ocr/quota", d);
  },

  // Column Mapping
  getOCRBlocks(id) {
    return this.get("/reports/" + id + "/ocr-blocks");
  },
  applyColumnMapping(id, config) {
    return this.post("/reports/" + id + "/apply-mapping", config);
  },
  getHospitalMappingTemplate(hospId) {
    return this.get("/hospitals/" + hospId + "/mapping-template");
  },
  saveHospitalMappingTemplate(hospId, d) {
    return this.post("/hospitals/" + hospId + "/mapping-template", d);
  },

  // Hospital Rules
  listHospitalRules(hospitalId) {
    const params = (hospitalId && typeof hospitalId === "object") ? hospitalId : { hospital_id: hospitalId };
    return this.get("/hospital-rules" + this._qs(params));
  },
  createHospitalRule(d) {
    return this.post("/hospital-rules", d);
  },
  updateHospitalRule(id, d) {
    return this.put("/hospital-rules/" + id, d);
  },
  deleteHospitalRule(id) {
    return this.del("/hospital-rules/" + id);
  },

  // Trend
  getTrendData(params, signal) {
    return this.get("/trend/data" + this._qs(params), signal);
  },

  // Dashboard
  dashboardSummary(signal) {
    return this.get("/dashboard/summary", signal);
  },
  dashboardAnomalies(params, signal) {
    return this.get("/dashboard/anomalies" + this._qs(params), signal);
  },

  // Backups
  exportBackup(desc) {
    return this.post("/backups/export", { description: desc });
  },
  importBackup(formData) {
    return this.upload("/backups/import", formData);
  },
  listBackups(signal) {
    return this.get("/backups", signal);
  },
  deleteBackup(id) {
    return this.del("/backups/" + id);
  },

  // Report update (category etc.)
  updateReport(id, d) {
    return this.put("/reports/" + id, d);
  },

  // Audit Logs
  listAuditLogs(params, signal) {
    return this.get("/audit-logs" + this._qs(params), signal);
  },

  // Imaging Reports
  listImagingReportTypes(signal) {
    return this.get("/imaging-report-types", signal);
  },
  listImagingExamItems(signal) {
    return this.get("/imaging-exam-items", signal);
  },
  uploadImagingReport(formData) {
    return this.upload("/imaging/upload", formData);
  },
  listImagingReports(params, signal) {
    return this.get("/imaging-reports" + this._qs(params), signal);
  },
  getImagingReport(id) {
    return this.get("/imaging-reports/" + id);
  },
  updateImagingReport(id, d) {
    return this.put("/imaging-reports/" + id, d);
  },
  deleteImagingReport(id) {
    return this.del("/imaging-reports/" + id);
  },
  getImagingReportImage(id) {
    return API_BASE + "/imaging-reports/" + id + "/image";
  },
  importImagingReport(id) {
    return this.post("/imaging-reports/" + id + "/import");
  },
  confirmImagingReport(id) {
    return this.post("/imaging-reports/" + id + "/confirm");
  },
  reOCRImaging(id) {
    return this.post("/imaging-reports/" + id + "/re-ocr")
  },

  // Imaging Mapping
  getImagingOCRBlocks(id) {
    return this.get("/imaging-reports/" + id + "/ocr-blocks");
  },
  applyImagingMapping(id, config) {
    return this.post("/imaging-reports/" + id + "/apply-mapping", config);
  },
  getImagingMappingTemplate(hospitalId) {
    return this.get("/hospitals/" + hospitalId + "/imaging-mapping-template");
  },
  saveImagingMappingTemplate(hospitalId, data) {
    return this.post("/hospitals/" + hospitalId + "/imaging-mapping-template", data);
  },

  // Batch Upload
  uploadBatchFiles(formData) {
    return this.upload("/batch/upload", formData)
  },
  
  confirmBatchImport(data) {
    return this.post("/batch/confirm", data)
  },

  // Batch Import Imaging
  uploadBatchImagingFiles(formData) {
    return this.upload("/batch/imaging/upload", formData)
  },

  confirmBatchImagingImport(data) {
    return this.post("/batch/imaging/confirm", data)
  }
};
