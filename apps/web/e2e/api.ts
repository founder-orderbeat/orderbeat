// Small API client for test set-up. Same calls the API tests make.
export const API = (process.env.E2E_API_URL || "http://127.0.0.1:18080").replace(/\/$/, "");
export const OTP = process.env.E2E_OTP || "849201";

export async function call<T = any>(method: string, path: string, token?: string, body?: unknown): Promise<{ status: number; data: T }> {
  const res = await fetch(API + path, {
    method,
    headers: { "Content-Type": "application/json", ...(token ? { Authorization: "Bearer " + token } : {}) },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const text = await res.text();
  let data: any = text;
  try {
    data = JSON.parse(text);
  } catch {
    /* not JSON */
  }
  return { status: res.status, data };
}

export async function signIn(workspace: string, phone: string) {
  await call("POST", "/v1/auth/otp/request", undefined, { phone_e164: phone });
  const r = await call("POST", "/v1/auth/otp/verify", undefined, {
    workspace_code: workspace, phone_e164: phone, otp_code: OTP,
    device_fingerprint: "pw-" + workspace + phone, device_label: "Playwright",
  });
  if (r.status !== 200) throw new Error(`sign in ${workspace} ${phone}: ${r.status} ${JSON.stringify(r.data)}`);
  return r.data as { access_token: string; refresh_token: string; user_id: string; company_id: string; full_name: string; role: string; can_manage_sync: boolean; session_id: string; device_id: string };
}
