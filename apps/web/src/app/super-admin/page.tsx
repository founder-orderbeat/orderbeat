"use client";

import { useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import {
  Building2,
  Crown,
  Key,
  Plus,
  RefreshCw,
  ShieldAlert,
  Sparkles,
  CheckCircle2,
} from "lucide-react";
import { AppShell } from "@/components/AppShell";
import { useAuth } from "@/lib/auth-context";
import { apiFetch } from "@/lib/api";

interface PlatformTenantRow {
  id: string;
  workspace_code: string;
  legal_name: string;
  fy_label: string;
  is_read_only: boolean;
  retailer_portal_enabled: boolean;
  ai_credit_balance: number;
  license_status: string;
  active_users_count: number;
  committed_vouchers_count: number;
  plan_tier: string;
  deployment_mode: string;
  max_active_users: number;
  license_expires_at?: string;
  is_platform_hq?: boolean;
}

export default function SuperAdminPage() {
  const router = useRouter();
  const { session, loading } = useAuth();
  const [tenants, setTenants] = useState<PlatformTenantRow[]>([]);
  const [search, setSearch] = useState("");
  const [busy, setBusy] = useState(false);
  const [toast, setToast] = useState("");
  const [mintedLicense, setMintedLicense] = useState<{
    workspace: string;
    token: string;
    expires_at?: string;
  } | null>(null);

  // Onboard new tenant state
  const [wsCode, setWsCode] = useState("");
  const [legalName, setLegalName] = useState("");
  const [adminName, setAdminName] = useState("");
  const [adminPhone, setAdminPhone] = useState("+91-");
  const [adminEmail, setAdminEmail] = useState("");
  const [planTier, setPlanTier] = useState("GROWTH");
  const [deployMode, setDeployMode] = useState("SAAS");
  const [maxSeats, setMaxSeats] = useState(25);
  const [credits, setCredits] = useState(1500);

  const showToast = useCallback((m: string) => {
    setToast(m);
    setTimeout(() => setToast((cur) => (cur === m ? "" : cur)), 4000);
  }, []);

  const loadTenants = useCallback(async () => {
    if (!session || session.role !== "SUPER_ADMIN") return;
    setBusy(true);
    try {
      const res = await apiFetch<{ items: PlatformTenantRow[] }>(
        "/v1/super-admin/tenants",
        {},
        session.access_token
      );
      setTenants(res.items || []);
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Failed to load tenants");
    } finally {
      setBusy(false);
    }
  }, [session, showToast]);

  useEffect(() => {
    if (!loading && !session) router.replace("/");
    else void loadTenants();
  }, [loading, session, router, loadTenants]);

  async function onboardTenant(e: React.FormEvent) {
    e.preventDefault();
    if (!session) return;
    try {
      const res = await apiFetch<{
        company_id: string;
        workspace_code: string;
        license_token?: string;
      }>(
        "/v1/super-admin/tenants",
        {
          method: "POST",
          body: JSON.stringify({
            workspace_code: wsCode,
            legal_name: legalName,
            admin_name: adminName,
            admin_phone: adminPhone,
            admin_email: adminEmail.trim() || undefined,
            plan_tier: planTier,
            deployment_mode: deployMode,
            max_active_users: Number(maxSeats),
            ai_credit_balance: Number(credits),
          }),
        },
        session.access_token
      );
      showToast(`Onboarded tenant ${res.workspace_code}.`);
      if (res.license_token) {
        setMintedLicense({
          workspace: res.workspace_code,
          token: res.license_token,
        });
      }
      setWsCode("");
      setLegalName("");
      setAdminName("");
      setAdminPhone("+91-");
      setAdminEmail("");
      void loadTenants();
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Could not create tenant");
    }
  }

  async function patchTenant(
    companyId: string,
    patch: {
      retailer_portal_enabled?: boolean;
      is_read_only?: boolean;
      license_status?: string;
      add_ai_credits?: number;
    },
    msg: string
  ) {
    if (!session) return;
    try {
      await apiFetch(
        "/v1/super-admin/tenants",
        {
          method: "PATCH",
          body: JSON.stringify({ company_id: companyId, ...patch }),
        },
        session.access_token
      );
      showToast(msg);
      void loadTenants();
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Tenant update failed");
    }
  }

  async function issueLicense(t: PlatformTenantRow) {
    if (!session) return;
    try {
      const res = await apiFetch<{
        license_id: string;
        token: string;
        expires_at: string;
      }>(
        `/v1/super-admin/tenants/${t.id}/license`,
        {
          method: "POST",
          body: JSON.stringify({
            deployment_mode: t.deployment_mode || "SAAS",
            plan_tier: t.plan_tier || "ENTERPRISE",
            max_active_users: t.max_active_users || 25,
            validity_days: 365,
          }),
        },
        session.access_token
      );
      setMintedLicense({
        workspace: t.workspace_code,
        token: res.token,
        expires_at: res.expires_at,
      });
      showToast(`Issued 365-day Ed25519 license ${res.license_id} for ${t.workspace_code}.`);
      void loadTenants();
    } catch (err) {
      showToast(err instanceof Error ? err.message : "License issuance failed");
    }
  }

  const customerTenants = tenants.filter((t) => !t.is_platform_hq);
  const filteredTenants = tenants.filter(
    (t) =>
      !search.trim() ||
      t.legal_name.toLowerCase().includes(search.toLowerCase()) ||
      t.workspace_code.toLowerCase().includes(search.toLowerCase())
  );

  async function resetDemo() {
    if (!session) return;
    setBusy(true);
    try {
      const res = await apiFetch<{ loaded: Record<string, number> }>(
        "/v1/super-admin/demo/reset",
        { method: "POST" },
        session.access_token
      );
      const l = res.loaded || {};
      showToast(`Demo rebuilt: ${l.customers ?? 0} customers, ${l.orders ?? 0} orders, ${l.receipts ?? 0} payments.`);
      void loadTenants();
    } catch (e) {
      showToast(e instanceof Error ? e.message : "Demo reset failed");
    } finally {
      setBusy(false);
    }
  }

  return (
    <AppShell
      title="Onboard tenants"
      subtitle="Vendor Super-Admin console to onboard distributor tenants, toggle read-only freeze, top up AI credits & issue Ed25519 licenses"
      actions={
        <button
          onClick={() => void loadTenants()}
          className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs"
        >
          <RefreshCw className={`h-3.5 w-3.5 ${busy ? "animate-spin" : ""}`} /> Refresh
        </button>
      }
    >
      {session && session.role !== "SUPER_ADMIN" ? (
        <div className="rounded-2xl border border-rose-200 bg-rose-50 p-6 text-sm text-rose-900">
          <div className="flex items-center gap-2 font-bold">
            <ShieldAlert className="h-5 w-5" /> Restricted to OrderBeat Platform Operators
          </div>
          <p className="mt-2 text-xs">
            Your account ({session.role} · {session.workspace_code}) is scoped to a single distributor tenant. Sign in with the platform operator workspace (<span className="font-mono font-bold">QS-PLATFORM</span>) to manage multi-tenant provisioning.
          </p>
        </div>
      ) : (
        <div className="space-y-6">
          {/* Platform KPI Summary */}
          <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
            <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
              <div className="text-xs font-medium text-slate-500">Customer Tenants</div>
              <div className="tabular-nums mt-2 text-2xl font-bold text-brand-navy">
                {customerTenants.length}
              </div>
              <div className="mt-1 text-xs text-slate-400">
                {customerTenants.filter((t) => !t.is_read_only).length} active ·{" "}
                {customerTenants.filter((t) => t.is_read_only).length} frozen/read-only
              </div>
            </div>
            <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
              <div className="text-xs font-medium text-slate-500">Total Active Seats</div>
              <div className="tabular-nums mt-2 text-2xl font-bold text-teal-700">
                {customerTenants.reduce((acc, t) => acc + (t.active_users_count || 0), 0)}
              </div>
              <div className="mt-1 text-xs text-slate-400">Across distributor workspaces</div>
            </div>
            <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
              <div className="text-xs font-medium text-slate-500">Committed Vouchers</div>
              <div className="tabular-nums mt-2 text-2xl font-bold text-teal-700">
                {customerTenants.reduce((acc, t) => acc + (t.committed_vouchers_count || 0), 0)}
              </div>
              <div className="mt-1 text-xs text-slate-400">Platform-wide Tally sync ledger</div>
            </div>
            <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
              <div className="text-xs font-medium text-slate-500">Allocated AI Credits</div>
              <div className="tabular-nums mt-2 text-2xl font-bold text-amber-700">
                {customerTenants.reduce((acc, t) => acc + (t.ai_credit_balance || 0), 0)}
              </div>
              <div className="mt-1 text-xs text-slate-400">Managed multi-LLM quota</div>
            </div>
          </div>

          {mintedLicense && (
            <div className="rounded-2xl border border-teal-300 bg-teal-50 p-4 text-xs text-teal-950">
              <div className="flex items-center justify-between">
                <span className="flex items-center gap-1.5 font-bold">
                  <CheckCircle2 className="h-4 w-4 text-teal-700" /> Signed qsl1 License Token for{" "}
                  {mintedLicense.workspace}
                </span>
                <button
                  onClick={() => setMintedLicense(null)}
                  className="text-xs font-semibold underline"
                >
                  Dismiss
                </button>
              </div>
              <div className="mt-2 break-all rounded-lg bg-white p-2.5 font-mono text-xs text-slate-800">
                {mintedLicense.token}
              </div>
            </div>
          )}

          {/* Demo workspace for prospects */}
          <div className="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-teal-200 bg-white p-5 text-xs shadow-xs">
            <div className="min-w-0">
              <div className="flex items-center gap-2 text-base font-semibold text-slate-900">
                <Sparkles className="h-4 w-4 text-teal-700" /> Demo workspace (DEMO)
              </div>
              <p className="mt-1 max-w-xl text-slate-600">
                Sample distributor that prospects open from the public demo page without a code. It is rebuilt every
                night at 3:00 AM IST; reset it now to create it or to clear a messy demo before a call.
              </p>
            </div>
            <div className="flex gap-2">
              <button
                onClick={() => void resetDemo()}
                disabled={busy}
                className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5"
              >
                <RefreshCw className="h-3.5 w-3.5" /> Reset demo
              </button>
              <Link href="/sandbox" className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5">
                Open demo
              </Link>
            </div>
          </div>

          {/* Onboard New Tenant */}
          <form
            onSubmit={onboardTenant}
            className="space-y-4 rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs"
          >
            <div className="flex items-center gap-2 text-base font-semibold text-slate-900">
              <Crown className="h-4 w-4 text-teal-700" /> Onboard New Distributor Tenant
            </div>
            <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
              <label className="block font-semibold">
                Workspace Code
                <input
                  value={wsCode}
                  onChange={(e) => setWsCode(e.target.value.toUpperCase())}
                  placeholder="e.g. METRO26"
                  required
                  className="mt-1 w-full rounded-lg border border-slate-300 px-3 py-1.5 font-mono uppercase placeholder:normal-case"
                />
              </label>
              <label className="block font-semibold">
                Legal Company Name
                <input
                  value={legalName}
                  onChange={(e) => setLegalName(e.target.value)}
                  placeholder="Metro Distributors LLP"
                  required
                  className="mt-1 w-full rounded-lg border border-slate-300 px-3 py-1.5"
                />
              </label>
              <label className="block font-semibold">
                Initial Admin Name
                <input
                  value={adminName}
                  onChange={(e) => setAdminName(e.target.value)}
                  placeholder="Ramesh Kulkarni"
                  required
                  className="mt-1 w-full rounded-lg border border-slate-300 px-3 py-1.5"
                />
              </label>
              <label className="block font-semibold">
                Initial Admin Mobile (E.164)
                <input
                  value={adminPhone}
                  onChange={(e) => setAdminPhone(e.target.value)}
                  placeholder="+91-98452-00001"
                  required
                  className="mt-1 w-full rounded-lg border border-slate-300 px-3 py-1.5 font-mono"
                />
              </label>
              <label className="block font-semibold">
                Initial Admin Email (Optional)
                <input
                  type="email"
                  value={adminEmail}
                  onChange={(e) => setAdminEmail(e.target.value)}
                  placeholder="admin@company.com"
                  className="mt-1 w-full rounded-lg border border-slate-300 px-3 py-1.5"
                />
              </label>
              <label className="block font-semibold">
                Deployment Mode
                <select
                  value={deployMode}
                  onChange={(e) => setDeployMode(e.target.value)}
                  className="mt-1 w-full rounded-lg border border-slate-300 bg-white px-3 py-1.5"
                >
                  <option value="SAAS">SAAS (Multi-Tenant Cloud)</option>
                  <option value="ONPREM_CONNECTED">ONPREM_CONNECTED</option>
                  <option value="ONPREM_AIRGAPPED">ONPREM_AIRGAPPED</option>
                </select>
              </label>
              <label className="block font-semibold">
                Plan Tier
                <select
                  value={planTier}
                  onChange={(e) => setPlanTier(e.target.value)}
                  className="mt-1 w-full rounded-lg border border-slate-300 bg-white px-3 py-1.5"
                >
                  <option value="STARTER">STARTER</option>
                  <option value="GROWTH">GROWTH</option>
                  <option value="ENTERPRISE">ENTERPRISE</option>
                </select>
              </label>
              <label className="block font-semibold">
                Max User Seats
                <input
                  type="number"
                  min={1}
                  value={maxSeats}
                  onChange={(e) => setMaxSeats(Number(e.target.value))}
                  className="mt-1 w-full rounded-lg border border-slate-300 px-3 py-1.5 font-mono"
                />
              </label>
              <label className="block font-semibold">
                Starting AI Credits
                <input
                  type="number"
                  min={0}
                  value={credits}
                  onChange={(e) => setCredits(Number(e.target.value))}
                  className="mt-1 w-full rounded-lg border border-slate-300 px-3 py-1.5 font-mono"
                />
              </label>
            </div>
            <button
              type="submit"
              className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2"
            >
              <Plus className="h-3.5 w-3.5" /> Provision Tenant Workspace &amp; License
            </button>
          </form>

          {/* All Tenants Directory */}
          <div id="licensing" className="rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs">
            <div className="mb-4 flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-2 text-base font-semibold text-slate-900">
                <Building2 className="h-4 w-4 text-teal-700" /> Provisioned Workspaces (
                {filteredTenants.filter((t) => !t.is_platform_hq).length} customers
                {filteredTenants.some((t) => t.is_platform_hq) ? " + OrderBeat HQ" : ""})
              </div>
              <input
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                placeholder="Filter by code or company..."
                className="w-64 rounded-lg border border-slate-300 px-3 py-1.5 text-xs"
              />
            </div>

            <div className="overflow-x-auto rounded-xl border border-slate-200">
              <table className="w-full text-left">
                <thead className="bg-slate-50 text-xs text-slate-500 uppercase">
                  <tr>
                    <th className="px-3 py-2.5">Workspace</th>
                    <th className="px-3 py-2.5">Company</th>
                    <th className="px-3 py-2.5">Plan / Mode</th>
                    <th className="px-3 py-2.5">Seats</th>
                    <th className="px-3 py-2.5">Vouchers</th>
                    <th className="px-3 py-2.5">AI Credits</th>
                    <th className="px-3 py-2.5">Status</th>
                    <th className="px-3 py-2.5 text-right">Controls</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100">
                  {filteredTenants.map((t) => (
                    <tr key={t.id} className={t.is_platform_hq ? "bg-teal-50/40" : ""}>
                      <td className="px-3 py-2.5 font-mono font-bold text-brand-navy">
                        {t.workspace_code}
                        {t.is_platform_hq && (
                          <span className="ml-1.5 rounded bg-teal-100 px-1.5 py-0.5 text-[12px] text-teal-800">
                            HQ
                          </span>
                        )}
                      </td>
                      <td className="px-3 py-2.5">
                        <div className="font-semibold text-slate-800">{t.legal_name}</div>
                        <div className=" text-xs text-slate-400">{t.fy_label}</div>
                      </td>
                      <td className="px-3 py-2.5 font-mono text-xs">
                        {t.plan_tier || "STANDARD"} · {t.deployment_mode || "SAAS"}
                      </td>
                      <td className="tabular-nums px-3 py-2.5">
                        {t.active_users_count} / {t.max_active_users || "∞"}
                      </td>
                      <td className="tabular-nums px-3 py-2.5">{t.committed_vouchers_count}</td>
                      <td className="tabular-nums px-3 py-2.5 font-semibold text-teal-700">
                        {t.ai_credit_balance}
                      </td>
                      <td className="px-3 py-2.5">
                        <span
                          className={`rounded-full px-2 py-0.5 font-mono text-[12px] font-bold ${
                            t.is_read_only || t.license_status === "SUSPENDED"
                              ? "bg-rose-100 text-rose-700"
                              : "bg-emerald-50 text-emerald-700"
                          }`}
                        >
                          {t.is_read_only ? "READ_ONLY" : t.license_status}
                        </span>
                      </td>
                      <td className="px-3 py-2.5">
                        {!t.is_platform_hq && (
                          <div className="flex flex-wrap justify-end gap-1.5">
                            <button
                              onClick={() =>
                                void patchTenant(
                                  t.id,
                                  { retailer_portal_enabled: !t.retailer_portal_enabled },
                                  `Updated retailer portal for ${t.workspace_code}`
                                )
                              }
                              className="btn-secondary rounded px-2 py-1 text-xs"
                            >
                              Portal: {t.retailer_portal_enabled ? "ON" : "OFF"}
                            </button>
                            <button
                              onClick={() =>
                                void patchTenant(
                                  t.id,
                                  { add_ai_credits: 500 },
                                  `Added +500 AI credits to ${t.workspace_code}`
                                )
                              }
                              className="btn-primary inline-flex items-center gap-1 rounded px-2 py-1 text-xs"
                            >
                              <Sparkles className="h-3 w-3" /> +500
                            </button>
                            <button
                              onClick={() => void issueLicense(t)}
                              className="btn-primary inline-flex items-center gap-1 rounded px-2 py-1 text-xs"
                            >
                              <Key className="h-3 w-3" /> Issue License
                            </button>
                            <button
                              onClick={() =>
                                void patchTenant(
                                  t.id,
                                  {
                                    is_read_only: !t.is_read_only,
                                    license_status: t.is_read_only ? "ACTIVE" : "SUSPENDED",
                                  },
                                  `${t.is_read_only ? "Reactivated" : "Suspended"} ${t.workspace_code}`
                                )
                              }
                              className={`rounded px-2 py-1 text-xs font-semibold ${
                                t.is_read_only
                                  ? "bg-teal-700 text-white"
                                  : "border border-rose-300 text-rose-700 hover:bg-rose-50"
                              }`}
                            >
                              {t.is_read_only ? "Reactivate" : "Freeze"}
                            </button>
                          </div>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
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
