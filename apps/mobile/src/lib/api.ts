const IS_DEV = typeof __DEV__ !== "undefined" && __DEV__;

/** Released apps use the live server; development builds use this computer's. */
export const DEFAULT_SAAS_API_URL =
  process.env.EXPO_PUBLIC_API_URL || (IS_DEV ? "http://127.0.0.1:8080" : "https://api.orderbeat.in");

export interface MobileSession {
  serverUrl: string;
  accessToken: string;
  refreshToken: string;
  sessionId: string;
  companyId: string;
  workspaceCode: string;
  legalName: string;
  retailerPortalEnabled: boolean;
  userId: string;
  fullName: string;
  role: "FIELD_REP" | "DELIVERY_EXEC" | "SALES_MGR" | "ADMIN" | "ACCOUNTANT" | "WAREHOUSE";
}

// A single refresher shared by every request. App.tsx registers it after login;
// it swaps the refresh token for a new access token and returns it (or null when
// the session can no longer be refreshed and the user must sign in again).
type AuthRefresher = () => Promise<string | null>;
let authRefresher: AuthRefresher | null = null;
let refreshInFlight: Promise<string | null> | null = null;

export function setAuthRefresher(fn: AuthRefresher | null): void {
  authRefresher = fn;
}

/** Refresh once even when several requests hit 401 at the same moment. */
export function refreshAccessToken(): Promise<string | null> {
  if (!authRefresher) return Promise.resolve(null);
  if (!refreshInFlight) {
    refreshInFlight = authRefresher().finally(() => {
      refreshInFlight = null;
    });
  }
  return refreshInFlight;
}

export async function mobileFetch<T>(
  serverUrl: string,
  path: string,
  options: RequestInit = {},
  token?: string
): Promise<T> {
  const headers: Record<string, string> = {
    ...(options.headers as Record<string, string> | undefined),
  };
  if (options.body && !headers["Content-Type"]) {
    headers["Content-Type"] = "application/json";
  }
  if (token) {
    headers["Authorization"] = `Bearer ${token}`;
  }
  const base = serverUrl.replace(/\/+$/, "");
  let res = await fetch(`${base}${path}`, { ...options, headers });
  if (res.status === 401 && token) {
    const fresh = await refreshAccessToken();
    if (fresh) {
      headers["Authorization"] = `Bearer ${fresh}`;
      res = await fetch(`${base}${path}`, { ...options, headers });
    }
  }
  const txt = await res.text();
  let data: Record<string, unknown> = {};
  try {
    data = txt ? (JSON.parse(txt) as Record<string, unknown>) : {};
  } catch {
    data = { raw: txt };
  }
  if (!res.ok) {
    const err = new Error(
      (data.message as string) || (data.error as string) || `HTTP ${res.status}`
    ) as Error & { status?: number };
    err.status = res.status;
    throw err;
  }
  return data as T;
}

export async function uploadPhotoBinary(
  serverUrl: string,
  token: string,
  localUri: string
): Promise<string> {
  const base = serverUrl.replace(/\/+$/, "");
  const imgResp = await fetch(localUri);
  const blob = await imgResp.blob();
  const up = await fetch(`${base}/v1/media/upload`, {
    method: "POST",
    headers: {
      Authorization: `Bearer ${token}`,
      "Content-Type": blob.type || "image/jpeg",
    },
    body: blob,
  });
  if (!up.ok) {
    throw new Error(`Media upload failed (${up.status})`);
  }
  const data = (await up.json()) as { object_key: string };
  return data.object_key;
}

export function fmtINR(n: number): string {
  return "₹" + Math.round(n || 0).toLocaleString("en-IN");
}
