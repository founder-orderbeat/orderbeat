"use client";

import { useCallback, useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { KeyRound, Trash2 } from "lucide-react";
import { AppShell } from "@/components/AppShell";
import { LoadErrorBanner } from "@/components/LoadErrorBanner";
import { useAuth } from "@/lib/auth-context";
import { apiFetch } from "@/lib/api";
import { passkeysSupported, registerPasskey } from "@/lib/passkeys";

interface Passkey {
  id: string;
  label: string;
  created_at: string;
  last_used_at: string;
}

const fmtDate = (s: string) =>
  s ? new Date(s).toLocaleDateString("en-IN", { day: "numeric", month: "short", year: "numeric" }) : "Never";

export default function AccountPage() {
  const router = useRouter();
  const { session, loading } = useAuth();
  const [items, setItems] = useState<Passkey[]>([]);
  const [label, setLabel] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [supported, setSupported] = useState(false);

  const load = useCallback(async () => {
    if (!session) return;
    try {
      const res = await apiFetch<{ items: Passkey[] }>("/v1/auth/passkeys", {}, session.access_token);
      setItems(res.items || []);
      setError("");
    } catch (e) {
      setError(e instanceof Error ? e.message : "Could not load passkeys.");
    }
  }, [session]);

  useEffect(() => {
    setSupported(passkeysSupported());
    if (!loading && !session) router.replace("/");
    else void load();
  }, [loading, session, router, load]);

  async function add() {
    if (!session) return;
    setBusy(true);
    setNotice("");
    try {
      await registerPasskey(session.access_token, label.trim() || "This device");
      setLabel("");
      setNotice("Passkey added. Next time, choose “Sign in with a passkey”.");
      await load();
    } catch (e) {
      setNotice(
        e instanceof DOMException && e.name === "NotAllowedError"
          ? "Passkey setup was cancelled."
          : e instanceof Error
          ? e.message
          : "Could not add passkey."
      );
    } finally {
      setBusy(false);
    }
  }

  async function remove(p: Passkey) {
    if (!session) return;
    if (!window.confirm(`Remove the passkey “${p.label}”? You can still sign in with a one-time code.`)) return;
    await apiFetch(`/v1/auth/passkeys/${p.id}`, { method: "DELETE" }, session.access_token);
    await load();
  }

  return (
    <AppShell title="Your account" subtitle={session ? `${session.full_name} · ${session.workspace_code}` : undefined}>
      <LoadErrorBanner message={error} onRetry={() => void load()} />
      <section className="max-w-2xl rounded-2xl border border-slate-200 bg-white p-6">
        <h2 className="flex items-center gap-2 text-base font-bold text-brand-navy">
          <KeyRound className="h-4 w-4" aria-hidden /> Passkeys
        </h2>
        <p className="mt-1 text-sm text-slate-600">
          Sign in with Touch ID, Face ID, Windows Hello or your phone instead of waiting for a one-time code.
        </p>

        {supported ? (
          <div className="mt-4 flex gap-2">
            <label className="sr-only" htmlFor="pk-label">Passkey name</label>
            <input
              id="pk-label"
              value={label}
              onChange={(e) => setLabel(e.target.value)}
              placeholder="Name, e.g. Office laptop"
              className="flex-1 rounded-lg border border-slate-300 px-3 py-2 text-sm"
            />
            <button
              onClick={() => void add()}
              disabled={busy}
              className="rounded-lg bg-brand-navy px-4 py-2 text-sm font-semibold text-white disabled:opacity-50"
            >
              {busy ? "Waiting for device…" : "Add a passkey"}
            </button>
          </div>
        ) : (
          <p className="mt-4 rounded-lg bg-slate-50 p-3 text-sm text-slate-600">This browser does not support passkeys.</p>
        )}
        {notice && <p className="mt-3 text-sm text-slate-700">{notice}</p>}

        <ul className="mt-5 divide-y divide-slate-100 border-t border-slate-100">
          {items.length === 0 && <li className="py-3 text-sm text-slate-500">No passkeys yet.</li>}
          {items.map((p) => (
            <li key={p.id} className="flex items-center justify-between py-3 text-sm">
              <div>
                <div className="font-semibold text-slate-800">{p.label}</div>
                <div className="text-xs text-slate-500">
                  Added {fmtDate(p.created_at)} · Last used {fmtDate(p.last_used_at)}
                </div>
              </div>
              <button
                onClick={() => void remove(p)}
                aria-label={`Remove passkey ${p.label}`}
                className="rounded-lg p-2 text-slate-500 hover:bg-rose-50 hover:text-rose-700"
              >
                <Trash2 className="h-4 w-4" aria-hidden />
              </button>
            </li>
          ))}
        </ul>
      </section>
    </AppShell>
  );
}
