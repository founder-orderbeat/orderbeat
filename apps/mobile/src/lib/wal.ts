export type WalStatus = "WAL_QUEUED" | "SYNCED" | "FAILED";

export interface WalEntry {
  appSyncTxnId: string;
  opType: "ORDER" | "VISIT" | "POD" | "VAN_EOD" | "EXPENSE" | "PARTY_KYC" | "RETURN" | "FEEDBACK";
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
  /** Deletes SYNCED entries older than their expiry. Unsynced work is never deleted. */
  pruneSynced(nowMs: number): Promise<number>;
}

/** How long synced entries stay visible as history, and when queued work is flagged as overdue. */
export const WAL_TTL_MS = 72 * 60 * 60 * 1000;

/** Supplies the current access token and can refresh it once after a 401. */
export interface TokenSource {
  getToken(): string;
  refresh(): Promise<string | null>;
}

export interface FlushResult {
  synced: number;
  failed: number;
  remaining: number;
  /** True when the session could not be refreshed; the user must sign in again. Nothing was lost. */
  authRequired: boolean;
}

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
  async pruneSynced(nowMs: number): Promise<number> {
    const before = this.rows.length;
    this.rows = this.rows.filter((r) => r.status !== "SYNCED" || r.expiresAtMs > nowMs);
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

  /** Items that need the user's attention: rejected by the server, or queued past 72 hours. */
  async needsAttention(nowMs = Date.now()): Promise<WalEntry[]> {
    const all = await this.storage.list();
    return all.filter((e) => e.status === "FAILED" || (e.status === "WAL_QUEUED" && e.expiresAtMs <= nowMs));
  }

  /** Puts a failed item back in the queue so the next flush retries it. */
  async retry(appSyncTxnId: string): Promise<void> {
    await this.storage.updateStatus(appSyncTxnId, "WAL_QUEUED");
  }

  async flush(
    apiBaseUrl: string,
    auth: string | TokenSource,
    fetchFn: typeof fetch = fetch,
    nowMs = Date.now()
  ): Promise<FlushResult> {
    const tokens: TokenSource =
      typeof auth === "string" ? { getToken: () => auth, refresh: async () => null } : auth;
    await this.storage.pruneSynced(nowMs);
    const all = await this.storage.list();
    const queued = all
      .filter((e) => e.status === "WAL_QUEUED")
      .sort((a, b) => a.createdAtMs - b.createdAtMs);

    let synced = 0;
    let failed = 0;
    let authRequired = false;
    const send = (item: WalEntry, token: string) =>
      fetchFn(`${apiBaseUrl}${item.endpoint}`, {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          Authorization: `Bearer ${token}`,
          "Idempotency-Key": item.appSyncTxnId,
        },
        body: item.payloadJson,
      });

    for (const item of queued) {
      try {
        let res = await send(item, tokens.getToken());
        if (res.status === 401) {
          // Access token expired while offline: refresh once and retry.
          const fresh = await tokens.refresh();
          if (!fresh) {
            authRequired = true;
            break; // keep everything queued until the user signs in again
          }
          res = await send(item, fresh);
          if (res.status === 401) {
            authRequired = true;
            break;
          }
        }
        if (res.ok || res.status === 409) {
          await this.storage.updateStatus(item.appSyncTxnId, "SYNCED");
          synced++;
        } else if (res.status === 403 || res.status === 408 || res.status === 429 || res.status >= 500) {
          // Temporary or permission problems: leave queued and try again later.
          continue;
        } else if (res.status >= 400) {
          // The server rejected this item (e.g. validation). Keep it, visibly, for retry.
          const txt = await res.text();
          await this.storage.updateStatus(item.appSyncTxnId, "FAILED", txt);
          failed++;
        }
      } catch {
        // Network still unavailable: stop and leave the rest queued.
        break;
      }
    }
    const remaining = await this.pendingCount();
    return { synced, failed, remaining, authRequired };
  }
}
