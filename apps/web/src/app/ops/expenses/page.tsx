"use client";

import { useCallback, useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { AppShell } from "@/components/AppShell";
import { useAuth } from "@/lib/auth-context";
import { apiFetch, fmtINR } from "@/lib/api";

export default function OpsExpensesPage() {
  const router = useRouter();
  const { session, loading } = useAuth();
  const [items, setItems] = useState<any[]>([]);
  const [category, setCategory] = useState("PETROL");
  const [travelMode, setTravelMode] = useState("BIKE");
  const [amount, setAmount] = useState("");
  const [distanceKm, setDistanceKm] = useState("");
  const [odoStart, setOdoStart] = useState("");
  const [odoEnd, setOdoEnd] = useState("");
  const [notes, setNotes] = useState("");
  const [toast, setToast] = useState("");

  const showToast = useCallback((m: string) => {
    setToast(m);
    setTimeout(() => setToast((cur) => (cur === m ? "" : cur)), 3600);
  }, []);

  const load = useCallback(async () => {
    if (!session) return;
    try {
      const res = await apiFetch<{ items: any[] }>("/v1/expenses", {}, session.access_token);
      setItems(res.items || []);
    } catch { /* ignore */ }
  }, [session]);

  useEffect(() => {
    if (!loading && !session) router.replace("/");
    else void load();
  }, [loading, session, router, load]);

  const canDecide =
    session?.role === "ADMIN" || session?.role === "SALES_MGR" || session?.role === "ACCOUNTANT";

  return (
    <AppShell
      title="Conveyance & Field Expense Claims"
      subtitle="Submit fuel, daily allowance, and odometer-backed conveyance claims with manager approval"
    >
      {session && (
        <div className="space-y-6">
          <form
            onSubmit={async (e) => {
              e.preventDefault();
              if (!Number(amount)) return;
              try {
                await apiFetch(
                  "/v1/expenses",
                  {
                    method: "POST",
                    body: JSON.stringify({
                      category,
                      travel_mode: travelMode,
                      amount: Number(amount),
                      distance_km: distanceKm ? Number(distanceKm) : null,
                      odometer_start_km: odoStart ? Number(odoStart) : null,
                      odometer_end_km: odoEnd ? Number(odoEnd) : null,
                      notes: notes.trim(),
                    }),
                  },
                  session.access_token
                );
                setAmount("");
                setDistanceKm("");
                setOdoStart("");
                setOdoEnd("");
                setNotes("");
                showToast("Expense claim submitted");
                void load();
              } catch (err) {
                showToast(err instanceof Error ? err.message : "Failed to submit claim");
              }
            }}
            className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs"
          >
            <h2 className="text-sm font-bold text-[#0f2744]">Submit Expense / Conveyance Claim</h2>
            <div className="mt-3 grid gap-3 sm:grid-cols-4">
              <select
                value={category}
                onChange={(e) => setCategory(e.target.value)}
                className="rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs"
              >
                <option value="PETROL">Fuel / Petrol</option>
                <option value="DA">Daily Allowance (DA)</option>
                <option value="FOOD">Meals</option>
                <option value="LODGING">Lodging</option>
                <option value="TOLL">Toll / Parking</option>
                <option value="OTHER">Other</option>
              </select>
              <select
                value={travelMode}
                onChange={(e) => setTravelMode(e.target.value)}
                className="rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs"
              >
                <option value="BIKE">Two-Wheeler (Bike)</option>
                <option value="CAR">Car / Van</option>
                <option value="PUBLIC">Public Transport</option>
              </select>
              <input
                type="number"
                step="0.01"
                required
                value={amount}
                onChange={(e) => setAmount(e.target.value)}
                placeholder="Amount ₹ *"
                className="rounded-lg border border-slate-300 px-3 py-2 text-xs"
              />
              <input
                type="number"
                step="0.1"
                value={distanceKm}
                onChange={(e) => setDistanceKm(e.target.value)}
                placeholder="Distance (km)"
                className="rounded-lg border border-slate-300 px-3 py-2 text-xs"
              />
              <input
                type="number"
                step="0.1"
                value={odoStart}
                onChange={(e) => setOdoStart(e.target.value)}
                placeholder="Odometer Start (km)"
                className="rounded-lg border border-slate-300 px-3 py-2 text-xs"
              />
              <input
                type="number"
                step="0.1"
                value={odoEnd}
                onChange={(e) => setOdoEnd(e.target.value)}
                placeholder="Odometer End (km)"
                className="rounded-lg border border-slate-300 px-3 py-2 text-xs"
              />
              <input
                value={notes}
                onChange={(e) => setNotes(e.target.value)}
                placeholder="Notes (route, bill ref)"
                className="rounded-lg border border-slate-300 px-3 py-2 text-xs sm:col-span-2"
              />
            </div>
            <div className="mt-3 flex justify-end">
              <button
                type="submit"
                className="rounded-xl bg-[#0f2744] px-4 py-2 text-xs font-semibold text-white hover:bg-slate-800"
              >
                + Submit Claim
              </button>
            </div>
          </form>

          <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
            <h2 className="mb-3 text-sm font-bold text-[#0f2744]">Expense &amp; Conveyance Queue ({items.length})</h2>
            {items.length === 0 ? (
              <p className="text-xs text-slate-400">No expense claims yet.</p>
            ) : (
              <div className="overflow-x-auto">
                <table className="w-full text-left text-xs">
                  <thead>
                    <tr className="border-b border-slate-200 text-[11px] uppercase text-slate-500">
                      <th className="py-2 pr-3">Employee</th>
                      <th className="py-2 pr-3">Date &amp; Category</th>
                      <th className="py-2 pr-3">Travel / Odometer</th>
                      <th className="py-2 pr-3">Amount</th>
                      <th className="py-2 pr-3">Status</th>
                      <th className="py-2 text-right">Action</th>
                    </tr>
                  </thead>
                  <tbody>
                    {items.map((e) => (
                      <tr key={e.id} className="border-b border-slate-100">
                        <td className="py-2.5 pr-3 font-semibold text-[#0f2744]">{e.employee_name}</td>
                        <td className="py-2.5 pr-3">
                          <span className="font-mono text-slate-500">{String(e.expense_date).slice(0, 10)}</span> · {e.category}
                        </td>
                        <td className="py-2.5 pr-3 text-slate-600">
                          {e.travel_mode}
                          {e.distance_km != null ? ` · ${e.distance_km} km` : ""}
                          {e.odometer_start_km != null && e.odometer_end_km != null
                            ? ` (Odo ${e.odometer_start_km}→${e.odometer_end_km})`
                            : ""}
                        </td>
                        <td className="py-2.5 pr-3 font-mono font-bold text-[#0f2744]">{fmtINR(e.amount)}</td>
                        <td className="py-2.5 pr-3">
                          <span
                            className={`rounded-full px-2 py-0.5 text-[10px] font-bold ${
                              e.approval_state === "APPROVED"
                                ? "bg-emerald-100 text-emerald-800"
                                : e.approval_state === "REJECTED"
                                  ? "bg-rose-100 text-rose-800"
                                  : "bg-amber-100 text-amber-800"
                            }`}
                          >
                            {e.approval_state}
                          </span>
                        </td>
                        <td className="py-2.5 text-right">
                          {canDecide && e.approval_state === "PENDING_APPROVAL" ? (
                            <div className="inline-flex gap-1.5">
                              <button
                                type="button"
                                onClick={async () => {
                                  await apiFetch(`/v1/expenses/${e.id}/decide`, { method: "POST", body: JSON.stringify({ action: "APPROVE" }) }, session.access_token);
                                  showToast("Expense approved");
                                  void load();
                                }}
                                className="rounded-lg bg-emerald-600 px-2.5 py-1 text-[11px] font-semibold text-white hover:bg-emerald-700"
                              >
                                Approve
                              </button>
                              <button
                                type="button"
                                onClick={async () => {
                                  await apiFetch(`/v1/expenses/${e.id}/decide`, { method: "POST", body: JSON.stringify({ action: "REJECT" }) }, session.access_token);
                                  showToast("Expense rejected");
                                  void load();
                                }}
                                className="rounded-lg border border-rose-300 px-2.5 py-1 text-[11px] font-semibold text-rose-700 hover:bg-rose-50"
                              >
                                Reject
                              </button>
                            </div>
                          ) : (
                            <span className="text-[11px] text-slate-400">{e.notes || "—"}</span>
                          )}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </div>
        </div>
      )}
      {toast && (
        <div className="fixed right-5 bottom-5 z-50 rounded-xl border border-teal-400 bg-[#0f2744] px-4 py-2.5 text-xs font-semibold text-white shadow-lg">
          {toast}
        </div>
      )}
    </AppShell>
  );
}
