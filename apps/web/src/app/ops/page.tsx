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
import { AlertTriangle, ArrowRight, CheckCircle2, Download, Pin, Target, Trash2, RefreshCw } from "lucide-react";
import { AppShell } from "@/components/AppShell";
import { useAuth } from "@/lib/auth-context";
import { API_BASE_URL, apiFetch, fmtINR, RouteAnalyticsRow, TimeseriesRow } from "@/lib/api";
import { firstLoadError, LoadErrorBanner } from "@/components/LoadErrorBanner";

/** ₹1.2L / ₹45K style labels for chart axes. */
const fmtAxisINR = (v: number) =>
  v >= 1e7 ? `₹${(v / 1e7).toFixed(1)}Cr` : v >= 1e5 ? `₹${(v / 1e5).toFixed(1)}L` : v >= 1e3 ? `₹${Math.round(v / 1e3)}K` : `₹${v}`;
/** "8 Dec" from "2026-12-08". */
const fmtDay = (iso: string) =>
  new Date(iso + "T00:00:00").toLocaleDateString("en-IN", { day: "numeric", month: "short" });

/** "Good morning, Meera" by the local hour. */
function greeting(fullName?: string) {
  const h = new Date().getHours();
  const part = h < 12 ? "morning" : h < 17 ? "afternoon" : "evening";
  const first = (fullName || "").trim().split(/\s+/)[0];
  return first ? `Good ${part}, ${first}` : "Overview";
}

export default function OpsOverviewPage() {
  const router = useRouter();
  const { session, loading } = useAuth();
  const [summary, setSummary] = useState<{
    committed_order_total: number;
    receipt_total: number;
    open_due_total: number;
    /** Only present for users who can manage Tally sync. */
    open_conflicts?: number;
    dlq_count?: number;
    committed_vouchers: number;
    draft_or_pending: number;
    tally_last_seen?: string;
    scope?: "company" | "team" | "own";
  } | null>(null);
  const [loadError, setLoadError] = useState("");
  const [routeRows, setRouteRows] = useState<RouteAnalyticsRow[]>([]);
  const [tsRows, setTsRows] = useState<TimeseriesRow[]>([]);
  const [pins, setPins] = useState<{ id: string; title: string; chart_type: string; summary_text: string }[]>([]);
  const [targets, setTargets] = useState<any[]>([]);
  const [targetUserId, setTargetUserId] = useState("");
  const [targetRev, setTargetRev] = useState("250000");
  const [targetOrders, setTargetOrders] = useState("40");
  const [targetVisits, setTargetVisits] = useState("100");
  const [flags, setFlags] = useState<Record<string, boolean>>({});
  const [busy, setBusy] = useState(false);

  const load = useCallback(async () => {
    if (!session) return;
    setBusy(true);
    const tk = session.access_token;
    const [sm, rt, ts, pn, tg, fl] = await Promise.allSettled([
      apiFetch<NonNullable<typeof summary>>("/v1/analytics/summary", {}, tk),
      apiFetch<{ items: RouteAnalyticsRow[] }>("/v1/analytics/routes", {}, tk),
      apiFetch<{ items: TimeseriesRow[] }>("/v1/analytics/timeseries", {}, tk),
      apiFetch<{ items: typeof pins }>("/v1/analytics/pins", {}, tk),
      apiFetch<{ items: any[] }>("/v1/targets", {}, tk),
      apiFetch<{ flags: Record<string, boolean> }>("/v1/admin/feature-flags", {}, tk),
    ]);
    if (sm.status === "fulfilled") setSummary(sm.value);
    if (rt.status === "fulfilled") setRouteRows(rt.value.items || []);
    if (ts.status === "fulfilled") setTsRows(ts.value.items || []);
    if (pn.status === "fulfilled") setPins(pn.value.items || []);
    if (tg.status === "fulfilled") setTargets(tg.value.items || []);
    if (fl.status === "fulfilled") setFlags(fl.value.flags || {});
    setLoadError(firstLoadError([sm, rt, ts, pn, tg]));
    setBusy(false);
  }, [session]);

  async function downloadCsv(type: "orders" | "dues" | "collections" | "rep_activity") {
    if (!session) return;
    const res = await fetch(`${API_BASE_URL}/v1/reports/csv?type=${type}&days=30`, {
      headers: { Authorization: `Bearer ${session.access_token}` },
    });
    if (!res.ok) return;
    const blob = await res.blob();
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = `orderbeat_${type}.csv`;
    a.click();
    URL.revokeObjectURL(url);
  }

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
            summary_text: `Sales ${fmtINR(summary.committed_order_total)} · Receipts ${fmtINR(summary.receipt_total)}`,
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
      title={greeting(session?.full_name)}
      subtitle={
        new Date().toLocaleDateString("en-IN", { weekday: "long", day: "numeric", month: "long" }) +
        " · " +
        (summary?.scope === "own"
          ? "your orders and collections"
          : summary?.scope === "team"
          ? "your team's orders and collections"
          : "company-wide, approved orders only")
      }
      actions={
        <>
          <button
            onClick={() => void load()}
            className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs"
          >
            <RefreshCw className={`h-3.5 w-3.5 ${busy ? "animate-spin" : ""}`} /> Refresh
          </button>
          <button
            onClick={() => void pinRouteSnapshot()}
            className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs"
          >
            <Pin className="h-3.5 w-3.5" /> Pin to dashboard
          </button>
        </>
      }
    >
      <div className="space-y-6">
        <LoadErrorBanner message={loadError} onRetry={() => void load()} />
        {/* First-Time Getting Started Checklist */}
        {summary && summary.committed_vouchers === 0 && (
          <div className="rounded-2xl border border-teal-200 bg-teal-50/70 p-5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div>
                <h2 className="text-base font-semibold text-slate-900">Get started</h2>
                <p className="text-xs text-slate-600">
                  Complete these 4 steps to start syncing TallyPrime and capturing field orders.
                </p>
              </div>
              <span className="rounded-full bg-teal-700 px-2.5 py-1 text-[12px] font-bold text-white">
                Setup Guide
              </span>
            </div>
            <div className="mt-4 grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
              {[
                { title: "1. Connect TallyPrime", desc: "Install the LAN connector, or the Tally add-on for cloud Tally", href: "/ops/sync" },
                { title: "2. Check customers and items", desc: "From Tally, or add your own", href: "/ops/customers" },
                { title: "3. Add Field & Van Team", desc: "Invite reps, drivers & managers", href: "/admin?tab=users" },
                { title: "4. Assign Route Beats", desc: "Map outlets to beats & vans", href: "/ops/routes" },
              ].map((step) => (
                <Link
                  key={step.title}
                  href={step.href}
                  className="flex flex-col justify-between rounded-xl border border-teal-200 bg-white p-3.5 transition hover:border-teal-400"
                >
                  <div>
                    <div className="flex items-center gap-1.5 text-xs font-bold text-brand-navy">
                      <CheckCircle2 className="h-3.5 w-3.5 text-teal-600" />
                      {step.title}
                    </div>
                    <div className="mt-1 text-xs text-slate-500">{step.desc}</div>
                  </div>
                  <div className="mt-2 inline-flex items-center gap-1 text-xs font-semibold text-teal-700">
                    Open <ArrowRight className="h-3 w-3" />
                  </div>
                </Link>
              ))}
            </div>
          </div>
        )}

        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
          <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
            <div className="text-[13px] text-slate-500">Sales, less credit notes</div>
            <div className="tabular-nums mt-2 text-2xl font-bold text-slate-900">
              {fmtINR(summary?.committed_order_total ?? 0)}
            </div>
            <div className="mt-1 text-xs text-slate-400">
              {summary?.committed_vouchers ?? 0} committed · {summary?.draft_or_pending ?? 0} draft/pending excluded
            </div>
          </div>
          <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
            <div className="text-[13px] text-slate-500">Collected</div>
            <div className="tabular-nums mt-2 text-2xl font-bold text-emerald-700">
              {fmtINR(summary?.receipt_total ?? 0)}
            </div>
            <div className="mt-1 text-xs text-slate-400">Payments received</div>
          </div>
          <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
            <div className="text-[13px] text-slate-500">Outstanding</div>
            <div className="tabular-nums mt-2 text-2xl font-bold text-amber-700">
              {fmtINR(summary?.open_due_total ?? 0)}
            </div>
            <div className="mt-1 text-xs text-slate-400">
              Across {routeRows.length} {routeRows.length === 1 ? "territory" : "territories"}
            </div>
          </div>
          {summary?.open_conflicts !== undefined && (() => {
            const issues = (summary.open_conflicts ?? 0) + (summary.dlq_count ?? 0);
            const connected = Boolean(summary.tally_last_seen);
            return (
              <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
                <div className="text-[13px] text-slate-500">Tally sync</div>
                {!connected ? (
                  <>
                    <div className="mt-2 text-2xl font-bold text-slate-500">Not connected</div>
                    <Link href="/ops/sync" className="mt-1 inline-block text-xs font-semibold text-teal-700">
                      Connect Tally →
                    </Link>
                  </>
                ) : (
                  <>
                    <div className={`mt-2 text-2xl font-bold ${issues > 0 ? "text-rose-700" : "text-emerald-700"}`}>
                      {issues > 0 ? `${issues} need${issues === 1 ? "s" : ""} attention` : "All synced"}
                    </div>
                    <div className="mt-1 text-xs text-slate-500">
                      {summary.open_conflicts ?? 0} mismatches · {summary.dlq_count ?? 0} failed · last contact{" "}
                      {new Date(summary.tally_last_seen!.replace(" ", "T")).toLocaleString()}
                    </div>
                  </>
                )}
              </div>
            );
          })()}
        </div>

        {/* Needs you: work waiting for a decision */}
        <div className="grid gap-3 sm:grid-cols-3">
          <Link
            href="/ops/orders"
            className="flex items-center justify-between rounded-2xl border border-slate-200 bg-white px-5 py-4 text-sm transition hover:border-teal-300"
          >
            <div>
              <div className="text-slate-600">Orders waiting for approval</div>
              <div className="mt-0.5 text-xl font-bold text-slate-900">{summary?.draft_or_pending ?? 0}</div>
            </div>
            <ArrowRight className="h-4 w-4 text-slate-400" />
          </Link>
          {summary?.open_conflicts !== undefined && (
          <>
          <Link
            href="/ops/sync"
            className={`flex items-center justify-between rounded-2xl border px-5 py-4 text-sm transition ${
              (summary?.open_conflicts ?? 0) > 0
                ? "border-amber-300 bg-amber-50 hover:border-amber-400"
                : "border-slate-200 bg-white hover:border-teal-300"
            }`}
          >
            <div>
              <div className="flex items-center gap-1.5 font-semibold text-slate-700">
                {(summary?.open_conflicts ?? 0) > 0 && <AlertTriangle className="h-3.5 w-3.5 text-amber-600" />}
                Mismatches with Tally
              </div>
              <div className="mt-0.5 text-xl font-bold text-slate-900">{summary?.open_conflicts ?? 0}</div>
            </div>
            <ArrowRight className="h-4 w-4 text-slate-400" />
          </Link>
          <Link
            href="/ops/sync"
            className={`flex items-center justify-between rounded-2xl border px-5 py-4 text-sm transition ${
              (summary?.dlq_count ?? 0) > 0
                ? "border-rose-300 bg-rose-50 hover:border-rose-400"
                : "border-slate-200 bg-white hover:border-teal-300"
            }`}
          >
            <div>
              <div className="font-semibold text-slate-700">Failed syncs</div>
              <div className="mt-0.5 text-xl font-bold text-slate-900">{summary?.dlq_count ?? 0}</div>
            </div>
            <ArrowRight className="h-4 w-4 text-slate-400" />
          </Link>
          </>
          )}
        </div>

        <div className="grid gap-6 lg:grid-cols-2">
          <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
            <h2 className="mb-4 text-base font-semibold text-slate-900">
              Orders and collections by day
            </h2>
            <div className="h-64 w-full">
              {tsRows.every((r) => !r.sales && !r.collections) ? (
                <div className="flex h-full items-center justify-center text-xs text-slate-400">
                  No committed transactions yet.
                </div>
              ) : (
                <ResponsiveContainer width="100%" height="100%">
                  <AreaChart data={tsRows}>
                    <CartesianGrid strokeDasharray="3 3" stroke="#e2e8f0" />
                    <XAxis dataKey="date" tick={{ fontSize: 11 }} tickFormatter={fmtDay} minTickGap={24} />
                    <YAxis tick={{ fontSize: 11 }} tickFormatter={fmtAxisINR} width={56} />
                    <Tooltip labelFormatter={(d) => fmtDay(String(d))} formatter={(v) => fmtINR(Number(v))} />
                    {/* One point per calendar day (zero-filled by the API) with straight segments,
                        so quiet days show as zero instead of being smoothed away. */}
                    <Area type="linear" dataKey="sales" stroke="#0f2744" fill="#0f2744" fillOpacity={0.12} name="Sales" />
                    <Area type="linear" dataKey="collections" stroke="#0b6f53" fill="#0b6f53" fillOpacity={0.18} name="Collections" />
                  </AreaChart>
                </ResponsiveContainer>
              )}
            </div>
          </div>

          <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
            <h2 className="mb-4 text-base font-semibold text-slate-900">
              Territory Sales vs. Outstanding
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
                    <YAxis tick={{ fontSize: 11 }} tickFormatter={fmtAxisINR} width={56} />
                    <Tooltip formatter={(v) => fmtINR(Number(v))} />
                    <Bar dataKey="committed_sales" fill="#0b6f53" name="Committed Sales" radius={[4, 4, 0, 0]} />
                    <Bar dataKey="open_due" fill="#d97706" name="Open Due" radius={[4, 4, 0, 0]} />
                  </BarChart>
                </ResponsiveContainer>
              )}
            </div>
          </div>
        </div>

        {flags.csv_reports !== false && (
        <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div>
              <h2 className="text-base font-semibold text-slate-900">1-Click CSV Reports (Last 30 Days)</h2>
              <p className="text-xs text-slate-500">
                Download Tally-ready spreadsheets for Orders, Outstanding Dues, Collections, and Rep Activity.
              </p>
            </div>
            <div className="flex flex-wrap gap-2">
              {(
                [
                  ["orders", "Orders CSV"],
                  ["dues", "Outstanding Dues CSV"],
                  ["collections", "Collections CSV"],
                  ["rep_activity", "Rep Activity CSV"],
                ] as const
              ).map(([kind, label]) => (
                <button
                  key={kind}
                  type="button"
                  onClick={() => void downloadCsv(kind)}
                  className="inline-flex items-center gap-1.5 rounded-lg border border-slate-300 bg-slate-50 px-3 py-1.5 text-xs font-semibold text-brand-navy hover:bg-slate-100"
                >
                  <Download className="h-3.5 w-3.5 text-teal-700" /> {label}
                </button>
              ))}
            </div>
          </div>
        </div>
        )}

        {/* Sales Targets & Rep Leaderboard */}
        {flags.sales_targets !== false && (
        <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
          <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <Target className="h-4 w-4 text-teal-700" />
              <div>
                <h2 className="text-base font-semibold text-slate-900">Sales Targets &amp; Rep Leaderboard</h2>
                <p className="text-xs text-slate-500">
                  Monthly committed order revenue, order count, and outlet visit attainment.
                </p>
              </div>
            </div>
          </div>

          {(session?.role === "ADMIN" || session?.role === "SALES_MGR") && targets.length > 0 && (
            <form
              onSubmit={async (e) => {
                e.preventDefault();
                if (!session || !targetUserId) return;
                await apiFetch(
                  "/v1/targets",
                  {
                    method: "POST",
                    body: JSON.stringify({
                      user_id: targetUserId,
                      revenue_target: Number(targetRev) || 0,
                      order_count_target: Number(targetOrders) || 0,
                      outlet_visit_target: Number(targetVisits) || 0,
                    }),
                  },
                  session.access_token
                );
                void load();
              }}
              className="mb-4 grid gap-2 rounded-xl border border-slate-200 bg-slate-50 p-3 sm:grid-cols-5"
            >
              <select
                value={targetUserId}
                onChange={(e) => setTargetUserId(e.target.value)}
                required
                className="rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs"
              >
                <option value="">Select Rep...</option>
                {targets.map((t) => (
                  <option key={t.user_id} value={t.user_id}>
                    {t.full_name}
                  </option>
                ))}
              </select>
              <input
                type="number"
                value={targetRev}
                onChange={(e) => setTargetRev(e.target.value)}
                placeholder="Revenue Target ₹"
                className="rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs"
              />
              <input
                type="number"
                value={targetOrders}
                onChange={(e) => setTargetOrders(e.target.value)}
                placeholder="Order Target"
                className="rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs"
              />
              <input
                type="number"
                value={targetVisits}
                onChange={(e) => setTargetVisits(e.target.value)}
                placeholder="Visit Target"
                className="rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs"
              />
              <button
                type="submit"
                className="btn-primary rounded-lg px-3 py-1.5 text-xs"
              >
                Save Target
              </button>
            </form>
          )}

          {targets.length === 0 ? (
            <p className="text-xs text-slate-400">No field reps found for target tracking.</p>
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full text-left text-xs">
                <thead>
                  <tr className="border-b border-slate-200 text-xs uppercase text-slate-500">
                    <th className="py-2 pr-3">#</th>
                    <th className="py-2 pr-3">Rep</th>
                    <th className="py-2 pr-3">Revenue (Achieved / Target)</th>
                    <th className="py-2 pr-3">Orders</th>
                    <th className="py-2 pr-3">Visits</th>
                    <th className="py-2">Attainment</th>
                  </tr>
                </thead>
                <tbody>
                  {targets.map((t, idx) => (
                    <tr key={t.user_id} className="border-b border-slate-100">
                      <td className="py-2 pr-3 font-mono font-bold text-slate-500">{idx + 1}</td>
                      <td className="py-2 pr-3">
                        <div className="font-semibold text-brand-navy">{t.full_name}</div>
                        <div className="text-[12px] text-slate-400">{t.role}</div>
                      </td>
                      <td className="tabular-nums py-2 pr-3">
                        {fmtINR(t.achieved_revenue)} / {t.revenue_target > 0 ? fmtINR(t.revenue_target) : "—"}
                      </td>
                      <td className="py-2 pr-3 font-mono">
                        {t.achieved_orders} / {t.order_count_target}
                      </td>
                      <td className="py-2 pr-3 font-mono">
                        {t.achieved_visits} / {t.outlet_visit_target}
                      </td>
                      <td className="py-2">
                        {!t.has_target ? (
                          <span className="text-xs text-slate-500">No target set</span>
                        ) : (
                        <div className="flex items-center gap-2">
                          <div className="h-2 w-24 overflow-hidden rounded-full bg-slate-100">
                            <div
                              className="h-full bg-emerald-600"
                              style={{ width: `${Math.min(100, t.attainment_pct || 0)}%` }}
                            />
                          </div>
                          <span className="tabular-nums  text-xs font-bold text-brand-navy">
                            {t.attainment_pct ?? 0}%
                          </span>
                        </div>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
        )}

        <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
          <h2 className="mb-3 text-base font-semibold text-slate-900">
            Pinned Dashboard Cards ({pins.length})
          </h2>
          {pins.length === 0 ? (
            <p className="text-xs text-slate-400">No pinned cards yet. Pin an overview snapshot or AI chart.</p>
          ) : (
            <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
              {pins.map((c) => (
                <div key={c.id} className="rounded-xl border border-slate-200 bg-slate-50 p-4 text-xs">
                  <div className="flex items-center justify-between">
                    <strong className="text-brand-navy">{c.title}</strong>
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
