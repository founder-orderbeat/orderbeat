"use client";

import { useCallback, useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { AppShell } from "@/components/AppShell";
import { LoadErrorBanner } from "@/components/LoadErrorBanner";
import { useAuth } from "@/lib/auth-context";
import { apiFetch, fmtINR, SyncConflict } from "@/lib/api";

type Keep = "KEPT_APP" | "KEPT_TALLY";

const KIND: Record<string, string> = { CUSTOMER: "Customer", ITEM: "Item", VOUCHER: "Order or invoice" };

const shown = (c: SyncConflict, v: string) => (v === "" ? "(blank)" : c.kind === "VOUCHER" ? fmtINR(Number(v)) : v);

/** Things changed both in OrderBeat and in Tally: which value to keep. */
export default function ConflictsPage() {
  const router = useRouter();
  const { session, loading } = useAuth();
  const token = session?.access_token;
  const [items, setItems] = useState<SyncConflict[] | null>(null);
  const [loadError, setLoadError] = useState("");
  const [message, setMessage] = useState<{ text: string; bad?: boolean } | null>(null);
  const [busy, setBusy] = useState(false);

  const load = useCallback(async () => {
    if (!token) return;
    try {
      setItems((await apiFetch<{ items: SyncConflict[] }>("/v1/sync/conflicts", {}, token)).items || []);
      setLoadError("");
    } catch (e) {
      setLoadError(e instanceof Error ? e.message : "Could not load the conflicting edits.");
    }
  }, [token]);

  useEffect(() => {
    if (loading) return;
    if (!session) router.replace("/");
    else void load();
  }, [loading, session, router, load]);

  const settle = async (list: SyncConflict[], resolution: Keep) => {
    const whose = resolution === "KEPT_APP" ? "OrderBeat" : "Tally";
    if (list.length > 1 && !confirm(`Keep ${whose}'s value for all ${list.length}?`)) return;
    setBusy(true);
    setMessage(null);
    try {
      await apiFetch("/v1/sync/conflicts/resolve", { method: "POST", body: JSON.stringify({ ids: list.map((c) => c.id), resolution }) }, token);
      setMessage({ text: list.length > 1 ? `Settled ${list.length}. ${whose}'s values are kept.` : `${list[0].record}: ${whose}'s ${list[0].field.toLowerCase()} is kept.` });
      await load();
    } catch (e) {
      setMessage({ text: e instanceof Error ? e.message : "Could not settle it", bad: true });
    } finally {
      setBusy(false);
    }
  };

  const open = (items || []).filter((c) => c.resolution_status === "OPEN");
  const auto = (items || []).filter((c) => c.auto);
  const past = (items || []).filter((c) => c.resolution_status !== "OPEN" && !c.auto);

  // One card per customer, item or document.
  const records = new Map<string, SyncConflict[]>();
  for (const c of open) records.set(c.record_id || c.id, [...(records.get(c.record_id || c.id) || []), c]);

  return (
    <AppShell title="Conflicting edits" subtitle="Changed in both OrderBeat and Tally. Choose which to keep">
      <LoadErrorBanner message={loadError} onRetry={() => void load()} />
      <div aria-live="polite">
        {message && (
          <p className={`mb-4 rounded-xl border px-4 py-2.5 text-sm ${message.bad ? "border-rose-300 bg-rose-50 text-rose-800" : "border-emerald-300 bg-emerald-50 text-emerald-900"}`}>{message.text}</p>
        )}
      </div>
      {items && (
        <div className="max-w-4xl space-y-6">
          <section aria-labelledby="open-h" className="space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h2 id="open-h" className="text-base font-semibold text-slate-900">To settle ({open.length})</h2>
              {open.length > 1 && (
                <div className="flex gap-2">
                  <button disabled={busy} onClick={() => void settle(open, "KEPT_APP")} className="btn-secondary h-9 rounded-lg px-3 text-xs">Keep OrderBeat&apos;s for all</button>
                  <button disabled={busy} onClick={() => void settle(open, "KEPT_TALLY")} className="btn-secondary h-9 rounded-lg px-3 text-xs">Keep Tally&apos;s for all</button>
                </div>
              )}
            </div>
            {open.length === 0 && <p className="rounded-xl border border-slate-200 bg-white p-4 text-sm text-slate-600">Nothing to settle.</p>}
            {[...records.values()].map((list) => (
              <article key={list[0].id} className="rounded-2xl border border-slate-200 bg-white p-4">
                <h3 className="text-sm font-semibold text-slate-900">
                  {list[0].record || list[0].app_sync_txn_id} <span className="font-normal text-slate-500">· {KIND[list[0].kind]}</span>
                </h3>
                {list[0].kind !== "VOUCHER" && <p className="text-xs text-slate-500">Its orders wait until this is settled.</p>}
                {list.map((c) => (
                  <div key={c.id} className="mt-3">
                    <p className="mb-1.5 text-[13px] font-medium text-slate-700">{c.field}</p>
                    <div className="grid gap-2 sm:grid-cols-2">
                      {([["KEPT_APP", "OrderBeat", c.app_value], ["KEPT_TALLY", "Tally", c.tally_value]] as [Keep, string, string][]).map(([key, where, value]) => (
                        <div key={key} className="flex items-center justify-between gap-3 rounded-xl border border-slate-200 p-3">
                          <div className="min-w-0">
                            <div className="text-xs text-slate-500">In {where}</div>
                            <div className="text-sm font-semibold break-words text-slate-900">{shown(c, value)}</div>
                          </div>
                          <button disabled={busy} onClick={() => void settle([c], key)} className="btn-secondary h-9 shrink-0 rounded-lg px-3 text-xs" aria-label={`Keep ${where}'s ${c.field} for ${c.record}`}>Keep this</button>
                        </div>
                      ))}
                    </div>
                  </div>
                ))}
              </article>
            ))}
          </section>

          {auto.length > 0 && (
            <section aria-labelledby="auto-h" className="space-y-2">
              <h2 id="auto-h" className="text-base font-semibold text-slate-900">Settled by OrderBeat ({auto.length})</h2>
              <p className="text-sm text-slate-600">These are small, so OrderBeat kept its own value and sent it to Tally. You can use Tally&apos;s instead.</p>
              <ul className="divide-y divide-slate-100 rounded-2xl border border-slate-200 bg-white">
                {auto.map((c) => (
                  <li key={c.id} className="flex flex-wrap items-center justify-between gap-3 p-3 text-sm">
                    <div className="min-w-0">
                      <span className="font-semibold text-slate-900">{c.record}</span> · {c.field}
                      <div className="text-xs text-slate-600">Kept “{shown(c, c.app_value)}”. Tally had “{shown(c, c.tally_value)}”.</div>
                    </div>
                    <div className="flex gap-2">
                      <button disabled={busy} onClick={() => void settle([c], "KEPT_TALLY")} className="btn-secondary h-9 rounded-lg px-3 text-xs" aria-label={`Use Tally's ${c.field} for ${c.record}`}>Use Tally&apos;s</button>
                      <button disabled={busy} onClick={() => void settle([c], "KEPT_APP")} className="h-9 rounded-lg px-3 text-xs text-slate-600 hover:bg-slate-100" aria-label={`Keep OrderBeat's ${c.field} for ${c.record}`}>That&apos;s fine</button>
                    </div>
                  </li>
                ))}
              </ul>
            </section>
          )}

          {past.length > 0 && (
            <details className="rounded-2xl border border-slate-200 bg-white p-4 text-sm">
              <summary className="cursor-pointer font-semibold text-slate-900">Settled before ({past.length})</summary>
              <ul className="mt-2 divide-y divide-slate-100">
                {past.map((c) => (
                  <li key={c.id} className="py-2 text-slate-700">
                    <span className="font-medium">{c.record || c.app_sync_txn_id}</span> · {c.field}: kept {c.resolution_status === "KEPT_APP" ? "OrderBeat" : "Tally"}&apos;s “{shown(c, c.resolution_status === "KEPT_APP" ? c.app_value : c.tally_value)}”
                  </li>
                ))}
              </ul>
            </details>
          )}
        </div>
      )}
    </AppShell>
  );
}
