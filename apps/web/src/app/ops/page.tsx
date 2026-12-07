"use client";

import { useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import {
  ResponsiveContainer,
  AreaChart,
  Area,
  BarChart,
  Bar,
  XAxis,
  YAxis,
  Tooltip,
  CartesianGrid,
} from "recharts";
import { AlertTriangle, ArrowRight, CheckCircle2, Pin, Trash2, RefreshCw } from "lucide-react";
import { AppShell } from "@/components/AppShell";
import { useAuth } from "@/lib/auth-context";
import { apiFetch, fmtINR, RouteAnalyticsRow, TimeseriesRow } from "@/lib/api";

export default function OpsOverviewPage() {
  const router = useRouter();
  const { session, loading } = useAuth();
  const [summary, setSummary] = useState<{
    committed_order_total: number;
    receipt_total: number;
    open_due_total: number;
    open_conflicts: number;
    dlq_count: number;
    committed_vouchers: number;
    draft_or_pending: number;
  } | null>(null);
  const [routeRows, setRouteRows] = useState<RouteAnalyticsRow[]>([]);
  const [tsRows, setTsRows] = useState<TimeseriesRow[]>([]);
  const [pins, setPins] = useState<{ id: string; title: string; chart_type: string; summary_text: string }[]>([]);
  const [busy, setBusy] = useState(false);

  const load = useCallback(async () => {
    if (!session) return;
    setBusy(true);
    const tk = session.access_token;
    const [sm, rt, ts, pn] = await Promise.allSettled([
      apiFetch<NonNullable<typeof summary>>("/v1/analytics/summary", {}, tk),
      apiFetch<{ items: RouteAnalyticsRow[] }>("/v1/analytics/routes", {}, tk),
      apiFetch<{ items: TimeseriesRow[] }>("/v1/analytics/timeseries", {}, tk),
      apiFetch<{ items: typeof pins }>("/v1/analytics/pins", {}, tk),
    ]);
    if (sm.status === "fulfilled") setSummary(sm.value);
    if (rt.status === "fulfilled") setRouteRows(rt.value.items || []);
    if (ts.status === "fulfilled") setTsRows(ts.value.items || []);
    if (pn.status === "fulfilled") setPins(pn.value.items || []);
    setBusy(false);
  }, [session]);

  useEffect(() => {
    if (!loading && !session) router.replace("/");
    else void load();
  }, [loading, session, router, load]);

  async function pinRouteSnapshot() {
    if (!session || !summary) return;
    try {
      await apiFetch(
        "/v1/analytics/pins",
        {
          method: "POST",
          body: JSON.stringify({
            title: `Territory Performance (${routeRows.length} areas)`,
            chart_type: "BAR",
            summary_text: `Committed Orders ${fmtINR(summary.committed_order_total)} · Receipts ${fmtINR(summary.receipt_total)}`,
          }),
        },
        session.access_token
      );
      void load();
    } catch {
      // ignore transient error
    }
  }

  return (
    <AppShell
      title="Operations Overview"
      subtitle="Live PostgreSQL-backed commercial & territory analytics (committed vouchers only)"
      actions={
        <>
          <button
            onClick={() => void load()}
            className="inline-flex items-center gap-1.5 rounded-lg border border-slate-300 bg-white px-3 py-1.5 text-xs font-semibold text-slate-700 hover:bg-slate-50"
          >
            <RefreshCw className={`h-3.5 w-3.5 ${busy ? "animate-spin" : ""}`} /> Refresh
          </button>
          <button
            onClick={() => void pinRouteSnapshot()}
            className="inline-flex items-center gap-1.5 rounded-lg bg-teal-700 px-3 py-1.5 text-xs font-semibold text-white hover:bg-teal-800"
          >
            <Pin className="h-3.5 w-3.5" /> Pin Snapshot
          </button>
        </>
      }
    >
      <div className="space-y-6">
        {/* Needs Attention Today Strip */}
        <div className="grid gap-3 sm:grid-cols-3">
          <Link
            href="/ops/directory"
            className="flex items-center justify-between rounded-xl border border-slate-200 bg-white px-4 py-3 text-xs shadow-xs transition hover:border-teal-300"
          >
            <div>
              <div className="font-semibold text-slate-600">Orders Awaiting Approval</div>
              <div className="mt-0.5 text-lg font-bold text-[#0f2744]">{summary?.draft_or_pending ?? 0}</div>
            </div>
            <ArrowRight className="h-4 w-4 text-slate-400" />
          </Link>
          <Link
            href="/ops/sync"
            className={`flex items-center justify-between rounded-xl border px-4 py-3 text-xs shadow-xs transition ${
              (summary?.open_conflicts ?? 0) > 0
                ? "border-amber-300 bg-amber-50 hover:border-amber-400"
                : "border-slate-200 bg-white hover:border-teal-300"
            }`}
          >
            <div>
              <div className="flex items-center gap-1.5 font-semibold text-slate-700">
                {(summary?.open_conflicts ?? 0) > 0 && <AlertTriangle className="h-3.5 w-3.5 text-amber-600" />}
                Tally Sync Conflicts
              </div>
              <div className="mt-0.5 text-lg font-bold text-[#0f2744]">{summary?.open_conflicts ?? 0}</div>
            </div>
            <ArrowRight className="h-4 w-4 text-slate-400" />
          </Link>
          <Link
            href="/ops/sync"
            className={`flex items-center justify-between rounded-xl border px-4 py-3 text-xs shadow-xs transition ${
              (summary?.dlq_count ?? 0) > 0
                ? "border-rose-300 bg-rose-50 hover:border-rose-400"
                : "border-slate-200 bg-white hover:border-teal-300"
            }`}
          >
            <div>
              <div className="font-semibold text-slate-700">Failed Syncs (Retry Queue)</div>
              <div className="mt-0.5 text-lg font-bold text-[#0f2744]">{summary?.dlq_count ?? 0}</div>
            </div>
            <ArrowRight className="h-4 w-4 text-slate-400" />
          </Link>
        </div>

        {/* First-Time Getting Started Checklist */}
        {summary && summary.committed_vouchers === 0 && (
          <div className="rounded-2xl border border-teal-200 bg-teal-50/70 p-5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div>
                <h2 className="text-sm font-bold text-[#0f2744]">Getting Started with OrderBeat</h2>
                <p className="text-xs text-slate-600">
                  Complete these 4 steps to start syncing TallyPrime and capturing field orders.
                </p>
              </div>
              <span className="rounded-full bg-teal-700 px-2.5 py-1 text-[10px] font-bold text-white">
                Setup Guide
              </span>
            </div>
            <div className="mt-4 grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
              {[
                { title: "1. Connect TallyPrime", desc: "Pair LAN agent & voucher rules", href: "/admin?tab=sync" },
                { title: "2. Verify Masters", desc: "Check synced parties & stock", href: "/ops/directory" },
                { title: "3. Add Field & Van Team", desc: "Invite reps, drivers & managers", href: "/admin?tab=users" },
                { title: "4. Assign Route Beats", desc: "Map outlets to beats & vans", href: "/ops/routes" },
              ].map((step) => (
                <Link
                  key={step.title}
                  href={step.href}
                  className="flex flex-col justify-between rounded-xl border border-teal-200 bg-white p-3.5 transition hover:border-teal-400"
                >
                  <div>
                    <div className="flex items-center gap-1.5 text-xs font-bold text-[#0f2744]">
                      <CheckCircle2 className="h-3.5 w-3.5 text-teal-600" />
                      {step.title}
                    </div>
                    <div className="mt-1 text-[11px] text-slate-500">{step.desc}</div>
                  </div>
                  <div className="mt-2 inline-flex items-center gap-1 text-[11px] font-semibold text-teal-700">
                    Open <ArrowRight className="h-3 w-3" />
                  </div>
                </Link>
              ))}
            </div>
          </div>
        )}

        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
          <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
            <div className="text-xs font-medium text-slate-500">Committed Sales Orders</div>
            <div className="mt-2 font-mono text-2xl font-bold text-[#0f2744]">
              {fmtINR(summary?.committed_order_total ?? 0)}
            </div>
            <div className="mt-1 text-[11px] text-slate-400">
              {summary?.committed_vouchers ?? 0} committed · {summary?.draft_or_pending ?? 0} draft/pending excluded
            </div>
          </div>
          <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
            <div className="text-xs font-medium text-slate-500">Collections Posted</div>
            <div className="mt-2 font-mono text-2xl font-bold text-emerald-700">
              {fmtINR(summary?.receipt_total ?? 0)}
            </div>
            <div className="mt-1 text-[11px] text-slate-400">Agst Ref &amp; On Account receipts</div>
          </div>
          <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
            <div className="text-xs font-medium text-slate-500">Open Receivables</div>
            <div className="mt-2 font-mono text-2xl font-bold text-amber-700">
              {fmtINR(summary?.open_due_total ?? 0)}
            </div>
            <div className="mt-1 text-[11px] text-slate-400">Across {routeRows.length} active territories</div>
          </div>
          <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
            <div className="text-xs font-medium text-slate-500">Tally Sync Quarantine</div>
            <div className="mt-2 font-mono text-2xl font-bold text-rose-700">
              {summary?.open_conflicts ?? 0} Conflicts · {summary?.dlq_count ?? 0} DLQ
            </div>
            <div className="mt-1 text-[11px] text-slate-400">Requires review in Sync Center</div>
          </div>
        </div>

        <div className="grid gap-6 lg:grid-cols-2">
          <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
            <h2 className="mb-4 text-sm font-bold text-[#0f2744]">
              Daily Sales &amp; Collections Trend
            </h2>
            <div className="h-64 w-full">
              {tsRows.length === 0 ? (
                <div className="flex h-full items-center justify-center text-xs text-slate-400">
                  No committed transactions yet.
                </div>
              ) : (
                <ResponsiveContainer width="100%" height="100%">
                  <AreaChart data={tsRows}>
                    <CartesianGrid strokeDasharray="3 3" stroke="#e2e8f0" />
                    <XAxis dataKey="date" tick={{ fontSize: 11 }} />
                    <YAxis tick={{ fontSize: 11 }} />
                    <Tooltip />
                    <Area type="monotone" dataKey="sales" stroke="#0f2744" fill="#0f2744" fillOpacity={0.12} name="Sales" />
                    <Area type="monotone" dataKey="collections" stroke="#0d6e6e" fill="#0d6e6e" fillOpacity={0.18} name="Collections" />
                  </AreaChart>
                </ResponsiveContainer>
              )}
            </div>
          </div>

          <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
            <h2 className="mb-4 text-sm font-bold text-[#0f2744]">
              Territory Sales vs. Open Receivables
            </h2>
            <div className="h-64 w-full">
              {routeRows.length === 0 ? (
                <div className="flex h-full items-center justify-center text-xs text-slate-400">
                  No territory data available.
                </div>
              ) : (
                <ResponsiveContainer width="100%" height="100%">
                  <BarChart data={routeRows}>
                    <CartesianGrid strokeDasharray="3 3" stroke="#e2e8f0" />
                    <XAxis dataKey="area_name" tick={{ fontSize: 11 }} />
                    <YAxis tick={{ fontSize: 11 }} />
                    <Tooltip />
                    <Bar dataKey="committed_sales" fill="#0d6e6e" name="Committed Sales" radius={[4, 4, 0, 0]} />
                    <Bar dataKey="open_due" fill="#d97706" name="Open Due" radius={[4, 4, 0, 0]} />
                  </BarChart>
                </ResponsiveContainer>
              )}
            </div>
          </div>
        </div>

        <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
          <h2 className="mb-3 text-sm font-bold text-[#0f2744]">
            Pinned Dashboard Cards ({pins.length})
          </h2>
          {pins.length === 0 ? (
            <p className="text-xs text-slate-400">No pinned cards yet. Pin an overview snapshot or AI chart.</p>
          ) : (
            <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
              {pins.map((c) => (
                <div key={c.id} className="rounded-xl border border-slate-200 bg-slate-50 p-4 text-xs">
                  <div className="flex items-center justify-between">
                    <strong className="text-[#0f2744]">{c.title}</strong>
                    <button
                      aria-label={`Unpin ${c.title}`}
                      title="Unpin card"
                      onClick={async () => {
                        if (!session) return;
                        try {
                          await apiFetch(`/v1/analytics/pins/${c.id}`, { method: "DELETE" }, session.access_token);
                          void load();
                        } catch {
                          // ignore transient delete error
                        }
                      }}
                      className="text-slate-400 hover:text-rose-600"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </button>
                  </div>
                  <p className="mt-1.5 font-mono text-slate-600">{c.summary_text}</p>
                </div>
              ))}
            </div>
          )}
        </div>
      </div>
    </AppShell>
  );
}
