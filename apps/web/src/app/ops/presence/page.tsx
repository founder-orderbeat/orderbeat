"use client";

import { useCallback, useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { AlertTriangle, CheckCircle2, RefreshCw } from "lucide-react";
import { AppShell } from "@/components/AppShell";
import {
  AuditEventRow,
  AuthLogRow,
  PresenceRow,
  PresenceTab,
  SessionLifecycleTab,
} from "@/components/ops/PresenceAndSessionTabs";
import { LiveFieldMap, MapOutletPin, MapRepPin, MapTrailPoint } from "@/components/ops/LiveFieldMap";
import { useAuth } from "@/lib/auth-context";
import { firstLoadError, LoadErrorBanner } from "@/components/LoadErrorBanner";
import { apiFetch } from "@/lib/api";

export default function OpsPresencePage() {
  const router = useRouter();
  const { session, loading } = useAuth();
  const [presence, setPresence] = useState<PresenceRow[]>([]);
  const [loadError, setLoadError] = useState("");
  const [auditEvents, setAuditEvents] = useState<AuditEventRow[]>([]);
  const [authLogs, setAuthLogs] = useState<AuthLogRow[]>([]);
  const [mapReps, setMapReps] = useState<MapRepPin[]>([]);
  const [mapOutlets, setMapOutlets] = useState<MapOutletPin[]>([]);
  const [mapTrail, setMapTrail] = useState<MapTrailPoint[]>([]);
  const [flags, setFlags] = useState<Record<string, boolean>>({});
  const [toast, setToast] = useState("");

  const showToast = useCallback((m: string) => {
    setToast(m);
    setTimeout(() => setToast((cur) => (cur === m ? "" : cur)), 3600);
  }, []);

  const load = useCallback(async () => {
    if (!session) return;
    const tk = session.access_token;
    // Sign-in logs are for admins only (the API refuses sales managers).
    const isAdmin = session.role === "ADMIN";
    const [pr, au, al, mp, fl] = await Promise.allSettled([
      apiFetch<{ items: PresenceRow[] }>("/v1/presence", {}, tk),
      apiFetch<{ items: AuditEventRow[] }>("/v1/audit-events", {}, tk),
      isAdmin ? apiFetch<{ items: AuthLogRow[] }>("/v1/auth/logs", {}, tk) : Promise.resolve({ items: [] as AuthLogRow[] }),
      apiFetch<{ reps: MapRepPin[]; outlets: MapOutletPin[]; trail: MapTrailPoint[] }>("/v1/presence/map", {}, tk),
      apiFetch<{ flags: Record<string, boolean> }>("/v1/admin/feature-flags", {}, tk),
    ]);
    setLoadError(firstLoadError([pr, au, al, mp]));
    if (pr.status === "fulfilled") setPresence(pr.value.items || []);
    if (au.status === "fulfilled") setAuditEvents(au.value.items || []);
    if (al.status === "fulfilled") setAuthLogs(al.value.items || []);
    if (mp.status === "fulfilled") {
      setMapReps(mp.value.reps || []);
      setMapOutlets(mp.value.outlets || []);
      setMapTrail(mp.value.trail || []);
    }
    if (fl.status === "fulfilled") setFlags(fl.value.flags || {});
  }, [session]);

  useEffect(() => {
    if (!loading && !session) router.replace("/");
    else void load();
  }, [loading, session, router, load]);

  const complianceAlerts = mapReps.filter(
    (r) => !r.gps_enabled || r.mock_location_detected || Boolean(r.compliance_issue)
  );

  return (
    <AppShell
      title="Presence & live map"
      subtitle="Live field locations, 150m geofence compliance alerts, device sessions, and audit trail"
      actions={
        <button
          onClick={() => void load()}
          className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs"
        >
          <RefreshCw className="h-3.5 w-3.5" /> Refresh
        </button>
      }
    >
      <LoadErrorBanner message={loadError} onRetry={() => void load()} />
      {session && (
        <div className="space-y-6">
          {/* GPS & App Compliance Alerts */}
          {flags.live_map_compliance !== false && (
          <>
          <section className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-2">
                {complianceAlerts.length > 0 ? (
                  <AlertTriangle className="h-4 w-4 text-rose-600" />
                ) : (
                  <CheckCircle2 className="h-4 w-4 text-emerald-600" />
                )}
                <h2 className="text-base font-semibold text-slate-900">
                  GPS &amp; App Compliance Status
                </h2>
              </div>
              <span
                className={`rounded-full px-3 py-1 text-xs font-bold ${
                  complianceAlerts.length > 0
                    ? "bg-rose-100 text-rose-800"
                    : "bg-emerald-100 text-emerald-800"
                }`}
              >
                {complianceAlerts.length > 0
                  ? `${complianceAlerts.length} Compliance Alert(s)`
                  : "All Active Devices Compliant"}
              </span>
            </div>
            {complianceAlerts.length > 0 && (
              <div className="mt-3 grid gap-2 sm:grid-cols-2 lg:grid-cols-3">
                {complianceAlerts.map((a) => (
                  <div
                    key={a.user_id}
                    className="rounded-xl border border-rose-200 bg-rose-50 px-3.5 py-2.5 text-xs"
                  >
                    <div className="font-bold text-rose-900">
                      {a.full_name} <span className="font-mono text-[12px]">({a.role})</span>
                    </div>
                    <div className="mt-0.5 text-rose-700">
                      {a.mock_location_detected
                        ? "Mock Location / Spoofing Detected"
                        : !a.gps_enabled
                          ? "GPS / Location Turned Off"
                          : a.compliance_issue}
                      {a.battery_pct != null ? ` · Battery ${a.battery_pct}%` : ""}
                    </div>
                  </div>
                ))}
              </div>
            )}
          </section>

          {/* Live OpenStreetMap */}
          <section className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
            <LiveFieldMap reps={mapReps} outlets={mapOutlets} trail={mapTrail} />
          </section>
          </>
          )}

          <section className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
            <PresenceTab rows={presence} auditEvents={auditEvents} />
          </section>
          {session.role === "ADMIN" && (
            <section className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
              <SessionLifecycleTab authLogs={authLogs} onToast={showToast} />
            </section>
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
