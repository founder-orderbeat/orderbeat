import type { OrderField } from "../components/OrderFields";
import type { RepPlan } from "./plan";
import * as SQLite from "expo-sqlite";

export interface CachedParty {
  id: string;
  party_code: string;
  name: string;
  city_name: string;
  area_name: string;
  state_code: string;
  credit_limit: number;
  open_due: number;
  geo_lat?: number | null;
  geo_lng?: number | null;
  geo_radius_m: number;
  tally_status?: "IN_TALLY" | "PENDING_TALLY" | "NEEDS_APPROVAL" | "FAILED" | "NEEDS_REVIEW";
  price_list?: string;
  shop_type?: string;
}

export interface CachedItem {
  id: string;
  sku: string;
  name: string;
  stock_group: string;
  gst_rate: number;
  box_qty: number;
  wholesale_rate: number;
  cost_rate?: number;
  // Units (servers from v1-units on); unitInfoOf() falls back when missing.
  base_unit?: string;
  rate_unit?: string;
  sale_unit?: string;
  units?: { name: string; factor: number }[];
}

export interface CachedSlab {
  sku: string;
  scheme_code: string;
  min_boxes: number;
  free_boxes: number;
}

export interface BootstrapBundle {
  company_state_code: string;
  geofence_radius_m: number;
  require_shop_closed_photo: boolean;
  parties: CachedParty[];
  items: CachedItem[];
  scheme_slabs: CachedSlab[];
  unit_aliases?: Record<string, string>;
  /** price list -> sku -> rate (per rate unit) and discount. */
  price_lists?: Record<string, Record<string, { rate: number; discount_pct: number }>>;
  plan?: RepPlan | null;
  /** The company's own order fields, and whether this person may make invoices. */
  order_fields?: OrderField[];
  can_bill?: boolean;
}

export class SQLiteMasterCache {
  private dbPromise: Promise<SQLite.SQLiteDatabase>;

  constructor(dbName = "orderbeat_wal_v1.db") {
    this.dbPromise = this.init(dbName);
  }

  private async init(dbName: string): Promise<SQLite.SQLiteDatabase> {
    const db = await SQLite.openDatabaseAsync(dbName);
    await db.execAsync(`
      PRAGMA journal_mode = WAL;
      CREATE TABLE IF NOT EXISTS master_cache (
        company_id TEXT PRIMARY KEY,
        payload_json TEXT NOT NULL,
        updated_at_ms INTEGER NOT NULL
      );
    `);
    return db;
  }

  async save(companyId: string, bundle: BootstrapBundle): Promise<void> {
    const db = await this.dbPromise;
    await db.runAsync(
      `INSERT OR REPLACE INTO master_cache (company_id, payload_json, updated_at_ms) VALUES (?, ?, ?)`,
      companyId,
      JSON.stringify(bundle),
      Date.now()
    );
  }

  async load(companyId: string): Promise<BootstrapBundle | null> {
    const db = await this.dbPromise;
    const row = await db.getFirstAsync<{ payload_json: string }>(
      `SELECT payload_json FROM master_cache WHERE company_id = ?`,
      companyId
    );
    if (!row?.payload_json) return null;
    try {
      return JSON.parse(row.payload_json) as BootstrapBundle;
    } catch {
      return null;
    }
  }
}
