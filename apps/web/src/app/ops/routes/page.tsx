"use client";

import { useCallback, useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { AppShell } from "@/components/AppShell";
import { RouteItem, TeamAndFleetTab, TeamUser, VanItem } from "@/components/ops/TeamAndFleetTab";
import { RoutesTab, TerritoryItem } from "@/components/ops/RoutesAndAnalyticsTab";
import { useAuth } from "@/lib/auth-context";
import { apiFetch, Party } from "@/lib/api";

export default function OpsRoutesPage() {
  const router = useRouter();
  const { session, loading } = useAuth();
  const [users, setUsers] = useState<TeamUser[]>([]);
  const [vans, setVans] = useState<VanItem[]>([]);
  const [routes, setRoutes] = useState<RouteItem[]>([]);
  const [territories, setTerritories] = useState<TerritoryItem[]>([]);
  const [parties, setParties] = useState<Party[]>([]);
  const [toast, setToast] = useState("");

  const showToast = useCallback((m: string) => {
    setToast(m);
    setTimeout(() => setToast((cur) => (cur === m ? "" : cur)), 3600);
  }, []);

  const load = useCallback(async () => {
    if (!session) return;
    const tk = session.access_token;
    const [us, vn, rt, tr, pt] = await Promise.allSettled([
      apiFetch<{ items: TeamUser[] }>("/v1/admin/users", {}, tk),
      apiFetch<{ items: VanItem[] }>("/v1/vans", {}, tk),
      apiFetch<{ items: RouteItem[] }>("/v1/routes", {}, tk),
      apiFetch<{ items: TerritoryItem[] }>("/v1/territories", {}, tk),
      apiFetch<{ items: Party[] }>("/v1/parties", {}, tk),
    ]);
    if (us.status === "fulfilled") setUsers(us.value.items || []);
    if (vn.status === "fulfilled") setVans(vn.value.items || []);
    if (rt.status === "fulfilled") setRoutes(rt.value.items || []);
    if (tr.status === "fulfilled") setTerritories(tr.value.items || []);
    if (pt.status === "fulfilled") setParties(pt.value.items || []);
  }, [session]);

  useEffect(() => {
    if (!loading && !session) router.replace("/");
    else void load();
  }, [loading, session, router, load]);

  return (
    <AppShell
      title="Routes, Fleet & Territory Mind-Map"
      subtitle="Manage delivery vans, godown mappings, route ownership, and recency-based stop sequences"
    >
      {session && (
        <div className="space-y-6">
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
