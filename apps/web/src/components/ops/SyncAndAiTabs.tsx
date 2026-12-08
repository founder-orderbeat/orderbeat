"use client";

import { useState } from "react";
import { RefreshCw, Sparkles, AlertTriangle, Check, ShieldAlert, PlayCircle } from "lucide-react";
import { apiFetch, fmtINR, SyncConflict, SyncDLQItem, Watermark } from "@/lib/api";

export interface SyncHaltState {
  sync_halted: boolean;
  halt_code?: string;
  halt_reason?: string;
  halt_source?: string;
  sync_halted_at?: string;
  open_conflicts_count?: number;
  failed_dlq_count?: number;
}

const CONFLICT_LABELS: Record<string, string> = {
  OPEN: "Needs a decision",
  KEPT_APP: "Resolved · kept app version",
  KEPT_TALLY: "Resolved · kept Tally version",
};
const DLQ_LABELS: Record<string, string> = {
  FAILED_DLQ: "Failed",
  RETRY_QUEUED: "Retry queued",
  RESOLVED: "Resolved",
};

export function SyncCenterTab({
  token,
  conflicts,
  dlq,
  watermarks,
  haltState,
  onRefresh,
  onToast,
}: {
  token: string;
  conflicts: SyncConflict[];
  dlq: SyncDLQItem[];
  watermarks: Watermark[];
  haltState?: SyncHaltState;
  onRefresh: () => void;
  onToast: (m: string) => void;
}) {
  // Resolved conflicts (KEPT_APP / KEPT_TALLY) are history, not work to do.
  const openConflicts = conflicts.filter((c) => c.resolution_status === "OPEN");
  const resolvedConflicts = conflicts.filter((c) => c.resolution_status !== "OPEN");
  // FAILED_DLQ and RETRY_QUEUED both still need to reach Tally; only RESOLVED is done.
  const unresolvedDlq = dlq.filter((d) => d.status !== "RESOLVED");
  async function resolve(id: string, resolution: "KEPT_APP" | "KEPT_TALLY") {
    try {
      await apiFetch(
        `/v1/sync/conflicts/${id}/resolve`,
        { method: "POST", body: JSON.stringify({ resolution }) },
        token
      );
      onToast(`Resolved conflict (${resolution}).`);
      onRefresh();
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Resolution failed");
    }
  }

  async function retryDlq(id: string) {
    try {
      await apiFetch(`/v1/sync/dlq/${id}/retry`, { method: "POST" }, token);
      onToast("Re-queued DLQ item to outbox.");
      onRefresh();
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Retry failed");
    }
  }

  async function runSyncDoctor() {
    try {
      const res = await apiFetch<{ proposals: unknown[] }>(
        "/v1/ai/sync-triage",
        { method: "POST" },
        token
      );
      onToast(`Sync fix suggestions: ${res.proposals?.length || 0} alias proposal(s).`);
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Sync triage failed");
    }
  }

  async function resumeSync() {
    try {
      await apiFetch("/v1/sync/resume", { method: "POST" }, token);
      onToast("Sync circuit-breaker reset. Bidirectional sync resumed.");
      onRefresh();
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Resolve open conflicts & DLQ items before resuming sync.");
    }
  }

  return (
    <div className="space-y-4">
      {haltState?.sync_halted && (
        <div className="rounded-xl border-2 border-rose-400 bg-rose-50 p-4 text-xs text-rose-950">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div className="space-y-1">
              <div className="flex items-center gap-2 text-sm font-black text-rose-800">
                <ShieldAlert className="h-4 w-4 text-rose-700" />
                SYNC HALTED ({haltState.halt_source || "SYNC_EXCEPTION"} · {haltState.halt_code || "HALTED"})
              </div>
              <p className="text-rose-900">
                {haltState.halt_reason || "Sync is frozen to protect accounting integrity until conflicts/Tally errors are fixed."}
              </p>
              <div className="font-mono text-[11px] text-rose-700">
                Remaining blockers: {haltState.open_conflicts_count ?? 0} open conflict(s) · {haltState.failed_dlq_count ?? 0} failed DLQ exception(s)
              </div>
            </div>
            <button
              onClick={() => void resumeSync()}
              className="inline-flex items-center gap-1.5 rounded-lg bg-rose-700 px-3.5 py-2 font-semibold text-white hover:bg-rose-800"
            >
              <PlayCircle className="h-3.5 w-3.5" /> Verify Fixed &amp; Resume Sync
            </button>
          </div>
        </div>
      )}

      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h3 className="text-sm font-bold text-[#0f2744]">
            Tally Sync Center — Conflict Quarantine, DLQ &amp; $AlterID Watermarks
          </h3>
          <p className="text-xs text-slate-500">
            Requires ADMIN, ACCOUNTANT, or Can Manage Sync delegation
          </p>
        </div>
        <button
          onClick={runSyncDoctor}
          className="flex items-center gap-1.5 rounded-lg border border-indigo-200 bg-indigo-50 px-3 py-1.5 text-xs font-semibold text-indigo-700"
        >
          <Sparkles className="h-3.5 w-3.5" /> Sync fix suggestions (rules)
        </button>
      </div>

      <div className="rounded-xl border border-amber-200 bg-amber-50/60 p-4">
        <div className="mb-2 flex items-center gap-1.5 text-xs font-bold text-amber-900">
          <AlertTriangle className="h-4 w-4" /> Amount mismatches with Tally — {openConflicts.length} open
          {resolvedConflicts.length > 0 && (
            <span className="font-normal text-amber-800">· {resolvedConflicts.length} resolved</span>
          )}
        </div>
        {openConflicts.length === 0 && (
          <p className="text-xs text-slate-600">Nothing to resolve. Resolved items stay listed below for reference.</p>
        )}
        <div className="grid gap-3 md:grid-cols-2">
          {[...openConflicts, ...resolvedConflicts].map((c) => (
            <div key={c.id} className="rounded-xl border border-amber-200 bg-white p-3 text-xs">
              <div className="flex justify-between font-mono text-[11px]">
                <strong>{c.app_sync_txn_id}</strong>
                <span className={`font-semibold ${c.resolution_status === "OPEN" ? "text-amber-700" : "text-emerald-700"}`}>
                  {CONFLICT_LABELS[c.resolution_status] ?? c.resolution_status}
                </span>
              </div>
              <p className="mt-1 text-slate-700">{c.reason_summary}</p>
              {c.resolution_status === "OPEN" && (
                <div className="mt-2 flex gap-2">
                  <button
                    onClick={() => resolve(c.id, "KEPT_APP")}
                    className="rounded bg-[#0f2744] px-2.5 py-1 text-[11px] font-semibold text-white"
                  >
                    Keep App Version
                  </button>
                  <button
                    onClick={() => resolve(c.id, "KEPT_TALLY")}
                    className="rounded border border-slate-300 px-2.5 py-1 text-[11px] font-semibold"
                  >
                    Keep Tally Version
                  </button>
                </div>
              )}
            </div>
          ))}
        </div>
      </div>

      <div className="grid gap-4 md:grid-cols-2">
        <div className="rounded-xl border border-slate-200 bg-white p-4">
          <h4 className="mb-2 text-xs font-bold text-[#0f2744]">
            Failed syncs — {unresolvedDlq.length} need attention
          </h4>
          <div className="space-y-2">
            {dlq.map((d) => (
              <div
                key={d.id}
                className="flex items-center justify-between rounded-lg border border-slate-100 bg-slate-50 p-2.5 text-xs"
              >
                <div>
                  <div className="font-mono font-semibold">
                    {d.app_sync_txn_id} · {d.error_code}
                  </div>
                  <div className="text-[11px] text-slate-500">{d.error_detail}</div>
                </div>
                {d.status === "FAILED_DLQ" ? (
                  <button
                    onClick={() => retryDlq(d.id)}
                    className="flex items-center gap-1 rounded bg-teal-700 px-2.5 py-1 text-[11px] font-semibold text-white"
                  >
                    <RefreshCw className="h-3 w-3" /> Mark Fixed / Retry
                  </button>
                ) : (
                  <span className="text-[11px] font-semibold text-emerald-700">{DLQ_LABELS[d.status] ?? d.status}</span>
                )}
              </div>
            ))}
          </div>
        </div>

        <div className="rounded-xl border border-slate-200 bg-white p-4">
          <h4 className="mb-2 text-xs font-bold text-[#0f2744]">
            Last synced position per data stream ({watermarks.length})
          </h4>
          <table className="w-full text-left text-xs">
            <thead className="text-slate-500">
              <tr>
                <th className="py-1">Stream</th>
                <th className="py-1 text-right">Last $AlterID</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100 font-mono">
              {watermarks.map((w) => (
                <tr key={w.stream_name}>
                  <td className="py-1.5">{w.stream_name}</td>
                  <td className="py-1.5 text-right">{w.last_alter_id}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
    </div>
  );
}

export function AiCopilotTab({
  token,
  proposals,
  onRefresh,
  onToast,
}: {
  token: string;
  proposals: {
    id: string;
    proposal_type: string;
    workflow_state: string;
    source_prompt: string;
    confidence_score: number;
  }[];
  onRefresh: () => void;
  onToast: (m: string) => void;
}) {
  const [prompt, setPrompt] = useState("Sharma General Stores: 2 peti tata tea 500g aur 5 box maggi");
  const [rcpPrompt, setRcpPrompt] = useState("Sharma General Stores se 25000 UPI mila");
  const [draftResult, setDraftResult] = useState<{
    voucher_id?: string;
    party_name?: string;
    party_unclear: boolean;
    party_candidates?: { id: string; name: string }[] | null;
    model_used: string;
    ai_credits_after: number;
    confidence: number;
    needs_rep: boolean;
    lines: { text: string; unclear: boolean; why?: string; confidence: number; candidates?: { id: string; name: string }[] | null }[];
    priced_lines: { item_name: string; qty_text: string; est_total_incl_gst: number }[] | null;
    est_total_incl_gst: number;
  } | null>(null);
  const [rcpDraft, setRcpDraft] = useState<{
    party_id?: string;
    party_name?: string;
    party_unclear?: boolean;
    party_candidates?: { id: string; name: string }[] | null;
    amount: number;
    payment_mode: string;
    matched_bills?: { voucher_number: string; date: string; balance: number; days_overdue: number }[] | null;
  } | null>(null);
  const [analyticsPrompt, setAnalyticsPrompt] = useState("Compare territory performance");
  const [chartRes, setChartRes] = useState<{
    title: string;
    chart_type: string;
    summary: string;
    series: { label: string; value: number }[];
  } | null>(null);
  const [nudges, setNudges] = useState<
    { title: string; detail: string; reason_code: string; action_label: string }[]
  >([]);

  async function draftOrder() {
    try {
      const res = await apiFetch<NonNullable<typeof draftResult>>(
        "/v1/ai/drafts/sales-order",
        { method: "POST", body: JSON.stringify({ prompt_text: prompt, persist_draft: true }) },
        token
      );
      setDraftResult(res);
      onToast(
        res.needs_rep
          ? "Some words need you to pick the right item or shop."
          : `Read with ${res.model_used === "rules" ? "catalogue rules (no credits)" : res.model_used} · credits left ${res.ai_credits_after}`
      );
      onRefresh();
    } catch (err) {
      onToast(err instanceof Error ? err.message : "AI draft failed");
    }
  }

  /** Teach the reader: these words mean this item/shop from now on. */
  async function learn(text: string, body: { item_id?: string; party_id?: string }) {
    try {
      await apiFetch("/v1/ai/corrections", { method: "POST", body: JSON.stringify({ text, ...body }) }, token);
      onToast(`Learned "${text}". Reading again…`);
      await draftOrder();
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Could not save");
    }
  }

  async function recordReceipt() {
    if (!rcpDraft?.party_id) return;
    try {
      const res = await apiFetch<{ voucher_number: string }>(
        "/v1/receipts",
        {
          method: "POST",
          body: JSON.stringify({
            party_id: rcpDraft.party_id,
            amount: rcpDraft.amount,
            payment_mode: rcpDraft.payment_mode,
            agst_ref_number: rcpDraft.matched_bills?.[0]?.voucher_number || "ON_ACCOUNT",
          }),
        },
        token
      );
      onToast(`Posted receipt ${res.voucher_number}.`);
      setRcpDraft(null);
      onRefresh();
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Receipt failed");
    }
  }

  async function draftReceipt() {
    try {
      const res = await apiFetch<NonNullable<typeof rcpDraft>>(
        "/v1/ai/drafts/receipt",
        { method: "POST", body: JSON.stringify({ prompt_text: rcpPrompt }) },
        token
      );
      setRcpDraft(res);
      onToast(res.party_unclear || !res.party_id ? "Which shop? Pick one below." : `Read receipt for ${res.party_name}.`);
      onRefresh();
    } catch (err) {
      onToast(err instanceof Error ? err.message : "AI receipt draft failed");
    }
  }

  async function commitProposal(id: string) {
    try {
      await apiFetch(`/v1/ai/proposals/${id}/commit`, { method: "POST" }, token);
      onToast("Committed AI proposal.");
      onRefresh();
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Commit failed");
    }
  }

  async function approveDraft() {
    if (!draftResult?.voucher_id) return;
    try {
      await apiFetch(`/v1/vouchers/${draftResult.voucher_id}/approve`, { method: "POST" }, token);
      onToast("Approved AI draft -> COMMITTED & QUEUED_OUTBOX");
      setDraftResult(null);
      onRefresh();
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Approve failed");
    }
  }

  async function runAnalytics() {
    try {
      const res = await apiFetch<NonNullable<typeof chartRes>>(
        "/v1/ai/analytics/query",
        { method: "POST", body: JSON.stringify({ prompt_text: analyticsPrompt }) },
        token
      );
      setChartRes(res);
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Analytics query failed");
    }
  }

  async function loadNudges() {
    try {
      const res = await apiFetch<{ items: typeof nudges }>(
        "/v1/ai/growth-suggestions",
        {},
        token
      );
      setNudges(res.items || []);
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Growth radar failed");
    }
  }

  return (
    <div className="space-y-4">
      <div className="grid gap-4 md:grid-cols-2">
        <div className="space-y-3 rounded-xl border border-teal-200 bg-white p-4">
          <div className="flex items-center justify-between">
            <h4 className="text-xs font-bold text-[#0f2744]">
              Order reader: catalogue rules, AI only when needed
            </h4>
            <span className="rounded bg-teal-50 px-2 py-0.5 font-mono text-[10px] font-semibold text-teal-700">
              AI_DRAFT
            </span>
          </div>
          <div className="flex gap-2">
            <input
              value={prompt}
              onChange={(e) => setPrompt(e.target.value)}
              className="flex-1 rounded-lg border border-slate-300 px-3 py-1.5 text-xs"
            />
            <button
              onClick={draftOrder}
              className="rounded-lg bg-[#0f2744] px-3 py-1.5 text-xs font-semibold text-white"
            >
              Draft Order
            </button>
          </div>
          {draftResult && (
            <div className="rounded-lg border border-slate-200 bg-slate-50 p-3 text-xs">
              <div className="flex justify-between font-mono text-[11px]">
                <span>{draftResult.party_name || (draftResult.party_unclear ? "Shop: pick one" : "Shop: not named")}</span>
                <span>
                  {draftResult.model_used === "rules" ? "Catalogue rules · no credits" : `Model: ${draftResult.model_used}`} · confidence{" "}
                  {Math.round(draftResult.confidence * 100)}%
                </span>
              </div>
              {draftResult.party_unclear &&
                draftResult.party_candidates?.map((c) => (
                  <button key={c.id} className="mr-2 mt-1 rounded border border-amber-300 bg-amber-50 px-2 py-0.5" onClick={() => void learn(prompt, { party_id: c.id })}>
                    {c.name}?
                  </button>
                ))}
              {(draftResult.priced_lines || []).map((l, i) => (
                <div key={i} className="mt-1.5">
                  <strong>{l.item_name}</strong> · {l.qty_text} · <span className="font-mono">{fmtINR(l.est_total_incl_gst)}</span>
                </div>
              ))}
              {draftResult.lines
                .filter((l) => l.unclear)
                .map((l, i) => (
                  <div key={`u${i}`} className="mt-1.5 rounded border border-amber-200 bg-amber-50 p-1.5">
                    <span className="font-semibold">“{l.text}”</span> — {l.why}
                    <div className="mt-1 flex flex-wrap gap-1">
                      {(l.candidates || []).map((c) => (
                        <button key={c.id} className="rounded border border-slate-300 bg-white px-2 py-0.5" onClick={() => void learn(l.text, { item_id: c.id })}>
                          {c.name}
                        </button>
                      ))}
                    </div>
                  </div>
                ))}
              {!!draftResult.priced_lines?.length && (
                <div className="mt-1.5 font-semibold">Estimated total {fmtINR(draftResult.est_total_incl_gst)}</div>
              )}
              {draftResult.voucher_id && (
                <button
                  onClick={approveDraft}
                  className="mt-2 inline-flex items-center gap-1 rounded bg-emerald-600 px-2.5 py-1 text-[11px] font-semibold text-white"
                >
                  <Check className="h-3 w-3" /> Confirm &amp; Commit to Tally Outbox
                </button>
              )}
            </div>
          )}
        </div>

        <div className="space-y-3 rounded-xl border border-indigo-200 bg-white p-4">
          <h4 className="text-xs font-bold text-[#0f2744]">
            Chart builder (rules, no credits)
          </h4>
          <div className="flex gap-2">
            <input
              value={analyticsPrompt}
              onChange={(e) => setAnalyticsPrompt(e.target.value)}
              className="flex-1 rounded-lg border border-slate-300 px-3 py-1.5 text-xs"
            />
            <button
              onClick={runAnalytics}
              className="rounded-lg bg-indigo-700 px-3 py-1.5 text-xs font-semibold text-white"
            >
              Query
            </button>
          </div>
          {chartRes && (
            <div className="space-y-2 rounded-lg border border-indigo-100 bg-indigo-50/40 p-3 text-xs">
              <div className="font-bold text-indigo-950">{chartRes.title}</div>
              <div className="font-mono text-[11px] text-slate-600">{chartRes.summary}</div>
              <div className="space-y-1">
                {chartRes.series.map((s) => (
                  <div key={s.label} className="flex items-center gap-2">
                    <span className="w-32 truncate text-[11px]">{s.label}</span>
                    <div className="h-2.5 flex-1 rounded bg-indigo-100">
                      <div
                        className="h-2.5 rounded bg-indigo-600"
                        style={{ width: s.value > 0 ? "75%" : "4%" }}
                      />
                    </div>
                    <span className="font-mono text-[11px]">{fmtINR(s.value)}</span>
                  </div>
                ))}
              </div>
            </div>
          )}
        </div>
      </div>

      <div className="rounded-xl border border-emerald-200 bg-emerald-50/50 p-4">
        <div className="mb-2 flex items-center justify-between">
          <strong className="text-xs text-emerald-900">
            Growth tips (rules, no credits)
          </strong>
          <button
            onClick={loadNudges}
            className="rounded bg-emerald-700 px-2.5 py-1 text-[11px] font-semibold text-white"
          >
            Load Grounded Suggestions
          </button>
        </div>
        <div className="grid gap-3 sm:grid-cols-2">
          {nudges.map((n, idx) => (
            <div key={idx} className="rounded-lg border border-emerald-200 bg-white p-3 text-xs">
              <div className="font-bold text-[#0f2744]">{n.title}</div>
              <p className="mt-1 text-slate-600">{n.detail}</p>
              <div className="mt-1.5 font-mono text-[10px] text-emerald-700">{n.reason_code}</div>
            </div>
          ))}
        </div>
      </div>

      <div className="grid gap-4 md:grid-cols-2">
        <div className="space-y-2 rounded-xl border border-slate-200 bg-white p-4 text-xs">
          <h4 className="font-bold text-[#0f2744]">Receipt reader (rules, no credits)</h4>
          <div className="flex gap-2">
            <input
              value={rcpPrompt}
              onChange={(e) => setRcpPrompt(e.target.value)}
              className="flex-1 rounded-lg border border-slate-300 px-3 py-1.5"
            />
            <button onClick={draftReceipt} className="rounded-lg bg-teal-700 px-3 py-1.5 font-semibold text-white">
              Draft Receipt
            </button>
          </div>
          {rcpDraft && (
            <div className="space-y-1 rounded-lg bg-slate-50 p-2.5 text-[11px]">
              {rcpDraft.party_id ? (
                <>
                  <div className="font-mono">
                    {rcpDraft.party_name} · {fmtINR(rcpDraft.amount)} ({rcpDraft.payment_mode})
                  </div>
                  {(rcpDraft.matched_bills || []).map((b) => (
                    <div key={b.voucher_number}>
                      Against {b.voucher_number} ({b.date}) · due {fmtINR(b.balance)}
                      {b.days_overdue > 0 ? ` · ${b.days_overdue} days overdue` : ""}
                    </div>
                  ))}
                  {!rcpDraft.matched_bills?.length && <div>No open bills found: will be recorded on account.</div>}
                  <button onClick={() => void recordReceipt()} className="rounded bg-emerald-600 px-2.5 py-1 font-semibold text-white">
                    Record receipt
                  </button>
                </>
              ) : (
                <div>
                  Which shop?{" "}
                  {(rcpDraft.party_candidates || []).map((c) => (
                    <span key={c.id} className="mr-2 font-semibold">
                      {c.name}
                    </span>
                  ))}
                  {!rcpDraft.party_candidates?.length && "Write the shop's name in the message."}
                </div>
              )}
            </div>
          )}
        </div>

        <div className="space-y-2 rounded-xl border border-slate-200 bg-white p-4 text-xs">
          <h4 className="font-bold text-[#0f2744]">AI Proposals Queue ({proposals.length})</h4>
          <div className="max-h-40 space-y-1.5 overflow-y-auto">
            {proposals.map((p) => (
              <div key={p.id} className="flex items-center justify-between rounded-lg bg-slate-50 p-2">
                <div>
                  <span className="font-mono font-semibold">{p.proposal_type}</span> · {p.source_prompt}
                </div>
                {p.workflow_state !== "COMMITTED" ? (
                  <button
                    onClick={() => commitProposal(p.id)}
                    className="rounded bg-[#0f2744] px-2 py-0.5 text-[11px] font-semibold text-white"
                  >
                    Commit
                  </button>
                ) : (
                  <span className="font-mono text-[10px] text-emerald-700">COMMITTED</span>
                )}
              </div>
            ))}
          </div>
        </div>
      </div>
    </div>
  );
}
