import type { Einvoice } from "@/lib/einvoice";
export const API_BASE_URL =
  process.env.NEXT_PUBLIC_API_URL ||
  (process.env.NODE_ENV === "production" ? "https://api.orderbeat.in" : "http://127.0.0.1:8080");

export interface SessionInfo {
  access_token: string;
  refresh_token: string;
  session_id: string;
  device_id: string;
  company_id: string;
  user_id: string;
  full_name: string;
  role: string;
  can_manage_sync: boolean;
  workspace_code: string;
  legal_name: string;
}

export interface Party {
  id: string;
  party_code: string;
  name: string;
  city_name: string;
  area_name: string;
  credit_limit: number;
  open_due: number;
  days_since_order: number;
  geo_lat?: number | null;
  geo_lng?: number | null;
  geo_radius_m: number;
  phone?: string;
  gstin?: string;
  state_code?: string;
  price_list?: string;
  shop_type?: string;
  owner_group?: string;
  credit_hold?: boolean;
  credit_hold_note?: string;
  address_line1?: string;
  address_line2?: string;
  pincode?: string;
  contact_person?: string;
  alt_phone?: string;
  email?: string;
  pan?: string;
  gst_registration_type?: "REGULAR" | "COMPOSITION" | "UNREGISTERED" | "";
  credit_days?: number;
  tally_status?: TallyStatus;
  tally_error?: string;
  /** The company's own Tally fields that are switched on. */
  extra_fields?: ExtraField[];
}

/** One of the company's own fields on a customer or item. */
export interface ExtraField {
  id: string;
  label: string;
  value: string;
  kind: "TEXT" | "NUMBER" | "DATE" | "YESNO" | "LIST";
  options: string[];
  required: boolean;
}

/** Where a customer or item stands with Tally. */
export type TallyStatus = "IN_TALLY" | "PENDING_TALLY" | "NEEDS_APPROVAL" | "FAILED" | "NEEDS_REVIEW";

export interface StockItem {
  id: string;
  sku: string;
  name: string;
  stock_group: string;
  gst_rate: number;
  box_qty: number;
  wholesale_rate: number;
  base_unit?: string;
  rate_unit?: string;
  sale_unit?: string;
  units?: { name: string; factor: number }[];
  hsn_code?: string;
  mrp?: number | null;
  /** Sent only to the office. */
  cost_rate?: number | null;
  barcode?: string;
  brand?: string;
  reorder_level?: number | null;
  /** Stock still to sell, in base units; null when Tally has not said. */
  available?: number | null;
  available_text?: string;
  tally_status?: TallyStatus;
  tally_error?: string;
  /** The company's own Tally fields that are switched on. */
  extra_fields?: ExtraField[];
}

export interface StockBatch {
  id: string;
  item_id: string;
  sku: string;
  item_name: string;
  godown_name: string;
  batch_code: string;
  expiry_date: string;
  available_boxes: number;
  reserved_boxes: number;
  /** Set when the stock is read from Tally. */
  qty_text?: string;
  expired?: boolean;
  expires_soon?: boolean;
}

/** A quantity, in base units, from one batch in one godown. */
export interface LineBatch {
  godown: string;
  batch: string;
  expiry_date: string;
  qty: number;
  expired?: boolean;
}

export interface Voucher {
  id: string;
  app_sync_txn_id: string;
  voucher_type: string;
  voucher_number: string;
  voucher_date: string;
  party_name: string;
  workflow_state: string;
  sync_status: string;
  origin_mode: string;
  net_amount: number;
  /** Orders: "" (not billed here), PART, BILLED or CLOSED. */
  billing?: string;
  /** Invoices: the order they bill. Credit notes: the invoice they take back. */
  order_number?: string;
  /** An invoice or credit note made in OrderBeat. */
  made_here?: boolean;
}

export interface VoucherDetail extends Voucher {
  /** The number Tally saved it under, when it gave its own. */
  tally_number?: string;
  /** The company's own order fields. */
  fields?: { label: string; value: string; on_print: boolean }[];
  cancelled_reason?: string;
  /** The order may already be billed in Tally: ask before billing it here. */
  check_tally_billing?: boolean;
  company_legal_name?: string;
  company_gstin?: string;
  company_address?: string;
  company_state_code?: string;
  company_logo_url?: string;
  company_brand_color?: string;
  company_brand_tagline?: string;
  party_id: string;
  party_code?: string;
  party_gstin?: string;
  party_city?: string;
  party_area?: string;
  party_phone?: string;
  party_address_line1?: string;
  party_address_line2?: string;
  party_pincode?: string;
  party_state_code?: string;
  party_pan?: string;
  delivery_date?: string;
  delivery_note?: string;
  customer_po?: string;
  instrument_no?: string;
  instrument_date?: string;
  bank_name?: string;
  payment_ref?: string;
  gross_amount: number;
  tax_amount: number;
  source_prompt: string;
  irn_status: string;
  irn_hash: string;
  einvoice?: Einvoice | null;
  rule_reason_codes: string[];
  lines: {
    line_no: number;
    sku: string;
    item_name: string;
    hsn_code?: string;
    boxes: number;
    loose_pcs: number;
    free_boxes: number;
    unit_rate: number;
    gst_rate: number;
    cgst_amount: number;
    sgst_amount: number;
    igst_amount: number;
    scheme_hint: string;
    line_total: number;
    /** In base units. */
    qty: number;
    billed_qty: number;
    base_unit: string;
    rate_unit: string;
    qty_text: string;
    free_text: string;
    batches?: LineBatch[];
    batch_text?: string;
    /** The line's own fields. */
    fields?: { label: string; value: string; on_print: boolean }[];
  }[];
  allocations: {
    agst_ref_number: string;
    allocated_amount: number;
    payment_mode: string;
  }[];
}

export interface SyncConflict {
  id: string;
  app_sync_txn_id: string;
  tally_remote_id: string;
  reason_summary: string;
  app_snapshot: Record<string, unknown>;
  tally_snapshot: Record<string, unknown>;
  resolution_status: string;
  kind: "CUSTOMER" | "ITEM" | "VOUCHER";
  record_id: string;
  record: string;
  field: string;
  app_value: string;
  tally_value: string;
  at: string;
  /** OrderBeat kept its own value without asking; Tally's can still be chosen. */
  auto: boolean;
}

export interface SyncDLQItem {
  id: string;
  app_sync_txn_id: string;
  error_code: string;
  error_detail: string;
  suggested_alias: string;
  retry_count: number;
  status: string;
}

export interface Watermark {
  stream_name: string;
  last_alter_id: number;
  filter_hash: string;
  updated_at: string;
}

export interface RouteAnalyticsRow {
  area_name: string;
  city_name: string;
  committed_sales: number;
  collections: number;
  open_due: number;
  order_count: number;
}

export interface TimeseriesRow {
  date: string;
  sales: number;
  collections: number;
}

export class ApiError extends Error {
  status: number;
  payload: unknown;
  constructor(status: number, message: string, payload?: unknown) {
    super(message);
    this.status = status;
    this.payload = payload;
  }
}

let unauthorizedRefresher: (() => Promise<string | null>) | null = null;
let inFlightRefresh: Promise<string | null> | null = null;

export function registerUnauthorizedRefresher(
  fn: (() => Promise<string | null>) | null
) {
  unauthorizedRefresher = fn;
}

export const NETWORK_ERROR_MESSAGE =
  "Can't reach OrderBeat right now. Check your connection and try again.";

// Identical writes still waiting for a response share one request, so a
// double-click on "Save", "Approve" or "Pay" can never submit twice.
const inFlightWrites = new Map<string, Promise<unknown>>();

export function apiFetch<T>(
  path: string,
  options: RequestInit = {},
  token?: string
): Promise<T> {
  const method = (options.method || "GET").toUpperCase();
  if (method === "GET" || method === "HEAD") {
    return apiFetchOnce<T>(path, options, token);
  }
  const key = `${method} ${path} ${typeof options.body === "string" ? options.body : ""}`;
  const pending = inFlightWrites.get(key);
  if (pending) return pending as Promise<T>;
  const p = apiFetchOnce<T>(path, options, token).finally(() => inFlightWrites.delete(key));
  inFlightWrites.set(key, p);
  return p;
}

async function send(path: string, options: RequestInit, headers: Headers): Promise<Response> {
  try {
    return await fetch(`${API_BASE_URL}${path}`, { ...options, headers, cache: "no-store" });
  } catch {
    // fetch only throws when the request never got a response (offline, DNS, server down).
    throw new ApiError(0, NETWORK_ERROR_MESSAGE);
  }
}

async function apiFetchOnce<T>(
  path: string,
  options: RequestInit = {},
  token?: string
): Promise<T> {
  const headers = new Headers(options.headers);
  if (!headers.has("Content-Type") && options.body) {
    headers.set("Content-Type", "application/json");
  }
  if (token) {
    headers.set("Authorization", `Bearer ${token}`);
  }
  let res = await send(path, options, headers);
  if (
    res.status === 401 &&
    token &&
    unauthorizedRefresher &&
    !path.startsWith("/v1/auth/")
  ) {
    if (!inFlightRefresh) {
      inFlightRefresh = unauthorizedRefresher().finally(() => {
        inFlightRefresh = null;
      });
    }
    const nextToken = await inFlightRefresh;
    if (nextToken) {
      headers.set("Authorization", `Bearer ${nextToken}`);
      res = await send(path, options, headers);
    }
  }
  const text = await res.text();
  let data: unknown = {};
  try {
    data = text ? JSON.parse(text) : {};
  } catch {
    data = { raw: text };
  }
  if (!res.ok) {
    const errObj = data as { error?: string; message?: string };
    throw new ApiError(
      res.status,
      errObj.message || errObj.error || `HTTP ${res.status}`,
      data
    );
  }
  return data as T;
}

/** To the paisa, for printed documents. */
export function fmtExact(n: number): string {
  return "₹" + (n || 0).toLocaleString("en-IN", { minimumFractionDigits: 2, maximumFractionDigits: 2 });
}

export function fmtINR(n: number): string {
  return "₹" + Math.round(n || 0).toLocaleString("en-IN");
}
