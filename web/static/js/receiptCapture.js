export const RECEIPT_WEBP_STEPS = [
  [2400, 0.86],
  [2400, 0.78],
  [2400, 0.70],
  [2000, 0.72],
  [1600, 0.65],
];

export const RECEIPT_MAX_BYTES = 1_500_000;

export const AI_EXTRACTION_LABELS = {
  QUEUED: 'Antre',
  PROCESSING: 'Membaca...',
  READY_REVIEW: 'Siap Review',
  NEEDS_REVIEW: 'Perlu Cek',
  FAILED: 'Gagal',
  STALE: 'Basi',
  COMMITTED: 'Diterapkan',
};

export function createAiReviewState() {
  return {
    open: false,
    loading: false,
    committing: false,
    error: '',
    purchaseId: '',
    extractionId: '',
    status: '',
    photos: [],
    activePhotoIndex: 0,
    documents: [],
    hardFlags: [],
    aiNotes: [],
    affectStock: true,
    updateHppMaster: true,
    header: {
      supplier_id: '',
      supplier_name: '',
      invoice_no: '',
      purchase_date: '',
      sales_name: '',
      due_date: '',
      po_no: '',
      so_no: '',
      extra_metadata_pairs: [],
      ppn_amount: 0,
      discount_total: 0,
      rounding: 0,
      grand_total: 0,
    },
    items: [],
  };
}

export function getAiExtractionBadgeInfo(status) {
  const key = String(status || '').toUpperCase();
  const label = AI_EXTRACTION_LABELS[key] || '';
  if (!label) return null;
  let tone = 'neutral';
  if (key === 'READY_REVIEW' || key === 'COMMITTED') tone = 'ok';
  else if (key === 'NEEDS_REVIEW' || key === 'STALE') tone = 'warn';
  else if (key === 'FAILED') tone = 'error';
  else if (key === 'QUEUED' || key === 'PROCESSING') tone = 'busy';
  return { status: key, label, tone };
}

export function computeAiRowEffectiveHpp(item, header = {}) {
  const qty = Number(item?.qty || 0);
  const price = Number(item?.unit_price || 0);
  const lineDisc = Math.abs(Number(item?.line_discount || 0));
  if (!(qty > 0)) return 0;
  const lineNet = Math.max(0, qty * price - lineDisc);
  const baseUnitNet = lineNet / qty;
  const ppn = Number(header?.ppn_amount || 0);
  const sumRef = Number(header?.subtotal_ref || 0);
  const headerDisc = Math.abs(Number(header?.discount_total || 0));
  if (sumRef > 0 && (ppn > 0 || headerDisc > 0)) {
    const ratio = lineNet / sumRef;
    const allocatedNet = Math.max(0, lineNet - headerDisc * ratio + ppn * ratio);
    return Math.round((allocatedNet / qty) * 100) / 100;
  }
  return Math.round(baseUnitNet * 100) / 100;
}

export async function compressReceiptImageToWebp(file, compressor) {
  let result = null;
  for (const [maxDim, quality] of RECEIPT_WEBP_STEPS) {
    result = await compressor(file, maxDim, quality, { includeDataUrl: false });
    if (!result?.blob || result.blob.size <= RECEIPT_MAX_BYTES) {
      return result;
    }
  }
  return result;
}

export function createReceiptViewerState() {
  return {
    open: false,
    mode: 'draft',
    purchaseId: '',
    photos: [],
    pendingDeleteIds: [],
    activeIndex: 0,
    zoom: 1,
    panX: 0,
    panY: 0,
    stageW: 0,
    stageH: 0,
    natW: 0,
    natH: 0,
    expenseCategory: 'UNSET',
    paymentStatus: 'UNKNOWN',
    affectStock: true,
    supplierId: '',
    purchaseDate: '',
    dirty: false,
    headerDirty: false,
    supplierPickerOpen: false,
    supplierQuery: '',
    supplierCreating: false,
    composerFocused: false,
    saving: false,
    statusText: '',
    menuOpen: false,
    error: '',
    qualityWarning: '',
    pendingAppend: false,
  };
}

function makeLocalPhoto(file, idx, normalizeRotationDeg) {
  return {
    id: '',
    _localId: `draft-${Date.now()}-${idx}-${Math.random().toString(36).slice(2, 7)}`,
    _file: file,
    _isBlobUrl: true,
    _uploadFailed: false,
    _dirtyMeta: false,
    photo_url: URL.createObjectURL(file),
    doc_type: 'AUTO',
    doc_type_custom: '',
    note: '',
    rotation_deg: normalizeRotationDeg(0),
  };
}

function mapExistingPhoto(ph, idx, normalizeRotationDeg) {
  return {
    id: ph.id || '',
    _localId: ph.id || `ex-${idx}`,
    _file: null,
    _isBlobUrl: false,
    _uploadFailed: false,
    _dirtyMeta: false,
    photo_url: ph.photo_url || '',
    doc_type: ph.doc_type || 'AUTO',
    doc_type_custom: ph.doc_type_custom || '',
    note: ph.note || '',
    rotation_deg: normalizeRotationDeg(ph.rotation_deg || 0),
  };
}

function buildLocalPurchase(d, toLocalDateKey, normalizeRotationDeg) {
  const localId = d.purchaseId || `local-pur-${Date.now()}`;
  return {
    id: localId,
    supplier_id: d.supplierId || null,
    invoice_no: '',
    purchase_date: d.purchaseDate || toLocalDateKey(new Date()),
    payment_status: d.paymentStatus || 'UNKNOWN',
    expense_category: d.expenseCategory || 'UNSET',
    affect_stock: d.affectStock !== false,
    status: d.supplierId ? 'COMPLETED' : 'NEEDS_SUPPLIER',
    receipt_photo_url: d.photos[0]?.photo_url || '',
    photos: d.photos.map((ph, idx) => ({
      id: ph.id || `local-ph-${Date.now()}-${idx}`,
      photo_url: ph.photo_url,
      doc_type: ph.doc_type || 'AUTO',
      doc_type_custom: ph.doc_type_custom || '',
      note: ph.note || '',
      rotation_deg: normalizeRotationDeg(ph.rotation_deg || 0),
    })),
    items: [],
    total_amount: 0,
    created_at: new Date().toISOString(),
  };
}

function syncPurchasePhotosFromViewer(purchase, viewerPhotos, normalizeRotationDeg) {
  if (!purchase) return;
  const prevById = new Map(
    (Array.isArray(purchase.photos) ? purchase.photos : [])
      .filter((prev) => prev && prev.id)
      .map((prev) => [prev.id, prev]),
  );
  purchase.photos = viewerPhotos.map((ph) => {
    const prev = ph.id ? prevById.get(ph.id) : null;
    return {
      ...prev,
      id: ph.id,
      photo_url: ph.photo_url,
      doc_type: ph.doc_type || 'AUTO',
      doc_type_custom: ph.doc_type_custom || '',
      note: ph.note || '',
      rotation_deg: normalizeRotationDeg(ph.rotation_deg || 0),
    };
  });
  purchase.receipt_photo_url = purchase.photos[0]?.photo_url || '';
}

export function createReceiptCaptureMethods(deps) {
  const {
    apiClient,
    compressImageToWebp,
    revokeBlobUrl,
    normalizeRotationDeg,
    clampViewerZoom,
    computeReceiptFitScale,
    buildPhotoPatchPayload,
    PURCHASE_DOC_TYPE_OPTIONS,
    MAX_RECEIPT_BYTES,
    toLocalDateKey,
  } = deps;

  return {
    get activeReceiptPhoto() {
      const photos = this.receiptViewerDlg?.photos;
      if (!Array.isArray(photos) || photos.length === 0) return null;
      const idx = Math.max(0, Math.min(photos.length - 1, this.receiptViewerDlg.activeIndex || 0));
      return photos[idx] || null;
    },

    get activeReceiptFitScale() {
      const d = this.receiptViewerDlg;
      const p = this.activeReceiptPhoto;
      if (!d || !p) return 1;
      return computeReceiptFitScale(d.stageW, d.stageH, d.natW, d.natH, p.rotation_deg || 0);
    },

    get activeReceiptImageTransform() {
      const d = this.receiptViewerDlg;
      const p = this.activeReceiptPhoto;
      if (!d || !p) return '';
      const deg = normalizeRotationDeg(p.rotation_deg || 0);
      const scale = this.activeReceiptFitScale * clampViewerZoom(d.zoom || 1);
      const px = Number(d.panX || 0);
      const py = Number(d.panY || 0);
      return `translate3d(${px}px, ${py}px, 0) scale(${scale}) rotate(${deg}deg)`;
    },

    get receiptDocTypeChoices() {
      return PURCHASE_DOC_TYPE_OPTIONS.filter((opt) => opt.value !== 'ALL');
    },

    get viewerSupplierName() {
      const id = this.receiptViewerDlg?.supplierId;
      if (!id) return '';
      const sup = (this.suppliers || []).find((s) => s && s.id === id);
      return sup ? sup.name : '';
    },

    get filteredViewerSuppliers() {
      const q = String(this.receiptViewerDlg?.supplierQuery || '').trim().toLowerCase();
      const list = (this.suppliers || []).filter((s) => {
        if (!s || s.is_active === false) return false;
        if (!q) return true;
        return String(s.name || '').toLowerCase().includes(q);
      });
      return list.slice(0, 20);
    },

    get viewerSupplierExactMatch() {
      const q = String(this.receiptViewerDlg?.supplierQuery || '').trim().toLowerCase();
      if (!q) return true;
      return (this.suppliers || []).some(
        (s) => s && s.is_active !== false && String(s.name || '').trim().toLowerCase() === q,
      );
    },

    get hasFailedReceiptUploads() {
      return (this.receiptViewerDlg?.photos || []).some((ph) => ph && ph._uploadFailed);
    },

    _resetReceiptGestureState() {
      this._rvPointers = new Map();
      this._rvPinchStartDist = 0;
      this._rvPinchStartZoom = 1;
      this._rvDragStartX = 0;
      this._rvDragStartY = 0;
      this._rvPanStartX = 0;
      this._rvPanStartY = 0;
      this._rvSwipeStartX = 0;
      this._rvSwipeStartY = 0;
    },

    _revokeReceiptDraftUrls(photos) {
      if (!Array.isArray(photos)) return;
      for (const p of photos) {
        if (p && p._isBlobUrl && p.photo_url) {
          revokeBlobUrl(p.photo_url);
        }
      }
    },

    _measureReceiptStage() {
      const stage = this.$refs?.receiptViewerStage;
      if (!stage) return;
      const rect = stage.getBoundingClientRect();
      this.receiptViewerDlg.stageW = Math.round(rect.width);
      this.receiptViewerDlg.stageH = Math.round(rect.height);
    },

    _bindReceiptViewerResize() {
      if (this._rvResizeHandler) return;
      this._rvResizeHandler = () => {
        if (this.receiptViewerDlg.open) this._measureReceiptStage();
      };
      window.addEventListener('resize', this._rvResizeHandler);
    },

    _unbindReceiptViewerResize() {
      if (!this._rvResizeHandler) return;
      window.removeEventListener('resize', this._rvResizeHandler);
      this._rvResizeHandler = null;
    },

    triggerDirectReceiptCamera(mode = 'draft') {
      this.receiptViewerDlg.pendingAppend = mode === 'append';
      const input = this.$refs?.receiptNativeCameraInput;
      if (!input) return;
      input.value = '';
      input.click();
    },

    triggerDirectReceiptGallery(mode = 'draft') {
      this.receiptViewerDlg.pendingAppend = mode === 'append';
      const input = this.$refs?.receiptFilePicker;
      if (!input) return;
      input.value = '';
      input.click();
    },

    handleDirectReceiptFiles(event, mode = 'draft') {
      const files = Array.from(event?.target?.files || []);
      if (files.length === 0) {
        this.receiptViewerDlg.pendingAppend = false;
        return;
      }
      const isAppend = this.receiptViewerDlg.open && (mode === 'append' || this.receiptViewerDlg.pendingAppend);
      this.receiptViewerDlg.pendingAppend = false;
      const newItems = files.map((file, idx) => makeLocalPhoto(file, idx, normalizeRotationDeg));

      if (isAppend) {
        const startIdx = this.receiptViewerDlg.photos.length;
        this.receiptViewerDlg.photos.push(...newItems);
        this.receiptViewerDlg.activeIndex = startIdx;
        this.receiptViewerDlg.dirty = true;
        this.receiptViewerDlg.error = '';
        this.resetReceiptZoom();
        return;
      }

      this._openViewerWithDraftPhotos(newItems);
    },

    _openViewerWithDraftPhotos(photos) {
      this._revokeReceiptDraftUrls(this.receiptViewerDlg.photos);
      this._resetReceiptGestureState();
      this.receiptViewerDlg = {
        ...createReceiptViewerState(),
        open: true,
        mode: 'draft',
        photos,
        expenseCategory: this.receiptStickyExpenseCategory || 'UNSET',
        affectStock: this.receiptStickyAffectStock !== false,
        purchaseDate: toLocalDateKey(new Date()),
        dirty: true,
      };
      this.openDialog('receiptViewerDialog');
      this._bindReceiptViewerResize();
      this.$nextTick(() => this._measureReceiptStage());
    },

    openReceiptFilePicker(mode = 'draft', purchase = null) {
      if (mode === 'existing' && purchase?.id) {
        this.receiptViewerDlg.purchaseId = purchase.id;
      }
      this.triggerDirectReceiptGallery(mode);
    },

    handleReceiptFileSelection(event) {
      this.handleDirectReceiptFiles(event);
    },

    handleReceiptNativeCameraSelection(event) {
      this.handleDirectReceiptFiles(event);
    },

    openReceiptViewerForPurchase(purchase) {
      if (!purchase || !purchase.id) return;
      const rawPhotos = Array.isArray(purchase.photos) && purchase.photos.length > 0
        ? purchase.photos
        : purchase.receipt_photo_url
          ? [{
              id: '',
              photo_url: purchase.receipt_photo_url,
              doc_type: 'AUTO',
              doc_type_custom: '',
              note: purchase.notes || '',
              rotation_deg: 0,
            }]
          : [];
      if (rawPhotos.length === 0) {
        this.openPurchaseDialog(purchase);
        return;
      }
      this._revokeReceiptDraftUrls(this.receiptViewerDlg.photos);
      this._resetReceiptGestureState();
      this.receiptViewerDlg = {
        ...createReceiptViewerState(),
        open: true,
        mode: 'existing',
        purchaseId: purchase.id,
        photos: rawPhotos.map((ph, idx) => mapExistingPhoto(ph, idx, normalizeRotationDeg)),
        expenseCategory: purchase.expense_category || 'UNSET',
        paymentStatus: purchase.payment_status || 'UNKNOWN',
        affectStock: purchase.affect_stock !== false,
        supplierId: purchase.supplier_id || '',
        purchaseDate: purchase.purchase_date || toLocalDateKey(new Date()),
      };
      this.openDialog('receiptViewerDialog');
      this._bindReceiptViewerResize();
      this.$nextTick(() => this._measureReceiptStage());
    },

    closeReceiptViewer() {
      this.closeDialog('receiptViewerDialog');
    },

    onReceiptViewerClose() {
      this._revokeReceiptDraftUrls(this.receiptViewerDlg.photos);
      this._unbindReceiptViewerResize();
      this._resetReceiptGestureState();
      this.receiptViewerDlg = createReceiptViewerState();
    },

    onReceiptImgLoad(event) {
      const img = event?.target;
      if (!img) return;
      this.receiptViewerDlg.natW = img.naturalWidth || 0;
      this.receiptViewerDlg.natH = img.naturalHeight || 0;
      this.receiptViewerDlg.qualityWarning = this._evaluateReceiptPhotoQuality(img, img.naturalWidth || 0, img.naturalHeight || 0);
      this._measureReceiptStage();
    },

    _evaluateReceiptPhotoQuality(img, natW, natH) {
      if (natW > 0 && natH > 0 && Math.min(natW, natH) < 800) {
        return 'Resolusi foto rendah (<800px) — pastikan teks nota terbaca.';
      }
      try {
        const canvas = document.createElement('canvas');
        const size = 160;
        canvas.width = size;
        canvas.height = size;
        const ctx = canvas.getContext('2d', { willReadFrequently: true });
        if (!ctx) return '';
        ctx.drawImage(img, 0, 0, size, size);
        const data = ctx.getImageData(0, 0, size, size).data;
        let sum = 0;
        let clipped = 0;
        const total = data.length / 4;
        for (let i = 0; i < data.length; i += 4) {
          const lum = 0.299 * data[i] + 0.587 * data[i + 1] + 0.114 * data[i + 2];
          sum += lum;
          if (lum > 248) clipped += 1;
        }
        const avg = sum / total;
        if (avg < 45) return 'Foto terlalu gelap — coba nyalakan lampu atau pindah ke tempat terang.';
        if (avg > 235 || clipped / total > 0.45) return 'Foto terlalu silau — hindari pantulan cahaya langsung.';
      } catch {
        // Non-blocking: ignore tainted canvas / cross-origin image errors
      }
      return '';
    },

    selectReceiptPhoto(index) {
      const photos = this.receiptViewerDlg.photos;
      if (!Array.isArray(photos) || photos.length === 0) return;
      const next = Math.max(0, Math.min(photos.length - 1, Number(index) || 0));
      if (next === this.receiptViewerDlg.activeIndex) return;
      this.receiptViewerDlg.activeIndex = next;
      this.receiptViewerDlg.error = '';
      this.receiptViewerDlg.qualityWarning = '';
      this.resetReceiptZoom();
    },

    resetReceiptZoom() {
      this.receiptViewerDlg.zoom = 1;
      this.receiptViewerDlg.panX = 0;
      this.receiptViewerDlg.panY = 0;
    },

    onReceiptPointerDown(event) {
      if (!this._rvPointers) this._rvPointers = new Map();
      this._rvPointers.set(event.pointerId, { x: event.clientX, y: event.clientY });
      if (typeof event.currentTarget?.setPointerCapture === 'function') {
        try { event.currentTarget.setPointerCapture(event.pointerId); } catch {}
      }
      if (this._rvPointers.size === 2) {
        const pts = Array.from(this._rvPointers.values());
        this._rvPinchStartDist = Math.hypot(pts[1].x - pts[0].x, pts[1].y - pts[0].y) || 1;
        this._rvPinchStartZoom = this.receiptViewerDlg.zoom || 1;
      } else if (this._rvPointers.size === 1) {
        this._rvDragStartX = event.clientX;
        this._rvDragStartY = event.clientY;
        this._rvPanStartX = this.receiptViewerDlg.panX || 0;
        this._rvPanStartY = this.receiptViewerDlg.panY || 0;
        this._rvSwipeStartX = event.clientX;
        this._rvSwipeStartY = event.clientY;
      }
    },

    onReceiptPointerMove(event) {
      if (!this._rvPointers || !this._rvPointers.has(event.pointerId)) return;
      this._rvPointers.set(event.pointerId, { x: event.clientX, y: event.clientY });
      if (this._rvPointers.size === 2) {
        const pts = Array.from(this._rvPointers.values());
        const dist = Math.hypot(pts[1].x - pts[0].x, pts[1].y - pts[0].y);
        if (this._rvPinchStartDist > 0) {
          this.receiptViewerDlg.zoom = clampViewerZoom(this._rvPinchStartZoom * (dist / this._rvPinchStartDist));
        }
      } else if (this._rvPointers.size === 1 && (this.receiptViewerDlg.zoom || 1) > 1) {
        this.receiptViewerDlg.panX = this._rvPanStartX + (event.clientX - this._rvDragStartX);
        this.receiptViewerDlg.panY = this._rvPanStartY + (event.clientY - this._rvDragStartY);
      }
    },

    onReceiptPointerUp(event) {
      if (!this._rvPointers) return;
      const wasSingle = this._rvPointers.size === 1;
      this._rvPointers.delete(event.pointerId);
      if (wasSingle && (this.receiptViewerDlg.zoom || 1) === 1) {
        const dx = event.clientX - this._rvSwipeStartX;
        const dy = event.clientY - this._rvSwipeStartY;
        if (Math.abs(dx) > 55 && Math.abs(dx) > Math.abs(dy) * 1.4) {
          this.selectReceiptPhoto(this.receiptViewerDlg.activeIndex + (dx < 0 ? 1 : -1));
        }
      }
    },

    onReceiptDoubleClick() {
      if ((this.receiptViewerDlg.zoom || 1) > 1) {
        this.resetReceiptZoom();
      } else {
        this.receiptViewerDlg.zoom = 2.5;
      }
    },

    onReceiptWheel(event) {
      const delta = event.deltaY < 0 ? 0.25 : -0.25;
      const next = clampViewerZoom((this.receiptViewerDlg.zoom || 1) + delta);
      this.receiptViewerDlg.zoom = next;
      if (next === 1) {
        this.receiptViewerDlg.panX = 0;
        this.receiptViewerDlg.panY = 0;
      }
    },

    rotateActiveReceiptPhoto(delta = 90) {
      const photo = this.activeReceiptPhoto;
      if (!photo) return;
      photo.rotation_deg = normalizeRotationDeg((photo.rotation_deg || 0) + delta);
      if (photo.id) photo._dirtyMeta = true;
      this.receiptViewerDlg.panX = 0;
      this.receiptViewerDlg.panY = 0;
      this.receiptViewerDlg.dirty = true;
      this.receiptViewerDlg.error = '';
    },

    updateActivePhotoMeta(patch) {
      const photo = this.activeReceiptPhoto;
      if (!photo) return;
      const cleanPatch = buildPhotoPatchPayload(patch);
      if (Object.keys(cleanPatch).length === 0) return;
      Object.assign(photo, cleanPatch);
      if (photo.id) photo._dirtyMeta = true;
      this.receiptViewerDlg.dirty = true;
      this.receiptViewerDlg.error = '';
    },

    updateViewerPurchaseMeta(patch) {
      if (!patch || typeof patch !== 'object') return;
      if (patch.expense_category !== undefined) {
        this.receiptViewerDlg.expenseCategory = patch.expense_category;
        this.receiptStickyExpenseCategory = patch.expense_category;
      }
      if (patch.payment_status !== undefined) {
        this.receiptViewerDlg.paymentStatus = patch.payment_status;
      }
      if (patch.affect_stock !== undefined) {
        this.receiptViewerDlg.affectStock = Boolean(patch.affect_stock);
        this.receiptStickyAffectStock = Boolean(patch.affect_stock);
      }
      if (patch.supplier_id !== undefined) {
        this.receiptViewerDlg.supplierId = patch.supplier_id || '';
      }
      this.receiptViewerDlg.headerDirty = true;
      this.receiptViewerDlg.dirty = true;
      this.receiptViewerDlg.error = '';
    },

    removeReceiptPhotoLocal(idx) {
      const photos = this.receiptViewerDlg.photos;
      if (!Array.isArray(photos) || idx < 0 || idx >= photos.length) return;
      const [removed] = photos.splice(idx, 1);
      if (removed) {
        if (removed.id) {
          this.receiptViewerDlg.pendingDeleteIds.push(removed.id);
        } else if (removed._isBlobUrl && removed.photo_url) {
          revokeBlobUrl(removed.photo_url);
        }
      }
      this.receiptViewerDlg.dirty = true;
      this.receiptViewerDlg.error = '';
      if (photos.length === 0) {
        this.receiptViewerDlg.activeIndex = 0;
      } else {
        this.receiptViewerDlg.activeIndex = Math.min(this.receiptViewerDlg.activeIndex, photos.length - 1);
      }
      this.resetReceiptZoom();
    },

    openViewerSupplierPicker() {
      this.receiptViewerDlg.supplierPickerOpen = true;
      this.receiptViewerDlg.supplierQuery = '';
      this.$nextTick(() => this.$refs?.viewerSupplierSearchInput?.focus?.());
    },

    closeViewerSupplierPicker() {
      this.receiptViewerDlg.supplierPickerOpen = false;
      this.receiptViewerDlg.supplierQuery = '';
    },

    selectViewerSupplier(sup) {
      this.updateViewerPurchaseMeta({ supplier_id: sup?.id || null });
      this.closeViewerSupplierPicker();
    },

    async createViewerSupplierFromQuery() {
      const name = String(this.receiptViewerDlg.supplierQuery || '').trim();
      if (!name || this.receiptViewerDlg.supplierCreating) return;
      this.receiptViewerDlg.supplierCreating = true;
      this.receiptViewerDlg.error = '';
      try {
        const res = this.dataSource === 'api'
          ? await apiClient.createSupplier({ name })
          : { id: `local-sup-${Date.now()}`, name, is_active: true };
        const created = res?.supplier || res;
        if (created && created.id) {
          if (!this.suppliers.some((s) => s && s.id === created.id)) {
            this.suppliers = [created, ...this.suppliers];
          }
          this.updateViewerPurchaseMeta({ supplier_id: created.id });
          this.closeViewerSupplierPicker();
        }
      } catch (err) {
        this.receiptViewerDlg.error = err?.message || 'Gagal menambah PT baru.';
      } finally {
        this.receiptViewerDlg.supplierCreating = false;
      }
    },

    autoGrowReceiptNote(el) {
      if (!el) return;
      el.style.height = 'auto';
      const nextH = Math.min(120, Math.max(38, el.scrollHeight || 38));
      el.style.height = `${nextH}px`;
    },

    async _prepareReceiptUploadBlob(file) {
      const isWebp = String(file?.type || '').toLowerCase() === 'image/webp'
        || /\.webp$/i.test(String(file?.name || ''));
      if (file && isWebp && file.size > 0 && file.size <= MAX_RECEIPT_BYTES) {
        return { blob: file, filename: file.name || 'nota.webp' };
      }
      try {
        const compressed = await compressReceiptImageToWebp(file, compressImageToWebp);
        if (compressed?.blob) {
          return { blob: compressed.blob, filename: compressed.label || 'nota.webp' };
        }
        const res = await fetch(compressed.dataUrl);
        return { blob: await res.blob(), filename: compressed.label || 'nota.webp' };
      } catch {
        if (file && file.size <= MAX_RECEIPT_BYTES) {
          return { blob: file, filename: file.name || 'nota.jpg' };
        }
        throw new Error('Ukuran gambar melebihi batas maksimal 2 MB.');
      }
    },

    async _uploadPendingReceiptPhotos(purchaseId) {
      let failedCount = 0;
      const total = this.receiptViewerDlg.photos.length;
      for (let i = 0; i < total; i += 1) {
        const item = this.receiptViewerDlg.photos[i];
        if (!item || item.id || !item._file) continue;
        this.receiptViewerDlg.statusText = `Mengunggah ${i + 1}/${total}...`;
        try {
          const { blob, filename } = await this._prepareReceiptUploadBlob(item._file);
          const fd = new FormData();
          fd.append('file', blob, filename);
          if (item.doc_type) fd.append('doc_type', item.doc_type);
          if (item.doc_type_custom) fd.append('doc_type_custom', item.doc_type_custom);
          if (item.note) fd.append('note', item.note);
          fd.append('rotation_deg', String(normalizeRotationDeg(item.rotation_deg || 0)));
          const savedPhoto = await apiClient.addPurchasePhoto(purchaseId, fd);
          item.id = savedPhoto?.id || item.id;
          if (savedPhoto?.photo_url) {
            if (item._isBlobUrl) revokeBlobUrl(item.photo_url);
            item.photo_url = savedPhoto.photo_url;
            item._isBlobUrl = false;
          }
          item._uploadFailed = false;
          item._dirtyMeta = false;
        } catch (err) {
          item._uploadFailed = true;
          failedCount += 1;
          this.receiptViewerDlg.error = err?.message || `Foto #${i + 1} gagal diunggah. Coba simpan ulang.`;
        }
      }
      return failedCount;
    },

    async _commitDirtyPhotoMetadata(purchaseId) {
      for (const ph of this.receiptViewerDlg.photos) {
        if (!ph || !ph.id || !ph._dirtyMeta) continue;
        const patch = buildPhotoPatchPayload({
          doc_type: ph.doc_type,
          doc_type_custom: ph.doc_type_custom,
          note: ph.note,
          rotation_deg: ph.rotation_deg,
        });
        if (Object.keys(patch).length > 0) {
          await apiClient.updatePurchasePhoto(purchaseId, ph.id, patch);
        }
        ph._dirtyMeta = false;
      }
    },

    async _commitPendingDeletes(purchaseId) {
      const ids = [...this.receiptViewerDlg.pendingDeleteIds];
      this.receiptViewerDlg.pendingDeleteIds = [];
      for (const photoId of ids) {
        await apiClient.deletePurchasePhoto(purchaseId, photoId);
      }
    },

    async _ensurePurchaseHeaderCommitted() {
      const d = this.receiptViewerDlg;
      const payload = {
        supplier_id: d.supplierId || null,
        invoice_no: '',
        purchase_date: d.purchaseDate || toLocalDateKey(new Date()),
        payment_status: d.paymentStatus || 'UNKNOWN',
        expense_category: d.expenseCategory || 'UNSET',
        affect_stock: d.affectStock !== false,
      };
      if (!d.purchaseId) {
        d.statusText = 'Membuat nota...';
        const created = await apiClient.createPurchase({ ...payload, items: [] });
        if (!created?.id) throw new Error('Gagal membuat nota baru.');
        d.purchaseId = created.id;
        this._upsertPurchaseLocal(created);
        d.headerDirty = false;
        return created.id;
      }
      if (d.headerDirty) {
        d.statusText = 'Menyimpan rincian...';
        const updated = await apiClient.updatePurchase(d.purchaseId, {
          supplier_id: payload.supplier_id,
          payment_status: payload.payment_status,
          expense_category: payload.expense_category,
          affect_stock: payload.affect_stock,
        });
        if (updated && updated.id) this._upsertPurchaseLocal(updated);
        d.headerDirty = false;
      }
      return d.purchaseId;
    },

    async saveReceiptViewerChanges() {
      if (this.receiptViewerDlg.saving) return;
      this.receiptViewerDlg.saving = true;
      this.receiptViewerDlg.error = '';
      this.receiptViewerDlg.menuOpen = false;
      this.receiptStickyExpenseCategory = this.receiptViewerDlg.expenseCategory || 'UNSET';
      this.receiptStickyAffectStock = this.receiptViewerDlg.affectStock !== false;

      try {
        if (this.dataSource !== 'api') {
          this._upsertPurchaseLocal(buildLocalPurchase(this.receiptViewerDlg, toLocalDateKey, normalizeRotationDeg));
          this.pushToast('Nota tersimpan');
          this.closeReceiptViewer();
          return;
        }
        const purchaseId = await this._ensurePurchaseHeaderCommitted();
        const failedCount = await this._uploadPendingReceiptPhotos(purchaseId);
        if (failedCount > 0) {
          this.receiptViewerDlg.statusText = `${failedCount} foto gagal`;
          return;
        }
        await this._commitDirtyPhotoMetadata(purchaseId);
        await this._commitPendingDeletes(purchaseId);
        const existing = this.purchases.find((p) => p.id === purchaseId);
        syncPurchasePhotosFromViewer(existing, this.receiptViewerDlg.photos, normalizeRotationDeg);
        this.receiptViewerDlg.dirty = false;
        this.pushToast('Nota tersimpan');
        this.closeReceiptViewer();
      } catch (err) {
        this.receiptViewerDlg.statusText = '';
        this.receiptViewerDlg.error = err?.message || 'Gagal menyimpan nota.';
      } finally {
        this.receiptViewerDlg.saving = false;
      }
    },

    async saveDraftReceiptSession() {
      return this.saveReceiptViewerChanges();
    },

    async splitActiveReceiptPhoto() {
      const photo = this.activeReceiptPhoto;
      if (!photo || !photo.id || this.receiptViewerDlg.photos.length <= 1) return;
      if (this.dataSource !== 'api') return;
      this.receiptViewerDlg.saving = true;
      this.receiptViewerDlg.error = '';
      try {
        const res = await apiClient.splitPurchasePhoto(this.receiptViewerDlg.purchaseId, photo.id);
        if (res?.source_purchase) this._upsertPurchaseLocal(res.source_purchase);
        if (res?.new_purchase) this._upsertPurchaseLocal(res.new_purchase);
        this.receiptViewerDlg.photos = this.receiptViewerDlg.photos.filter((ph) => ph.id !== photo.id);
        this.receiptViewerDlg.activeIndex = Math.max(0, this.receiptViewerDlg.activeIndex - 1);
        this.receiptViewerDlg.menuOpen = false;
        this.pushToast('Dipisahkan ke nota baru');
      } catch (err) {
        this.receiptViewerDlg.error = err?.message || 'Gagal memisahkan foto.';
      } finally {
        this.receiptViewerDlg.saving = false;
      }
    },

    openPurchaseDetailsFromViewer() {
      const purchase = this.purchases.find((p) => p.id === this.receiptViewerDlg.purchaseId) || null;
      this.closeReceiptViewer();
      this.$nextTick(() => this.openPurchaseDialog(purchase));
    },

    getPurchaseAiBadge(purchase) {
      if (!purchase || !purchase.id) return null;
      const cached = this.aiExtractionsByPurchaseId?.[purchase.id];
      const status = cached?.status || purchase.extraction_status || '';
      return getAiExtractionBadgeInfo(status);
    },

    isPurchaseAiBusy(purchaseId) {
      if (!purchaseId) return false;
      if (this._aiTriggeringIds?.[purchaseId]) return true;
      const status = String(this.aiExtractionsByPurchaseId?.[purchaseId]?.status || '').toUpperCase();
      return status === 'QUEUED' || status === 'PROCESSING';
    },

    async triggerPurchaseAiExtract(purchaseOrId) {
      const purchaseId = typeof purchaseOrId === 'string' ? purchaseOrId : purchaseOrId?.id;
      if (!purchaseId) return;
      if (!this._aiTriggeringIds) this._aiTriggeringIds = {};
      if (!this.aiExtractionsByPurchaseId) this.aiExtractionsByPurchaseId = {};
      if (this.isPurchaseAiBusy(purchaseId)) return;

      this._aiTriggeringIds = { ...this._aiTriggeringIds, [purchaseId]: true };
      try {
        const res = await apiClient.triggerPurchaseExtraction(purchaseId);
        const ext = res?.extraction || res || { status: 'QUEUED' };
        this.aiExtractionsByPurchaseId = {
          ...this.aiExtractionsByPurchaseId,
          [purchaseId]: { ...ext, status: ext.status || 'QUEUED' },
        };
        const p = (this.purchases || []).find((row) => row && row.id === purchaseId);
        if (p) p.extraction_status = ext.status || 'QUEUED';
        this.pushToast('Pembacaan nota AI dimulai');
        this._startAiExtractPolling(purchaseId);
      } catch (err) {
        this.pushToast(err?.message || 'Gagal memulai baca nota AI');
      } finally {
        const next = { ...(this._aiTriggeringIds || {}) };
        delete next[purchaseId];
        this._aiTriggeringIds = next;
      }
    },

    _startAiExtractPolling(purchaseId, maxAttempts = 30, intervalMs = 3000) {
      if (!this._aiPollTimers) this._aiPollTimers = {};
      if (this._aiPollTimers[purchaseId]) {
        clearTimeout(this._aiPollTimers[purchaseId]);
      }
      let attempts = 0;
      const tick = async () => {
        attempts += 1;
        try {
          const res = await apiClient.getLatestPurchaseExtraction(purchaseId);
          const ext = res?.extraction || res;
          if (ext && ext.status) {
            this.aiExtractionsByPurchaseId = {
              ...(this.aiExtractionsByPurchaseId || {}),
              [purchaseId]: ext,
            };
            const p = (this.purchases || []).find((row) => row && row.id === purchaseId);
            if (p) p.extraction_status = ext.status;
            const upper = String(ext.status).toUpperCase();
            if (upper !== 'QUEUED' && upper !== 'PROCESSING') {
              delete this._aiPollTimers[purchaseId];
              return;
            }
          }
        } catch {
          // Bounded silent retry on transient polling error
        }
        if (attempts < maxAttempts) {
          this._aiPollTimers[purchaseId] = setTimeout(tick, intervalMs);
        } else {
          delete this._aiPollTimers[purchaseId];
        }
      };
      this._aiPollTimers[purchaseId] = setTimeout(tick, intervalMs);
    },

    _buildAiUnitOptions(product) {
      if (!product) return [];
      const seen = new Set();
      const out = [];
      const base = String(product.base_unit || 'PCS').trim().toUpperCase();
      if (base) {
        seen.add(base);
        out.push({ unit_name: base, conversion: 1 });
      }
      const units = Array.isArray(product.units) ? product.units : [];
      for (const u of units) {
        const name = String(u?.unit_name || u?.name || '').trim().toUpperCase();
        if (!name || seen.has(name)) continue;
        seen.add(name);
        out.push({ unit_name: name, conversion: Number(u?.conversion || 1) || 1 });
      }
      return out;
    },

    _hydrateAiReviewFromExtraction(purchase, ext) {
      const result = ext?.extracted_json || ext?.result_json || ext?.result || ext?.extracted || {};
      const rawDocs = Array.isArray(ext?.documents_json)
        ? ext.documents_json
        : Array.isArray(result?.documents)
          ? result.documents
          : [];
      const documents = rawDocs.map((doc, idx) => ({
        index: idx,
        doc_type: doc?.doc_type || 'FAKTUR',
        invoice_number: doc?.invoice_number || doc?.invoice_no || '',
        supplier_name: doc?.supplier_name || doc?.supplier || '',
        role: doc?.role || (idx === 0 ? 'PRIMARY' : 'REFERENCE_ONLY'),
      }));

      const extraMetaObj = result?.extra_metadata && typeof result.extra_metadata === 'object'
        ? result.extra_metadata
        : {};
      const ignoredMetaKeys = new Set([
        'sales_name', 'salesman', 'sales', 'penjual',
        'due_date', 'jatuh_tempo', 'term', 'top',
        'po_no', 'nomor_po', 'so_no', 'nomor_so',
        'customer', 'pelanggan', 'alamat_customer', 'customer_address', 'delivery_address', 'halaman',
      ]);
      const extraPairs = Object.entries(extraMetaObj)
        .filter(([key, value]) => {
          const k = String(key || '').trim().toLowerCase();
          return k && !ignoredMetaKeys.has(k) && String(value ?? '').trim() !== '';
        })
        .map(([key, value]) => ({
          key: String(key),
          value: value == null ? '' : String(value),
        }));

      const rawItems = Array.isArray(result?.items) ? result.items : [];
      const subtotalRef = rawItems.reduce((sum, it) => {
        const q = Number(it?.qty || 0);
        const pr = Number(it?.unit_price || 0);
        const d = Math.abs(Number(it?.line_discount || 0));
        return sum + Math.max(0, q * pr - d);
      }, 0);

      const detectedSupplierName = String(result?.supplier_name || result?.supplier || '').trim();
      let resolvedSupplierId = purchase?.supplier_id || '';
      let resolvedSupplierQuery = '';
      if (resolvedSupplierId) {
        const existingSup = (this.suppliers || []).find((s) => s && s.id === resolvedSupplierId);
        resolvedSupplierQuery = existingSup?.name || detectedSupplierName;
      } else if (detectedSupplierName) {
        const norm = (v) => String(v || '').toLowerCase().replace(/^(pt\.?|cv\.?|ud\.?|toko)\s+/i, '').replace(/[^a-z0-9]+/g, ' ').trim();
        const targetNorm = norm(detectedSupplierName);
        const matchedSup = (this.suppliers || []).find((s) => s && s.is_active !== false && norm(s.name) === targetNorm);
        if (matchedSup) {
          resolvedSupplierId = matchedSup.id;
          resolvedSupplierQuery = matchedSup.name;
        } else {
          resolvedSupplierQuery = detectedSupplierName;
        }
      }

      const header = {
        supplier_id: resolvedSupplierId,
        supplier_name: detectedSupplierName,
        supplier_query: resolvedSupplierQuery,
        supplier_picker_open: false,
        supplier_creating: false,
        invoice_no: result?.invoice_number || result?.invoice_no || purchase?.invoice_no || '',
        purchase_date: result?.purchase_date || result?.date || purchase?.purchase_date || toLocalDateKey(new Date()),
        sales_name: result?.sales_name || extraMetaObj.sales_name || extraMetaObj.salesman || extraMetaObj.penjual || extraMetaObj.sales || '',
        due_date: result?.due_date || extraMetaObj.due_date || extraMetaObj.jatuh_tempo || extraMetaObj.term || extraMetaObj.top || '',
        po_no: result?.po_no || extraMetaObj.po_no || extraMetaObj.nomor_po || '',
        so_no: result?.so_no || extraMetaObj.so_no || extraMetaObj.nomor_so || '',
        extra_metadata_pairs: extraPairs,
        show_extra_meta: false,
        ppn_amount: Number(result?.ppn_amount || 0),
        discount_total: Math.abs(Number(result?.discount_total || 0)),
        rounding: Number(result?.rounding || 0),
        grand_total: Number(result?.grand_total || 0),
        subtotal_ref: subtotalRef,
      };

      const suggByIndex = new Map();
      if (Array.isArray(ext?.match_suggestions)) {
        for (const s of ext.match_suggestions) {
          if (s && typeof s.item_index === 'number') {
            suggByIndex.set(s.item_index, Array.isArray(s.candidates) ? s.candidates.slice(0, 3) : []);
          }
        }
      }

      const items = rawItems.map((it, idx) => {
        const rawSugg = suggByIndex.get(idx) || (Array.isArray(it?.match_suggestions) ? it.match_suggestions.slice(0, 3) : []);
        const suggestions = rawSugg.map((s) => ({
          id: s.product_id || s.id || '',
          product_id: s.product_id || s.id || '',
          name: s.product_name || s.name || '',
          product_name: s.product_name || s.name || '',
          is_alias: Boolean(s.is_alias || s.source === 'ALIAS'),
          score: Number(s.score || 0),
        })).filter((s) => s.id && s.name);
        const matchedProd = it?.product_id
          ? (this.products || []).find((p) => p && p.id === it.product_id)
          : null;
        const row = {
          _key: `ai-row-${idx}-${Math.random().toString(36).slice(2, 6)}`,
          raw_name: it?.raw_name || it?.name || '',
          product_id: matchedProd?.id || it?.product_id || '',
          product_query: matchedProd?.name || it?.matched_product_name || '',
          match_suggestions: suggestions,
          unit_name: String(it?.unit_name || it?.unit || (matchedProd?.base_unit || 'PCS')).toUpperCase(),
          unit_options: matchedProd ? this._buildAiUnitOptions(matchedProd) : [],
          qty: Number(it?.qty || 0),
          unit_price: Number(it?.unit_price || 0),
          line_discount: Math.abs(Number(it?.line_discount || 0)),
          effective_hpp: 0,
          save_alias: Boolean(suggestions.length === 0 || !suggestions[0]?.is_alias),
          pickerOpen: false,
          unreadable: Boolean(it?.unreadable),
          note: it?.note || '',
        };
        row.effective_hpp = computeAiRowEffectiveHpp(row, header);
        return row;
      });

      const photos = Array.isArray(purchase?.photos) && purchase.photos.length > 0
        ? purchase.photos
        : purchase?.receipt_photo_url
          ? [{ id: '', photo_url: purchase.receipt_photo_url, rotation_deg: 0 }]
          : [];

      const hardFlags = Array.isArray(ext?.hard_flags)
        ? ext.hard_flags
        : Array.isArray(result?.hard_flags)
          ? result.hard_flags
          : [];
      const aiNotes = Array.isArray(ext?.ai_notes)
        ? ext.ai_notes
        : Array.isArray(result?.notes)
          ? result.notes
          : [];

      return {
        ...createAiReviewState(),
        open: true,
        purchaseId: purchase?.id || '',
        extractionId: ext?.id || '',
        status: ext?.status || 'READY_REVIEW',
        photos,
        activePhotoIndex: 0,
        documents,
        hardFlags,
        aiNotes,
        affectStock: purchase?.affect_stock !== false,
        updateHppMaster: true,
        header,
        items,
      };
    },

    async openAiReviewForPurchase(purchaseOrId) {
      const purchase = typeof purchaseOrId === 'string'
        ? (this.purchases || []).find((p) => p && p.id === purchaseOrId)
        : purchaseOrId;
      if (!purchase || !purchase.id) return;

      this.aiReviewDlg = {
        ...createAiReviewState(),
        open: true,
        loading: true,
        purchaseId: purchase.id,
        photos: Array.isArray(purchase.photos) ? purchase.photos : [],
      };
      this.openDialog('aiReviewDialog');

      try {
        let ext = this.aiExtractionsByPurchaseId?.[purchase.id] || null;
        if (!ext || (!ext.extracted_json && !ext.result_json && !ext.result && !ext.extracted)) {
          const res = await apiClient.getLatestPurchaseExtraction(purchase.id);
          ext = res?.extraction || res || null;
          if (ext) {
            this.aiExtractionsByPurchaseId = {
              ...(this.aiExtractionsByPurchaseId || {}),
              [purchase.id]: ext,
            };
          }
        }
        this.aiReviewDlg = this._hydrateAiReviewFromExtraction(purchase, ext || {});
      } catch (err) {
        this.aiReviewDlg.loading = false;
        this.aiReviewDlg.error = err?.message || 'Belum ada hasil ekstraksi AI untuk nota ini.';
      }
    },

    closeAiReview() {
      this.closeDialog('aiReviewDialog');
    },

    onAiReviewClose() {
      this.aiReviewDlg = createAiReviewState();
    },

    setAiDocumentRole(docIndex, role) {
      const docs = this.aiReviewDlg?.documents;
      if (!Array.isArray(docs) || !docs[docIndex]) return;
      docs[docIndex].role = role === 'REFERENCE_ONLY' ? 'REFERENCE_ONLY' : 'PRIMARY';
    },

    formatAiHardFlagLabel(fl) {
      const raw = typeof fl === 'string' ? fl : (fl?.message || fl?.code || '');
      const map = {
        multi_receipt_detected: 'Terdeteksi lebih dari 1 nota dalam sesi foto ini — periksa apakah perlu dipisah atau pilih nota utamanya.',
        arithmetic_mismatch: 'Hitungan subtotal / total nota berbeda dengan jumlah barang — cek kembali angka.',
        grand_total_mismatch: 'Total akhir nota tidak cocok dengan penjumlahan item — cek diskon/PPN.',
        baris_tidak_terbaca: 'Ada baris tulisan yang kurang jelas terbaca AI — periksa foto nota.',
        item_kosong: 'Belum ada baris barang yang terbaca dari foto ini.',
        dokumen_non_standar: 'Jenis dokumen bukan faktur beli biasa (mis. surat jalan / kwitansi).',
        item_asing_perlu_cek: 'Ada nama barang yang belum cocok dengan katalog toko.',
      };
      return map[raw] || raw;
    },

    rotateAiReviewActivePhoto() {
      const ph = this.aiReviewDlg?.photos?.[this.aiReviewDlg.activePhotoIndex];
      if (!ph) return;
      ph.rotation_deg = normalizeRotationDeg((ph.rotation_deg || 0) + 90);
    },

    filteredSuppliersForAiReview() {
      const q = String(this.aiReviewDlg?.header?.supplier_query || '').trim().toLowerCase();
      return (this.suppliers || [])
        .filter((s) => s && s.is_active !== false && (!q || String(s.name || '').toLowerCase().includes(q)))
        .slice(0, 12);
    },

    selectAiReviewSupplier(sup) {
      if (!this.aiReviewDlg?.header) return;
      this.aiReviewDlg.header.supplier_id = sup?.id || '';
      this.aiReviewDlg.header.supplier_query = sup?.name || '';
      this.aiReviewDlg.header.supplier_picker_open = false;
    },

    async createAiReviewSupplierFromQuery() {
      const h = this.aiReviewDlg?.header;
      if (!h || h.supplier_creating) return;
      const name = String(h.supplier_query || h.supplier_name || '').trim();
      if (!name) return;
      h.supplier_creating = true;
      this.aiReviewDlg.error = '';
      try {
        const res = this.dataSource === 'api'
          ? await apiClient.createSupplier({ name })
          : { id: `local-sup-${Date.now()}`, name, is_active: true };
        const created = res?.supplier || res;
        if (created && created.id) {
          if (!this.suppliers.some((s) => s && s.id === created.id)) {
            this.suppliers = [created, ...this.suppliers];
          }
          h.supplier_id = created.id;
          h.supplier_query = created.name;
          h.supplier_picker_open = false;
          this.pushToast(`PT "${created.name}" ditambahkan & dipilih`);
        }
      } catch (err) {
        this.aiReviewDlg.error = err?.message || 'Gagal menambahkan PT baru.';
      } finally {
        h.supplier_creating = false;
      }
    },

    recalcAiRowHpp(row) {
      if (!row) return;
      const items = this.aiReviewDlg?.items || [];
      const subtotalRef = items.reduce((sum, it) => {
        const q = Number(it?.qty || 0);
        const pr = Number(it?.unit_price || 0);
        const d = Math.abs(Number(it?.line_discount || 0));
        return sum + Math.max(0, q * pr - d);
      }, 0);
      this.aiReviewDlg.header.subtotal_ref = subtotalRef;
      row.effective_hpp = computeAiRowEffectiveHpp(row, this.aiReviewDlg.header);
    },

    filteredProductsForAiRow(row) {
      const q = String(row?.product_query || '').trim().toLowerCase();
      if (!q && Array.isArray(row?.match_suggestions) && row.match_suggestions.length > 0) {
        return row.match_suggestions.slice(0, 3).map((s) => ({
          id: s.product_id || s.id,
          name: s.product_name || s.name || '',
          is_alias: Boolean(s.is_alias || s.source === 'ALIAS'),
          score: s.score,
          _raw: (this.products || []).find((p) => p && p.id === (s.product_id || s.id)) || null,
        }));
      }
      return (this.products || [])
        .filter((p) => {
          if (!p || p.is_active === false) return false;
          if (!q) return true;
          return `${p.name || ''} ${p.sku || ''} ${p.alias || ''}`.toLowerCase().includes(q);
        })
        .slice(0, 15)
        .map((p) => ({
          id: p.id,
          name: p.name,
          is_alias: false,
          _raw: p,
        }));
    },

    selectAiRowProduct(row, option) {
      if (!row || !option) return;
      const prod = option._raw || (this.products || []).find((p) => p && p.id === option.id) || null;
      row.product_id = option.id || '';
      row.product_query = option.name || prod?.name || '';
      if (prod) {
        row.unit_options = this._buildAiUnitOptions(prod);
        if (!row.unit_options.some((u) => u.unit_name === row.unit_name) && row.unit_options[0]) {
          row.unit_name = row.unit_options[0].unit_name;
        }
      }
      row.pickerOpen = false;
    },

    async submitAiReviewCommit() {
      const d = this.aiReviewDlg;
      if (!d || !d.purchaseId || d.committing) return;
      d.committing = true;
      d.error = '';

      try {
        const extraMetadata = {};
        for (const pair of (d.header.extra_metadata_pairs || [])) {
          const k = String(pair?.key || '').trim();
          if (k) extraMetadata[k] = String(pair?.value || '').trim();
        }
        if (d.header.po_no) extraMetadata.po_no = d.header.po_no;
        if (d.header.so_no) extraMetadata.so_no = d.header.so_no;

        const payload = {
          extraction_id: d.extractionId || undefined,
          idempotency_key: `commit-${d.purchaseId}-${d.extractionId || Date.now()}`,
          supplier_id: d.header.supplier_id || null,
          invoice_no: d.header.invoice_no || '',
          purchase_date: d.header.purchase_date || toLocalDateKey(new Date()),
          sales_name: d.header.sales_name || '',
          due_date: d.header.due_date || null,
          extra_metadata: extraMetadata,
          affect_stock: Boolean(d.affectStock),
          update_hpp: Boolean(d.updateHppMaster),
          documents: (d.documents || []).map((doc) => ({
            index: doc.index,
            role: doc.role,
          })),
          items: (d.items || []).map((it) => ({
            raw_name: it.raw_name || '',
            product_id: it.product_id || null,
            unit_name: it.unit_name || 'PCS',
            qty: Number(it.qty || 0),
            unit_price: Number(it.unit_price || 0),
            line_discount: Math.abs(Number(it.line_discount || 0)),
            unit_cost: Number(it.effective_hpp || it.unit_price || 0),
            save_alias: Boolean(it.save_alias && it.product_id),
          })),
        };

        const res = await apiClient.commitPurchase(d.purchaseId, payload);
        if (res?.purchase) this._upsertPurchaseLocal(res.purchase);
        this.aiExtractionsByPurchaseId = {
          ...(this.aiExtractionsByPurchaseId || {}),
          [d.purchaseId]: {
            ...(this.aiExtractionsByPurchaseId?.[d.purchaseId] || {}),
            status: 'COMMITTED',
          },
        };
        const p = (this.purchases || []).find((row) => row && row.id === d.purchaseId);
        if (p) p.extraction_status = 'COMMITTED';
        this.pushToast('Draft nota AI berhasil diterapkan');
        this.closeAiReview();
      } catch (err) {
        d.error = err?.message || 'Gagal menerapkan draft nota AI.';
      } finally {
        d.committing = false;
      }
    },
  };
}
