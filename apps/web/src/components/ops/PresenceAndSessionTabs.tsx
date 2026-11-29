"use client";

import { useState } from "react";
import { Users, LogOut, Play, Square } from "lucide-react";
import { ApiError } from "@/lib/api";
import { useAuth } from "@/lib/auth-context";

export interface PresenceRow {
  user_id: string;
  full_name: string;
  role: string;
  session_state: string;
  shift_status: string;
  city_area: string;
}

export interface AuthLogRow {
  id: number;
  action: string;
  pending_wal_count: number;
  detail: string;
  created_at: string;
}

export interface AuditEventRow {
  id: number;
  event_type: string;
  entity_type: string;
  entity_id: string;
  created_at: string;
}

export function PresenceTab({
  rows,
  auditEvents,
}: {
  rows: PresenceRow[];
  auditEvents: AuditEventRow[];
}) {
  return (
    <div className="space-y-5">
      <div className="space-y-3">
        <div className="flex items-center gap-2 text-sm font-bold text-[#0f2744]">
          <Users className="h-4 w-4 text-teal-700" /> Live Session &amp; Field Shift Presence ({rows.length})
        </div>
        <div className="overflow-x-auto rounded-xl border border-slate-200 bg-white">
          <table className="w-full text-left text-xs">
            <thead className="bg-slate-50 text-slate-500">
              <tr>
                <th className="px-3 py-2.5">User</th>
                <th className="px-3 py-2.5">Role</th>
                <th className="px-3 py-2.5">Session</th>
                <th className="px-3 py-2.5">Shift</th>
                <th className="px-3 py-2.5">Territory</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100">
              {rows.map((r) => (
                <tr key={r.user_id}>
                  <td className="px-3 py-2 font-semibold">{r.full_name}</td>
                  <td className="px-3 py-2 font-mono">{r.role}</td>
                  <td className="px-3 py-2">
                    <span
                      className={`rounded-full px-2 py-0.5 text-[11px] font-semibold ${
                        r.session_state === "LOGGED_IN"
                          ? "bg-emerald-50 text-emerald-700"
                          : "bg-slate-100 text-slate-600"
                      }`}
                    >
                      {r.session_state}
                    </span>
                  </td>
                  <td className="px-3 py-2 font-mono text-[11px]">{r.shift_status}</td>
                  <td className="px-3 py-2 text-slate-600">{r.city_area || "—"}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>

      <div className="rounded-xl border border-slate-200 bg-slate-50 p-4 text-xs">
        <h4 className="mb-2 font-bold text-[#0f2744]">Recent Append-Only Audit Events ({auditEvents.length})</h4>
        <div className="max-h-48 space-y-1.5 overflow-y-auto font-mono text-[11px]">
          {auditEvents.map((ev) => (
            <div key={ev.id} className="flex justify-between rounded bg-white px-2.5 py-1.5 border border-slate-100">
              <span>{ev.event_type} · {ev.entity_type} ({ev.entity_id.slice(0, 12)})</span>
              <span className="text-slate-400">{ev.created_at.slice(0, 19)}</span>
            </div>
          ))}
        </div>
      </div>
    </div>
  );
}

export function SessionLifecycleTab({
  authLogs,
  onToast,
}: {
  authLogs: AuthLogRow[];
  onToast: (m: string) => void;
}) {
  const { session, shiftActive, startShift, endShift, logout } = useAuth();
  const [city, setCity] = useState("Bengaluru");
  const [area, setArea] = useState("Indiranagar East");
  const [simPendingWal, setSimPendingWal] = useState(0);
  const [walWarned, setWalWarned] = useState(false);

  async function handleLogout(force = false) {
    try {
      await logout(simPendingWal, force);
      setWalWarned(false);
      onToast("Session revoked & open shift closed.");
    } catch (err) {
      if (err instanceof ApiError && err.status === 409) {
        setWalWarned(true);
        onToast("WAL Guard triggered: click Confirm Logout to revoke session anyway.");
        return;
      }
      onToast(err instanceof Error ? err.message : "Logout failed");
    }
  }

  return (
    <div className="grid gap-4 md:grid-cols-2">
      <div className="space-y-3 rounded-xl border border-slate-200 bg-white p-4 text-xs">
        <h4 className="font-bold text-[#0f2744]">Shift Check-In / Check-Out (Separated from Login)</h4>
        <div className="grid gap-2 sm:grid-cols-2">
          <input
            value={city}
            onChange={(e) => setCity(e.target.value)}
            className="rounded-lg border border-slate-300 px-3 py-1.5"
            placeholder="City"
          />
          <input
            value={area}
            onChange={(e) => setArea(e.target.value)}
            className="rounded-lg border border-slate-300 px-3 py-1.5"
            placeholder="Area"
          />
        </div>
        <div className="flex gap-2">
          <button
            onClick={async () => {
              await startShift(city, area);
              onToast("Started active shift.");
            }}
            className="inline-flex items-center gap-1 rounded-lg bg-teal-700 px-3 py-1.5 font-semibold text-white"
          >
            <Play className="h-3.5 w-3.5" /> Start Shift
          </button>
          <button
            onClick={async () => {
              await endShift();
              onToast("Ended active shift.");
            }}
            className="inline-flex items-center gap-1 rounded-lg border border-slate-300 px-3 py-1.5 font-semibold"
          >
            <Square className="h-3.5 w-3.5" /> End Shift
          </button>
          <span className="ml-auto self-center font-mono text-[11px]">
            {shiftActive ? "SHIFT_ACTIVE" : "SHIFT_ENDED"}
          </span>
        </div>
      </div>

      <div className="space-y-3 rounded-xl border border-slate-200 bg-white p-4 text-xs">
        <h4 className="font-bold text-[#0f2744]">
          Explicit Logout &amp; Unsynced WAL Guard ({session?.full_name})
        </h4>
        <select
          value={simPendingWal}
          onChange={(e) => {
            setSimPendingWal(Number(e.target.value));
            setWalWarned(false);
          }}
          className="w-full rounded-lg border border-slate-300 px-3 py-1.5"
        >
          <option value={0}>0 Pending WAL Items (Clean Logout)</option>
          <option value={2}>2 Pending WAL Items (Triggers 409 Warning)</option>
        </select>

        {walWarned && (
          <div className="rounded-lg border border-amber-300 bg-amber-50 p-2.5 font-semibold text-amber-900">
            Warning: {simPendingWal} unsynced WAL items pending. Confirm logout to revoke token while preserving local WAL.
          </div>
        )}

        <div className="flex gap-2">
          <button
            onClick={() => handleLogout(false)}
            className="inline-flex items-center gap-1 rounded-lg bg-rose-700 px-3 py-1.5 font-semibold text-white"
          >
            <LogOut className="h-3.5 w-3.5" /> Logout (Revoke Session)
          </button>
          {walWarned && (
            <button
              onClick={() => handleLogout(true)}
              className="rounded-lg border border-rose-600 px-3 py-1.5 font-semibold text-rose-700"
            >
              Force Confirm Logout
            </button>
          )}
        </div>
      </div>

      <div className="md:col-span-2 rounded-xl border border-slate-200 bg-white p-4 text-xs">
        <h4 className="mb-2 font-bold text-[#0f2744]">Session &amp; Shift Audit Feed (auth_login_logs · {authLogs.length})</h4>
        <div className="max-h-44 space-y-1.5 overflow-y-auto font-mono text-[11px]">
          {authLogs.map((l) => (
            <div key={l.id} className="flex justify-between rounded border border-slate-100 bg-slate-50 px-2.5 py-1.5">
              <span><strong>{l.action}</strong> — {l.detail} (WAL: {l.pending_wal_count})</span>
              <span className="text-slate-400">{l.created_at.slice(0, 19)}</span>
            </div>
          ))}
        </div>
      </div>
    </div>
  );
}
