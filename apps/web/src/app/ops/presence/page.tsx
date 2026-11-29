"use client";

import { useCallback, useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { AppShell } from "@/components/AppShell";
import {
  AuditEventRow,
  AuthLogRow,
  PresenceRow,
  PresenceTab,
  SessionLifecycleTab,
} from "@/components/ops/PresenceAndSessionTabs";
import { useAuth } from "@/lib/auth-context";
import { apiFetch } from "@/lib/api";

export default function OpsPresencePage() {
  const router = useRouter();
  const { session, loading } = useAuth();
  const [presence, setPresence] = useState<PresenceRow[]>([]);
  const [auditEvents, setAuditEvents] = useState<AuditEventRow[]>([]);
  const [authLogs, setAuthLogs] = useState<AuthLogRow[]>([]);
  const [toast, setToast] = useState("");

  const showToast = useCallback((m: string) => {
    setToast(m);
    setTimeout(() => setToast((cur) => (cur === m ? "" : cur)), 3600);
  }, []);

  const load = useCallback(async () => {
    if (!session) return;
    const tk = session.access_token;
    const [pr, au, al] = await Promise.allSettled([
      apiFetch<{ items: PresenceRow[] }>("/v1/presence", {}, tk),
      apiFetch<{ items: AuditEventRow[] }>("/v1/audit-events", {}, tk),
      apiFetch<{ items: AuthLogRow[] }>("/v1/auth/logs", {}, tk),
    ]);
    if (pr.status === "fulfilled") setPresence(pr.value.items || []);
    if (au.status === "fulfilled") setAuditEvents(au.value.items || []);
    if (al.status === "fulfilled") setAuthLogs(al.value.items || []);
  }, [session]);

  useEffect(() => {
    if (!loading && !session) router.replace("/");
    else void load();
  }, [loading, session, router, load]);

  return (
    <AppShell
      title="Presence, Shifts & Audit Logs"
      subtitle="Live field shift telemetry, device-bound sessions, and append-only audit trail"
    >
      {session && (
        <div className="space-y-6">
          <section className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
            <PresenceTab rows={presence} auditEvents={auditEvents} />
          </section>
          <section className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
            <SessionLifecycleTab authLogs={authLogs} onToast={showToast} />
          </section>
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
