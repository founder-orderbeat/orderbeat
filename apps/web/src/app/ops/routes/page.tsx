"use client";

import { useCallback, useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { AppShell } from "@/components/AppShell";
import { RouteItem, TeamAndFleetTab, TeamUser, VanItem } from "@/components/ops/TeamAndFleetTab";
import { RoutesTab, TerritoryItem } from "@/components/ops/RoutesAndAnalyticsTab";
import { useAuth } from "@/lib/auth-context";
import { firstLoadError, LoadErrorBanner } from "@/components/LoadErrorBanner";
import { apiFetch, Party } from "@/lib/api";

export default function OpsRoutesPage() {
  const router = useRouter();
  const { session, loading } = useAuth();
  // Routes, vans, territories and optimisation are managed by admins and sales
  // managers (the API refuses others). Reps use this page to ask for beat changes.
  const canManage = session?.role === "ADMIN" || session?.role === "SALES_MGR";
  const [users, setUsers] = useState<TeamUser[]>([]);
  const [loadError, setLoadError] = useState("");
  const [vans, setVans] = useState<VanItem[]>([]);
  const [routes, setRoutes] = useState<RouteItem[]>([]);
  const [territories, setTerritories] = useState<TerritoryItem[]>([]);
  const [parties, setParties] = useState<Party[]>([]);
  const [adherence, setAdherence] = useState<any[]>([]);
  const [pjpReqs, setPjpReqs] = useState<any[]>([]);
  const [pjpRouteId, setPjpRouteId] = useState("");
  const [pjpDate, setPjpDate] = useState("");
  const [pjpArea, setPjpArea] = useState("");
  const [pjpReason, setPjpReason] = useState("");
  const [flags, setFlags] = useState<Record<string, boolean>>({});
  const [toast, setToast] = useState("");

  const showToast = useCallback((m: string) => {
    setToast(m);
    setTimeout(() => setToast((cur) => (cur === m ? "" : cur)), 3600);
  }, []);

  const load = useCallback(async () => {
    if (!session) return;
    const tk = session.access_token;
    const [us, vn, rt, tr, pt, ad, pj, fl] = await Promise.allSettled([
      apiFetch<{ items: TeamUser[] }>("/v1/team", {}, tk),
      apiFetch<{ items: VanItem[] }>("/v1/vans", {}, tk),
      apiFetch<{ items: RouteItem[] }>("/v1/routes", {}, tk),
      apiFetch<{ items: TerritoryItem[] }>("/v1/territories", {}, tk),
      apiFetch<{ items: Party[] }>("/v1/parties", {}, tk),
      apiFetch<{ items: any[] }>("/v1/pjp/adherence", {}, tk),
      apiFetch<{ items: any[] }>("/v1/pjp/requests", {}, tk),
      apiFetch<{ flags: Record<string, boolean> }>("/v1/admin/feature-flags", {}, tk),
    ]);
    setLoadError(firstLoadError([us, vn, rt, tr, pt, ad, pj]));
    if (us.status === "fulfilled") setUsers(us.value.items || []);
    if (vn.status === "fulfilled") setVans(vn.value.items || []);
    if (rt.status === "fulfilled") setRoutes(rt.value.items || []);
    if (tr.status === "fulfilled") setTerritories(tr.value.items || []);
    if (pt.status === "fulfilled") setParties(pt.value.items || []);
    if (ad.status === "fulfilled") setAdherence(ad.value.items || []);
    if (pj.status === "fulfilled") setPjpReqs(pj.value.items || []);
    if (fl.status === "fulfilled") setFlags(fl.value.flags || {});
  }, [session]);

  useEffect(() => {
    if (!loading && !session) router.replace("/");
    else void load();
  }, [loading, session, router, load]);

  return (
    <AppShell
      title={canManage ? "Routes, Vans & Territories" : "Beat change requests"}
      subtitle={canManage ? "Manage delivery vans, godown mappings, route ownership, and recency-based stop sequences" : "Ask your manager to change a day's beat"}
    >
      <LoadErrorBanner message={loadError} onRetry={() => void load()} />
      {session && (
        <div className="space-y-6">
          {canManage && (<>
          <section className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
            <TeamAndFleetTab
              token={session.access_token}
              users={users}
              vans={vans}
              routes={routes}
              onRefresh={() => void load()}
              onToast={showToast}
            />
          </section>
          <section className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
            <RoutesTab
              token={session.access_token}
              routes={routes}
              territories={territories}
              parties={parties}
              onRefresh={() => void load()}
              onToast={showToast}
            />
          </section>
          </>)}

          {/* Beat Adherence Today */}
          {flags.pjp_adherence !== false && (
          <>
          {canManage && <section className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
            <h2 className="text-base font-semibold text-slate-900">Today&apos;s Beat Adherence (Planned vs. Visited)</h2>
            <p className="mb-3 text-xs text-slate-500">
              Compares route stop plans against actual 150m-verified outlet visits today.
            </p>
            {adherence.length === 0 ? (
              <p className="text-xs text-slate-400">No active routes configured yet.</p>
            ) : (
              <div className="overflow-x-auto">
                <table className="w-full text-left text-xs">
                  <thead>
                    <tr className="border-b border-slate-200 text-xs uppercase text-slate-500">
                      <th className="py-2 pr-3">Route</th>
                      <th className="py-2 pr-3">Rep</th>
                      <th className="py-2 pr-3">Planned</th>
                      <th className="py-2 pr-3">Visited</th>
                      <th className="py-2 pr-3">Missed</th>
                      <th className="py-2">Adherence</th>
                    </tr>
                  </thead>
                  <tbody>
                    {adherence.map((a) => (
                      <tr key={a.route_id} className="border-b border-slate-100">
                        <td className="py-2 pr-3 font-semibold text-brand-navy">{a.route_name}</td>
                        <td className="py-2 pr-3 text-slate-600">{a.rep_name}</td>
                        <td className="py-2 pr-3 font-mono">{a.planned_outlets}</td>
                        <td className="py-2 pr-3 font-mono text-emerald-700">{a.visited_outlets}</td>
                        <td className="py-2 pr-3 font-mono text-rose-700">{a.missed_outlets}</td>
                        <td className="tabular-nums py-2 font-bold text-brand-navy">{a.adherence_pct}%</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </section>}

          {/* PJP Approval Queue */}
          <section className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
            <h2 className="text-base font-semibold text-slate-900">PJP (Permanent Journey Plan) Requests</h2>
            <p className="mb-3 text-xs text-slate-500">
              Submit and approve date-specific beat changes or deviations.
            </p>
            <form
              onSubmit={async (e) => {
                e.preventDefault();
                if (!pjpArea.trim()) return;
                try {
                  await apiFetch(
                    "/v1/pjp/requests",
                    {
                      method: "POST",
                      body: JSON.stringify({
                        route_id: pjpRouteId,
                        journey_date: pjpDate,
                        planned_area: pjpArea.trim(),
                        reason: pjpReason.trim(),
                      }),
                    },
                    session.access_token
                  );
                  setPjpArea("");
                  setPjpReason("");
                  showToast("PJP request submitted");
                  void load();
                } catch (err) {
                  showToast(err instanceof Error ? err.message : "Failed to submit PJP");
                }
              }}
              className="mb-4 grid gap-2 rounded-xl border border-slate-200 bg-slate-50 p-3 sm:grid-cols-5"
            >
              <select
                value={pjpRouteId}
                onChange={(e) => setPjpRouteId(e.target.value)}
                className="rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs"
              >
                <option value="">Optional Route...</option>
                {routes.map((r) => (
                  <option key={r.id} value={r.id}>
                    {r.route_name}
                  </option>
                ))}
              </select>
              <input
                type="date"
                value={pjpDate}
                onChange={(e) => setPjpDate(e.target.value)}
                className="rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs"
              />
              <input
                value={pjpArea}
                onChange={(e) => setPjpArea(e.target.value)}
                placeholder="Planned Area / Market *"
                required
                className="rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs"
              />
              <input
                value={pjpReason}
                onChange={(e) => setPjpReason(e.target.value)}
                placeholder="Reason for beat change"
                className="rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs"
              />
              <button
                type="submit"
                className="btn-primary rounded-lg px-3 py-1.5 text-xs"
              >
                + Request PJP
              </button>
            </form>

            {pjpReqs.length === 0 ? (
              <p className="text-xs text-slate-400">No PJP requests yet.</p>
            ) : (
              <div className="overflow-x-auto">
                <table className="w-full text-left text-xs">
                  <thead>
                    <tr className="border-b border-slate-200 text-xs uppercase text-slate-500">
                      <th className="py-2 pr-3">Employee</th>
                      <th className="py-2 pr-3">Date &amp; Area</th>
                      <th className="py-2 pr-3">Reason</th>
                      <th className="py-2 pr-3">Status</th>
                      <th className="py-2 text-right">Decision</th>
                    </tr>
                  </thead>
                  <tbody>
                    {pjpReqs.map((p) => (
                      <tr key={p.id} className="border-b border-slate-100">
                        <td className="py-2 pr-3 font-semibold text-brand-navy">{p.employee_name}</td>
                        <td className="py-2 pr-3">
                          <span className="tabular-nums  text-slate-500">{String(p.journey_date).slice(0, 10)}</span> ·{" "}
                          {p.planned_area}
                        </td>
                        <td className="py-2 pr-3 text-slate-600">{p.reason || "—"}</td>
                        <td className="py-2 pr-3">
                          <span
                            className={`rounded-full px-2 py-0.5 text-[12px] font-bold ${
                              p.status === "PENDING"
                                ? "bg-amber-100 text-amber-800"
                                : p.status === "APPROVED"
                                  ? "bg-emerald-100 text-emerald-800"
                                  : "bg-rose-100 text-rose-800"
                            }`}
                          >
                            {p.status}
                          </span>
                        </td>
                        <td className="py-2 text-right">
                          {p.status === "PENDING" && (session.role === "ADMIN" || session.role === "SALES_MGR") ? (
                            <div className="inline-flex gap-1.5">
                              <button
                                type="button"
                                onClick={async () => {
                                  await apiFetch(
                                    `/v1/pjp/requests/${p.id}/decide`,
                                    { method: "POST", body: JSON.stringify({ action: "APPROVE" }) },
                                    session.access_token
                                  );
                                  showToast("PJP approved");
                                  void load();
                                }}
                                className="rounded-lg bg-teal-700 px-2.5 py-1 text-xs font-semibold text-white hover:bg-teal-800"
                              >
                                Approve
                              </button>
                              <button
                                type="button"
                                onClick={async () => {
                                  await apiFetch(
                                    `/v1/pjp/requests/${p.id}/decide`,
                                    { method: "POST", body: JSON.stringify({ action: "REJECT" }) },
                                    session.access_token
                                  );
                                  showToast("PJP rejected");
                                  void load();
                                }}
                                className="rounded-lg border border-rose-300 px-2.5 py-1 text-xs font-semibold text-rose-700 hover:bg-rose-50"
                              >
                                Reject
                              </button>
                            </div>
                          ) : (
                            <span className="text-xs text-slate-400">—</span>
                          )}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </section>
          </>
          )}
        </div>
      )}
      {toast && (
        <div className="fixed right-5 bottom-5 z-50 rounded-xl border border-teal-400 bg-brand-navy px-4 py-2.5 text-xs font-semibold text-white shadow-lg">
          {toast}
        </div>
      )}
    </AppShell>
  );
}
