export const LAST_TENANT_SLUG_KEY = 'serambi_last_tenant_slug';

export class ApiError extends Error {
  constructor(status, code, message, details = null) {
    super(message || `HTTP ${status}`);
    this.status = status;
    this.code = code || 'api_error';
    if (details !== null && details !== undefined) {
      this.details = details;
    }
  }
}

export async function requestJson(url, options = {}) {
  const headers = new Headers(options.headers || {});
  if (options.body && !(options.body instanceof FormData) && !headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json');
  }
  const res = await fetch(url, {
    credentials: 'same-origin',
    ...options,
    headers,
  });
  const ct = res.headers.get('content-type') || '';
  const data = ct.includes('application/json') ? await res.json().catch(() => null) : null;
  if (!res.ok) {
    throw new ApiError(res.status, data?.error, data?.message || res.statusText, data?.details ?? null);
  }
  return data;
}

export const apiClient = {
  async probeProviders() {
    if (typeof window === 'undefined' || typeof fetch !== 'function') return null;
    if (/(?:^|[?&])mode=demo(?:&|$)/i.test(window.location.search)) return null;
    try {
      const res = await fetch('/api/v1/auth/providers', { credentials: 'same-origin' });
      const ct = res.headers.get('content-type') || '';
      if (!res.ok || !ct.includes('application/json')) return null;
      return await res.json();
    } catch {
      return null;
    }
  },
  getMe: () => requestJson('/api/v1/auth/me'),
  loginEmail: (email, password) =>
    requestJson('/api/v1/auth/login', {
      method: 'POST',
      body: JSON.stringify({ email, password }),
    }),
  registerOwner: (payload) =>
    requestJson('/api/v1/auth/register', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  loginPin: (tenant_slug, username, pin) =>
    requestJson('/api/v1/auth/login-pin', {
      method: 'POST',
      body: JSON.stringify({ tenant_slug, username, pin }),
    }),
  getStaffRoster: (tenantSlug) =>
    requestJson(`/api/v1/auth/staff-roster?tenant_slug=${encodeURIComponent(tenantSlug)}`),
  logout: () => requestJson('/api/v1/auth/logout', { method: 'POST' }),
  listStaff: () => requestJson('/api/v1/staff'),
  createStaff: (payload) =>
    requestJson('/api/v1/staff', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  updateStaff: (id, payload) =>
    requestJson(`/api/v1/staff/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),
  async listProducts({ etag = '' } = {}) {
    const headers = {};
    if (etag) headers['If-None-Match'] = etag;
    const res = await fetch('/api/v1/products', {
      credentials: 'same-origin',
      headers,
    });
    if (res.status === 304) {
      return { notModified: true, etag };
    }
    const ct = res.headers.get('content-type') || '';
    const data = ct.includes('application/json') ? await res.json().catch(() => null) : null;
    if (!res.ok) {
      throw new ApiError(res.status, data?.error, data?.message || res.statusText);
    }
    return {
      notModified: false,
      etag: res.headers.get('ETag') || '',
      products: Array.isArray(data?.products) ? data.products : [],
    };
  },
  createProduct: (payload) =>
    requestJson('/api/v1/products', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  updateProduct: (id, payload) =>
    requestJson(`/api/v1/products/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),
  stockInProduct: (id, payload) =>
    requestJson(`/api/v1/products/${encodeURIComponent(id)}/stock-in`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  writeOffBatch: (id, payload) =>
    requestJson(`/api/v1/products/${encodeURIComponent(id)}/write-off`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  quickEditProduct: (id, payload, source = 'pos_quick_edit') =>
    requestJson(
      `/api/v1/products/${encodeURIComponent(id)}/quick-edit?source=${encodeURIComponent(source)}`,
      {
        method: 'POST',
        body: JSON.stringify(payload),
      }
    ),
  listProductFieldChanges: (id) =>
    requestJson(`/api/v1/products/${encodeURIComponent(id)}/field-changes`),
  listCustomers: () => requestJson('/api/v1/customers'),
  createCustomer: (payload) =>
    requestJson('/api/v1/customers', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  updateCustomer: (id, payload) =>
    requestJson(`/api/v1/customers/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),
  async listOrders({ status = '', etag = '' } = {}) {
    const qs = status ? `?status=${encodeURIComponent(status)}` : '';
    const headers = {};
    if (etag) headers['If-None-Match'] = etag;
    const res = await fetch(`/api/v1/orders${qs}`, {
      credentials: 'same-origin',
      headers,
    });
    if (res.status === 304) {
      return { notModified: true, etag };
    }
    const ct = res.headers.get('content-type') || '';
    const data = ct.includes('application/json') ? await res.json().catch(() => null) : null;
    if (!res.ok) {
      throw new ApiError(res.status, data?.error, data?.message || res.statusText);
    }
    return {
      notModified: false,
      etag: res.headers.get('ETag') || '',
      orders: Array.isArray(data?.orders) ? data.orders : [],
    };
  },
  createOrder: (payload, idempotencyKey) =>
    requestJson('/api/v1/orders', {
      method: 'POST',
      headers: idempotencyKey ? { 'Idempotency-Key': idempotencyKey } : {},
      body: JSON.stringify(payload),
    }),
  confirmOrder: (id, payload) =>
    requestJson(`/api/v1/orders/${encodeURIComponent(id)}/confirm`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),
  approveOrder: (id) =>
    requestJson(`/api/v1/orders/${encodeURIComponent(id)}/approve`, {
      method: 'POST',
    }),
  addInstallment: (id, payload) =>
    requestJson(`/api/v1/orders/${encodeURIComponent(id)}/installments`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  voidOrder: (id, payload) =>
    requestJson(`/api/v1/orders/${encodeURIComponent(id)}/void`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  listShifts: () => requestJson('/api/v1/shifts'),
  openShift: (payload) =>
    requestJson('/api/v1/shifts/open', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  recordCashMovement: (shiftId, payload) =>
    requestJson(`/api/v1/shifts/${encodeURIComponent(shiftId)}/cash-movements`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  closeShift: (shiftId, payload) =>
    requestJson(`/api/v1/shifts/${encodeURIComponent(shiftId)}/close`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  updateShiftOpeningCash: (shiftId, payload) =>
    requestJson(`/api/v1/shifts/${encodeURIComponent(shiftId)}/opening-cash`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),
  deleteShift: (shiftId) =>
    requestJson(`/api/v1/shifts/${encodeURIComponent(shiftId)}`, {
      method: 'DELETE',
    }),
  getSettings: () => requestJson('/api/v1/settings'),
  updateSettings: (payload) =>
    requestJson('/api/v1/settings', {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),
  getReportSummary: ({ period = '30d', from = '', to = '' } = {}) => {
    const qs = new URLSearchParams({ period });
    if (from) qs.set('from', from);
    if (to) qs.set('to', to);
    return requestJson(`/api/v1/reports/summary?${qs.toString()}`);
  },
  reportExportUrl: (type = 'sales', { period = '30d', from = '', to = '' } = {}) => {
    const qs = new URLSearchParams({ type, period });
    if (from) qs.set('from', from);
    if (to) qs.set('to', to);
    return `/api/v1/reports/export?${qs.toString()}`;
  },
  getOrderQris: (id) => requestJson(`/api/v1/orders/${encodeURIComponent(id)}/qris`),
  listLocations: () => requestJson('/api/v1/locations'),
  createLocationArea: (payload) =>
    requestJson('/api/v1/locations/areas', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  createLocation: (payload) =>
    requestJson('/api/v1/locations', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  updateLocation: (id, payload) =>
    requestJson(`/api/v1/locations/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),
  moveItemLocation: (payload) =>
    requestJson('/api/v1/locations/move-item', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  listOpnameSessions: ({ status = '', locationId = '', limit = 0 } = {}) => {
    const qs = new URLSearchParams();
    if (status) qs.set('status', status);
    if (locationId) qs.set('location_id', locationId);
    if (limit) qs.set('limit', String(limit));
    const suffix = qs.toString() ? `?${qs.toString()}` : '';
    return requestJson(`/api/v1/opname/sessions${suffix}`);
  },
  createOpnameSession: (payload) =>
    requestJson('/api/v1/opname/sessions', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  getOpnameSession: (id) =>
    requestJson(`/api/v1/opname/sessions/${encodeURIComponent(id)}`),
  saveOpnameCounts: (id, payload) =>
    requestJson(`/api/v1/opname/sessions/${encodeURIComponent(id)}/counts`, {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),
  submitOpnameSession: (id) =>
    requestJson(`/api/v1/opname/sessions/${encodeURIComponent(id)}/submit`, {
      method: 'POST',
    }),
  recountOpnameSession: (id, payload) =>
    requestJson(`/api/v1/opname/sessions/${encodeURIComponent(id)}/recount`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  approveOpnameSession: (id, payload = {}) =>
    requestJson(`/api/v1/opname/sessions/${encodeURIComponent(id)}/approve`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  getPurchase: (purchaseId) =>
    requestJson(`/api/v1/purchases/${encodeURIComponent(purchaseId)}`),
  createPurchase: (payload) =>
    requestJson('/api/v1/purchases', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  updatePurchase: (id, payload) =>
    requestJson(`/api/v1/purchases/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),
  deletePurchase: (purchaseId) =>
    requestJson(`/api/v1/purchases/${encodeURIComponent(purchaseId)}`, {
      method: 'DELETE',
    }),
  getProductPurchaseHistory: (productId) =>
    requestJson(`/api/v1/purchases/products/${encodeURIComponent(productId)}/history`),
  updatePurchaseItemMeta: (purchaseId, itemId, payload) =>
    requestJson(
      `/api/v1/purchases/${encodeURIComponent(purchaseId)}/items/${encodeURIComponent(itemId)}/meta`,
      {
        method: 'PATCH',
        body: JSON.stringify(payload),
      }
    ),
  addPurchasePhoto: (purchaseId, formData) =>
    requestJson(`/api/v1/purchases/${encodeURIComponent(purchaseId)}/photos`, {
      method: 'POST',
      body: formData,
    }),
  updatePurchasePhoto: (purchaseId, photoId, patch) =>
    requestJson(
      `/api/v1/purchases/${encodeURIComponent(purchaseId)}/photos/${encodeURIComponent(photoId)}`,
      {
        method: 'PATCH',
        body: JSON.stringify(patch),
      }
    ),
  deletePurchasePhoto: (purchaseId, photoId) =>
    requestJson(
      `/api/v1/purchases/${encodeURIComponent(purchaseId)}/photos/${encodeURIComponent(photoId)}`,
      {
        method: 'DELETE',
      }
    ),
  createSupplier: (payload) =>
    requestJson('/api/v1/suppliers', {
      method: 'POST',
      body: JSON.stringify({
        name: payload?.name || '',
        phone: payload?.phone || '',
        address: payload?.address || '',
        notes: payload?.notes || '',
      }),
    }),
  splitPurchasePhoto: (purchaseId, photoId) =>
    requestJson(
      `/api/v1/purchases/${encodeURIComponent(purchaseId)}/photos/${encodeURIComponent(photoId)}/split`,
      {
        method: 'POST',
      }
    ),
  splitPurchaseDocuments: (purchaseId) =>
    requestJson(
      `/api/v1/purchases/${encodeURIComponent(purchaseId)}/split-documents`,
      {
        method: 'POST',
      }
    ),
  getPurchaseMergeCandidates: (purchaseId, q = '') => {
    const qs = q ? `?q=${encodeURIComponent(String(q).trim())}` : '';
    return requestJson(
      `/api/v1/purchases/${encodeURIComponent(purchaseId)}/merge-candidates${qs}`
    );
  },
  mergePurchasePhotoInto: (purchaseId, payload) =>
    requestJson(
      `/api/v1/purchases/${encodeURIComponent(purchaseId)}/merge-photo-into`,
      {
        method: 'POST',
        body: JSON.stringify(payload),
      }
    ),
  triggerPurchaseExtraction: (purchaseId) =>
    requestJson(
      `/api/v1/purchases/${encodeURIComponent(purchaseId)}/extract`,
      {
        method: 'POST',
      }
    ),
  getLatestPurchaseExtraction: (purchaseId, { includeRaw = false } = {}) => {
    const qs = includeRaw ? '?include_raw=1' : '';
    return requestJson(
      `/api/v1/purchases/${encodeURIComponent(purchaseId)}/extraction${qs}`
    );
  },
  commitPurchase: (purchaseId, payload) =>
    requestJson(
      `/api/v1/purchases/${encodeURIComponent(purchaseId)}/commit`,
      {
        method: 'POST',
        body: JSON.stringify(payload),
      }
    ),
  reopenPurchase: (purchaseId, reason) =>
    requestJson(
      `/api/v1/purchases/${encodeURIComponent(purchaseId)}/reopen`,
      {
        method: 'POST',
        body: JSON.stringify({ reason }),
      }
    ),
  async uploadDataUrlMedia(dataUrl, filename = 'photo.webp') {
    if (!dataUrl || !String(dataUrl).startsWith('data:')) return dataUrl || '';
    const blobRes = await fetch(dataUrl);
    const blob = await blobRes.blob();
    const fd = new FormData();
    fd.append('file', blob, filename);
    const uploaded = await requestJson('/api/v1/media/upload', {
      method: 'POST',
      body: fd,
    });
    return uploaded?.url || '';
  },
};
