import * as SQLite from "expo-sqlite";
import { WalEntry, WalStatus, WalStorage } from "./wal";

export class SQLiteWalStorage implements WalStorage {
  private dbPromise: Promise<SQLite.SQLiteDatabase>;

  constructor(dbName = "orderbeat_wal_v1.db") {
    this.dbPromise = this.init(dbName);
  }

  private async init(dbName: string): Promise<SQLite.SQLiteDatabase> {
    const db = await SQLite.openDatabaseAsync(dbName);
    await db.execAsync(`
      PRAGMA journal_mode = WAL;
      CREATE TABLE IF NOT EXISTS wal_outbox (
        app_sync_txn_id TEXT PRIMARY KEY,
        op_type TEXT NOT NULL,
        endpoint TEXT NOT NULL,
        summary TEXT NOT NULL,
        payload_json TEXT NOT NULL,
        status TEXT NOT NULL,
        created_at_ms INTEGER NOT NULL,
        expires_at_ms INTEGER NOT NULL,
        last_error TEXT
      );
    `);
    return db;
  }

  async list(): Promise<WalEntry[]> {
    const db = await this.dbPromise;
    const rows = await db.getAllAsync<{
      app_sync_txn_id: string;
      op_type: WalEntry["opType"];
      endpoint: string;
      summary: string;
      payload_json: string;
      status: WalStatus;
      created_at_ms: number;
      expires_at_ms: number;
      last_error: string | null;
    }>("SELECT * FROM wal_outbox ORDER BY created_at_ms DESC LIMIT 200");
    return rows.map((r) => ({
      appSyncTxnId: r.app_sync_txn_id,
      opType: r.op_type,
      endpoint: r.endpoint,
      summary: r.summary,
      payloadJson: r.payload_json,
      status: r.status,
      createdAtMs: r.created_at_ms,
      expiresAtMs: r.expires_at_ms,
      lastError: r.last_error ?? undefined,
    }));
  }

  async put(entry: WalEntry): Promise<void> {
    const db = await this.dbPromise;
    await db.runAsync(
      `INSERT OR REPLACE INTO wal_outbox
       (app_sync_txn_id, op_type, endpoint, summary, payload_json, status, created_at_ms, expires_at_ms, last_error)
       VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
      entry.appSyncTxnId,
      entry.opType,
      entry.endpoint,
      entry.summary,
      entry.payloadJson,
      entry.status,
      entry.createdAtMs,
      entry.expiresAtMs,
      entry.lastError ?? null
    );
  }

  async updateStatus(
    appSyncTxnId: string,
    status: WalStatus,
    lastError?: string
  ): Promise<void> {
    const db = await this.dbPromise;
    await db.runAsync(
      "UPDATE wal_outbox SET status = ?, last_error = ? WHERE app_sync_txn_id = ?",
      status,
      lastError ?? null,
      appSyncTxnId
    );
  }

  async pruneSynced(nowMs: number): Promise<number> {
    const db = await this.dbPromise;
    // Only synced history is cleaned up. Unsynced orders are never deleted.
    const res = await db.runAsync(
      "DELETE FROM wal_outbox WHERE status = 'SYNCED' AND expires_at_ms <= ?",
      nowMs
    );
    return res.changes ?? 0;
  }
}
