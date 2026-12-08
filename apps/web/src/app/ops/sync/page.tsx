"use client";

import { useCallback, useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { AppShell } from "@/components/AppShell";
import { SyncCenterTab, SyncHaltState } from "@/components/ops/SyncAndAiTabs";
import { TallyAddonSection } from "@/components/ops/TallyAddonSection";
import { HistoryImportSection } from "@/components/field/V1Sections";
import { useAuth } from "@/lib/auth-context";
import { firstLoadError, LoadErrorBanner } from "@/components/LoadErrorBanner";
import { apiFetch, SyncConflict, SyncDLQItem, Watermark } from "@/lib/api";

export default function OpsSyncPage() {
  const router = useRouter();
  const { session, loading } = useAuth();
  const [conflicts, setConflicts] = useState<SyncConflict[]>([]);
  const [dlq, setDlq] = useState<SyncDLQItem[]>([]);
  const [watermarks, setWatermarks] = useState<Watermark[]>([]);
  const [haltState, setHaltState] = useState<SyncHaltState>({
    sync_halted: false,
    open_conflicts_count: 0,
    failed_dlq_count: 0,
  });
  const [toast, setToast] = useState("");
  const [loadError, setLoadError] = useState("");

  const showToast = useCallback((m: string) => {
    setToast(m);
    setTimeout(() => setToast((cur) => (cur === m ? "" : cur)), 3600);
  }, []);

  const load = useCallback(async () => {
    if (!session) return;
    const tk = session.access_token;
    const [cf, dq, wm] = await Promise.allSettled([
      apiFetch<{ items: SyncConflict[] }>("/v1/sync/conflicts", {}, tk),
      apiFetch<{ items: SyncDLQItem[] }>("/v1/sync/dlq", {}, tk),
      apiFetch<
        {
          items: Watermark[];
        } & SyncHaltState
      >("/v1/sync/watermarks", {}, tk),
    ]);
    setLoadError(firstLoadError([cf, dq, wm]));
    if (cf.status === "fulfilled") setConflicts(cf.value.items || []);
    if (dq.status === "fulfilled") setDlq(dq.value.items || []);
    if (wm.status === "fulfilled") {
      setWatermarks(wm.value.items || []);
      setHaltState({
        sync_halted: Boolean(wm.value.sync_halted),
        halt_code: wm.value.halt_code,
        halt_reason: wm.value.halt_reason,
        halt_source: wm.value.halt_source,
        sync_halted_at: wm.value.sync_halted_at,
        open_conflicts_count: wm.value.open_conflicts_count ?? 0,
        failed_dlq_count: wm.value.failed_dlq_count ?? 0,
      });
    }
  }, [session]);

  useEffect(() => {
    if (!loading && !session) router.replace("/");
    else void load();
  }, [loading, session, router, load]);

  return (
    <AppShell
      title="Tally sync"
      subtitle="Resolve mismatches with Tally, retry failed syncs, and pause or resume syncing"
    >
      <LoadErrorBanner message={loadError} onRetry={() => void load()} />
      {session && (
        <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
          <SyncCenterTab
            token={session.access_token}
            conflicts={conflicts}
            dlq={dlq}
            watermarks={watermarks}
            haltState={haltState}
            onRefresh={() => void load()}
            onToast={showToast}
          />
        </div>
      )}
      {session && (
        <div className="mt-4">
          <TallyAddonSection token={session.access_token} workspaceCode={session.workspace_code} onToast={showToast} />
        </div>
      )}
      {session && ["ADMIN", "ACCOUNTANT"].includes(session.role) && (
        <div className="mt-4">
          <HistoryImportSection token={session.access_token} role={session.role} toast={showToast} />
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
