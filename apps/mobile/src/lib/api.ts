export const DEFAULT_SAAS_API_URL = "http://127.0.0.1:8080";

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
  const res = await fetch(`${base}${path}`, { ...options, headers });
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
