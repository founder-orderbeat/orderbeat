// Browser side of WebAuthn passkeys. The server sends challenge options with
// binary fields as base64url strings; the browser API needs ArrayBuffers, and the
// response must be sent back as base64url again.
import { apiFetch } from "./api";

const toBuf = (b64url: string): ArrayBuffer => {
  const b64 = b64url.replace(/-/g, "+").replace(/_/g, "/").padEnd(Math.ceil(b64url.length / 4) * 4, "=");
  const bin = atob(b64);
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out.buffer;
};

const toB64url = (buf: ArrayBuffer | null | undefined): string => {
  if (!buf) return "";
  const bytes = new Uint8Array(buf);
  let bin = "";
  for (let i = 0; i < bytes.length; i++) bin += String.fromCharCode(bytes[i]);
  return btoa(bin).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
};

export function passkeysSupported(): boolean {
  return typeof window !== "undefined" && !!window.PublicKeyCredential && !!navigator.credentials;
}

type Descriptor = { id: string; type: "public-key"; transports?: AuthenticatorTransport[] };

/* eslint-disable @typescript-eslint/no-explicit-any */
function creationOptions(pk: any): PublicKeyCredentialCreationOptions {
  return {
    ...pk,
    challenge: toBuf(pk.challenge),
    user: { ...pk.user, id: toBuf(pk.user.id) },
    excludeCredentials: (pk.excludeCredentials || []).map((c: Descriptor) => ({ ...c, id: toBuf(c.id) })),
  };
}

function requestOptions(pk: any): PublicKeyCredentialRequestOptions {
  return {
    ...pk,
    challenge: toBuf(pk.challenge),
    allowCredentials: (pk.allowCredentials || []).map((c: Descriptor) => ({ ...c, id: toBuf(c.id) })),
  };
}
/* eslint-enable @typescript-eslint/no-explicit-any */

/** Adds a passkey (Touch ID, Windows Hello, phone) to the signed-in account. */
export async function registerPasskey(token: string, label: string): Promise<void> {
  const begin = await apiFetch<{ session_id: string; options: { publicKey: unknown } }>(
    "/v1/auth/passkeys/register/begin",
    { method: "POST" },
    token
  );
  const cred = (await navigator.credentials.create({
    publicKey: creationOptions(begin.options.publicKey),
  })) as PublicKeyCredential | null;
  if (!cred) throw new Error("Passkey creation was cancelled.");
  const res = cred.response as AuthenticatorAttestationResponse;
  const body = {
    id: cred.id,
    rawId: toB64url(cred.rawId),
    type: cred.type,
    response: {
      attestationObject: toB64url(res.attestationObject),
      clientDataJSON: toB64url(res.clientDataJSON),
      transports: typeof res.getTransports === "function" ? res.getTransports() : [],
    },
  };
  await apiFetch(
    `/v1/auth/passkeys/register/finish?session_id=${encodeURIComponent(begin.session_id)}&label=${encodeURIComponent(label)}`,
    { method: "POST", body: JSON.stringify(body) },
    token
  );
}

export interface PasskeyLoginResult {
  access_token: string;
  refresh_token: string;
  session_id: string;
  device_id: string;
  company_id: string;
  user_id: string;
  full_name: string;
  role: string;
  can_manage_sync: boolean;
}

/** Signs in with a passkey saved on this device for the given workspace. */
export async function loginWithPasskey(workspaceCode: string): Promise<PasskeyLoginResult> {
  const begin = await apiFetch<{ session_id: string; options: { publicKey: unknown } }>(
    "/v1/auth/passkeys/login/begin",
    { method: "POST", body: JSON.stringify({ workspace_code: workspaceCode }) }
  );
  const cred = (await navigator.credentials.get({
    publicKey: requestOptions(begin.options.publicKey),
  })) as PublicKeyCredential | null;
  if (!cred) throw new Error("Passkey sign-in was cancelled.");
  const res = cred.response as AuthenticatorAssertionResponse;
  const body = {
    id: cred.id,
    rawId: toB64url(cred.rawId),
    type: cred.type,
    response: {
      authenticatorData: toB64url(res.authenticatorData),
      clientDataJSON: toB64url(res.clientDataJSON),
      signature: toB64url(res.signature),
      userHandle: toB64url(res.userHandle),
    },
  };
  const q = new URLSearchParams({
    workspace_code: workspaceCode,
    session_id: begin.session_id,
    device_fingerprint: "web-passkey",
    device_label: "Web Console (passkey)",
  });
  return apiFetch<PasskeyLoginResult>(`/v1/auth/passkeys/login/finish?${q}`, {
    method: "POST",
    body: JSON.stringify(body),
  });
}
