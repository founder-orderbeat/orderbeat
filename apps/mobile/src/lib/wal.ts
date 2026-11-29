export type WalStatus = "WAL_QUEUED" | "SYNCED" | "FAILED";

export interface WalEntry {
  appSyncTxnId: string;
  opType: "ORDER" | "VISIT" | "POD" | "VAN_EOD" | "EXPENSE" | "PARTY_KYC";
  endpoint: string;
  summary: string;
  payloadJson: string;
  status: WalStatus;
  createdAtMs: number;
  expiresAtMs: number;
  lastError?: string;
}

export interface WalStorage {
  list(): Promise<WalEntry[]>;
  put(entry: WalEntry): Promise<void>;
  updateStatus(appSyncTxnId: string, status: WalStatus, lastError?: string): Promise<void>;
  pruneExpired(nowMs: number): Promise<number>;
}

const WAL_TTL_MS = 72 * 60 * 60 * 1000;

export class MemoryWalStorage implements WalStorage {
  private rows: WalEntry[] = [];
  async list(): Promise<WalEntry[]> {
    return [...this.rows].sort((a, b) => b.createdAtMs - a.createdAtMs);
  }
  async put(entry: WalEntry): Promise<void> {
    this.rows.unshift(entry);
  }
  async updateStatus(id: string, status: WalStatus, lastError?: string): Promise<void> {
    this.rows = this.rows.map((r) =>
      r.appSyncTxnId === id ? { ...r, status, lastError } : r
    );
  }
  async pruneExpired(nowMs: number): Promise<number> {
    const before = this.rows.length;
    this.rows = this.rows.filter((r) => r.status === "SYNCED" || r.expiresAtMs > nowMs);
    return before - this.rows.length;
  }
}

export function generateTxnId(prefix = "mob"): string {
  const rand = Math.random().toString(16).slice(2, 10);
  return `${prefix}-${Date.now().toString(36)}-${rand}`;
}

export class WalQueue {
  constructor(private storage: WalStorage) {}

  async enqueue(params: {
    opType: WalEntry["opType"];
    endpoint: string;
    summary: string;
    payload: Record<string, unknown>;
    appSyncTxnId?: string;
    nowMs?: number;
  }): Promise<WalEntry> {
    const now = params.nowMs ?? Date.now();
    const txnId = params.appSyncTxnId || generateTxnId(params.opType.toLowerCase());
    const entry: WalEntry = {
      appSyncTxnId: txnId,
      opType: params.opType,
      endpoint: params.endpoint,
      summary: params.summary,
      payloadJson: JSON.stringify({ ...params.payload, app_sync_txn_id: txnId }),
      status: "WAL_QUEUED",
      createdAtMs: now,
      expiresAtMs: now + WAL_TTL_MS,
    };
    await this.storage.put(entry);
    return entry;
  }

  async list(): Promise<WalEntry[]> {
    return this.storage.list();
  }

  async pendingCount(): Promise<number> {
    const all = await this.storage.list();
    return all.filter((e) => e.status === "WAL_QUEUED").length;
  }

  async flush(
    apiBaseUrl: string,
    token: string,
    fetchFn: typeof fetch = fetch,
    nowMs = Date.now()
  ): Promise<{ synced: number; failed: number; remaining: number }> {
    await this.storage.pruneExpired(nowMs);
    const all = await this.storage.list();
    const queued = all
      .filter((e) => e.status === "WAL_QUEUED")
      .sort((a, b) => a.createdAtMs - b.createdAtMs);

    let synced = 0;
    let failed = 0;
    for (const item of queued) {
      try {
        const res = await fetchFn(`${apiBaseUrl}${item.endpoint}`, {
          method: "POST",
          headers: {
            "Content-Type": "application/json",
            Authorization: `Bearer ${token}`,
            "Idempotency-Key": item.appSyncTxnId,
          },
          body: item.payloadJson,
        });
        if (res.ok || res.status === 409) {
          await this.storage.updateStatus(item.appSyncTxnId, "SYNCED");
          synced++;
        } else if (res.status >= 400 && res.status < 500) {
          const txt = await res.text();
          await this.storage.updateStatus(item.appSyncTxnId, "FAILED", txt);
          failed++;
        }
      } catch {
        // Network still unavailable — leave item queued in WAL
      }
    }
    const remaining = await this.pendingCount();
    return { synced, failed, remaining };
  }
}
