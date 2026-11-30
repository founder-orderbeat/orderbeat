"use client";

import { useCallback, useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import Link from "next/link";
import {
  Key,
  Sliders,
  Users,
  CalendarClock,
  Laptop,
  Crown,
  RefreshCw,
  Copy,
  Check,
  Pencil,
  LogOut,
  Terminal,
  Activity,
  BarChart3,
  Flag,
  MapPin,
  MessageSquare,
  Package,
  ShieldCheck,
  Wallet,
} from "lucide-react";
import { AppShell } from "@/components/AppShell";
import { useAuth } from "@/lib/auth-context";
import { API_BASE_URL, apiFetch } from "@/lib/api";

interface AdminUser {
  id: string;
  full_name: string;
  phone_e164: string;
  email?: string;
  role: string;
  can_manage_sync: boolean;
  status: string;
}

interface DeviceRow {
  id: string;
  user_name: string;
  device_label: string;
  status: string;
  last_seen_at: string;
}

interface AgentKeyRow {
  id: string;
  label: string;
  token_prefix: string;
  status: string;
  last_seen_at: string;
}

type ConflictOutcome = "TALLY_WINS" | "APP_WINS" | "QUARANTINE_COLLISION";

interface ConflictPriorityRules {
  ledger_master: ConflictOutcome;
  stock_rate: ConflictOutcome;
  credit_limit: ConflictOutcome;
  sales_order: ConflictOutcome;
  sales_invoice: ConflictOutcome;
  receipt: ConflictOutcome;
}

interface LedgerMappings {
  cash_ledger: string;
  bank_ledger: string;
  sales_ledger: string;
  cgst_ledger: string;
  sgst_ledger: string;
  igst_ledger: string;
}

interface PolicyState {
  company_id?: string;
  legal_name?: string;
  workspace_code?: string;
  tally_company_guid?: string;
  company_gstin?: string;
  company_address?: string;
  state_code?: string;
  geofence_radius_m: number;
  enforce_geofence_block: boolean;
  require_shop_closed_photo: boolean;
  wal_retention_hours: number;
  conflict_preset: string;
  conflict_priority_rules: ConflictPriorityRules;
  ledger_mappings: LedgerMappings;
}

interface LicenseState {
  license_id?: string;
  deployment_mode?: string;
  plan_tier?: string;
  max_active_users?: number;
  active_users_count?: number;
  status: string;
}

interface AliasRow {
  id: string;
  entity_type: string;
  canonical_code: string;
  alias_name: string;
  source_system: string;
}

const TENANT_ROLES = [
  "FIELD_REP",
  "DELIVERY_EXEC",
  "SALES_MGR",
  "ACCOUNTANT",
  "WAREHOUSE",
  "ADMIN",
] as const;

const PRESET_RULES: Record<string, ConflictPriorityRules> = {
  HYBRID: {
    ledger_master: "TALLY_WINS",
    stock_rate: "TALLY_WINS",
    credit_limit: "TALLY_WINS",
    sales_order: "QUARANTINE_COLLISION",
    sales_invoice: "TALLY_WINS",
    receipt: "APP_WINS",
  },
  TALLY_FIRST: {
    ledger_master: "TALLY_WINS",
    stock_rate: "TALLY_WINS",
    credit_limit: "TALLY_WINS",
    sales_order: "TALLY_WINS",
    sales_invoice: "TALLY_WINS",
    receipt: "TALLY_WINS",
  },
  APP_FIRST: {
    ledger_master: "APP_WINS",
    stock_rate: "APP_WINS",
    credit_limit: "APP_WINS",
    sales_order: "APP_WINS",
    sales_invoice: "APP_WINS",
    receipt: "APP_WINS",
  },
};

const DEFAULT_LEDGER_MAPPINGS: LedgerMappings = {
  cash_ledger: "Cash-in-Hand",
  bank_ledger: "HDFC Bank Current A/c",
  sales_ledger: "Sales - GST",
  cgst_ledger: "Output CGST",
  sgst_ledger: "Output SGST",
  igst_ledger: "Output IGST",
};

type TenantTab = "companies" | "sync" | "users" | "field_pol" | "analytics" | "billing";
type SuperTab = "tenants" | "usage" | "renewals" | "flags_sa" | "tcp";
type AdminTab = TenantTab | SuperTab;

const TENANT_TABS: [TenantTab, string][] = [
  ["companies", "1. Companies & FY"],
  ["sync", "2. Tally Mapping & Conflict Rules"],
  ["users", "3. Users, Sync Delegation & AI Caps"],
  ["field_pol", "4. Geofence, Photos & Presence"],
  ["analytics", "5. Admin Analytics"],
  ["billing", "6. Plan Entitlements & Packs"],
];

const SUPER_TABS: [SuperTab, string][] = [
  ["tenants", "1. Tenants & Health"],
  ["usage", "2. Usage, Cost & Margins"],
  ["renewals", "3. Renewals, Trials & NEFT"],
  ["flags_sa", "4. Tenant Feature Flags"],
  ["tcp", "5. .tcp Signing & OTA"],
];

interface AIUsageState {
  ai_credit_balance: number;
  recent_usage: {
    operation_type: string;
    model_id: string;
    credits_used: number;
    balance_after: number;
    created_at: string;
  }[];
}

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

function transportLabel(mode?: string) {
  if (mode === "ONPREM_AIRGAPPED") return "Air-gapped (offline license)";
  if (mode === "ONPREM_CONNECTED") return "On-prem + AGENT_LAN";
  return "SaaS + AGENT_LAN";
}

function daysUntil(iso?: string) {
  if (!iso) return null;
  const t = Date.parse(iso);
  if (Number.isNaN(t)) return null;
  return Math.ceil((t - Date.now()) / 86400000);
}

export default function AdminConsolePage() {
  const router = useRouter();
  const { session, loading } = useAuth();
  // Tenant tabs: companies, sync, users, field_pol, analytics, billing
  // Super-admin tabs: tenants, usage, renewals, flags_sa, tcp
  const [tab, setTab] = useState<AdminTab>("companies");
  const isSuper = session?.role === "SUPER_ADMIN";
  const [companies, setCompanies] = useState<any[]>([]);
  const [tenants, setTenants] = useState<PlatformTenantRow[]>([]);
  const [aiUsage, setAiUsage] = useState<AIUsageState | null>(null);
  const [fromFY, setFromFY] = useState("");
  const [splitDate, setSplitDate] = useState("");

  // Sync tab with URL query param
  useEffect(() => {
    if (typeof window !== "undefined") {
      const params = new URLSearchParams(window.location.search);
      const q = params.get("tab");
      if (q && [...TENANT_TABS, ...SUPER_TABS].some(([k]) => k === q)) {
        setTab(q as AdminTab);
      }
    }
  }, []);

  useEffect(() => {
    if (!session) return;
    const allowed: AdminTab[] = (isSuper ? SUPER_TABS : TENANT_TABS).map(([k]) => k);
    if (!allowed.includes(tab)) setTab(allowed[0]);
  }, [session, isSuper, tab]);

  const changeTab = (t: AdminTab) => {
    setTab(t);
    router.replace(`?tab=${t}`);
  };

  // Load role-based data (companies or tenants)
  const loadRoleData = useCallback(async () => {
    if (!session) return;
    const tk = session.access_token;
    if (session.role === "SUPER_ADMIN") {
      try {
        const res = await apiFetch<{ items: PlatformTenantRow[] }>("/v1/super-admin/tenants", {}, tk);
        setTenants(res.items || []);
      } catch { /* ignore */ }
    } else {
      try {
        const res = await apiFetch<{ items: any[] }>("/v1/admin/companies", {}, tk);
        setCompanies(res.items || []);
      } catch { /* ignore */ }
    }
  }, [session]);

  useEffect(() => {
    if (!loading && session) {
      void loadRoleData();
    }
  }, [loading, session, loadRoleData]);
  const [toast, setToast] = useState("");
  const [copiedEnv, setCopiedEnv] = useState(false);

  const [users, setUsers] = useState<AdminUser[]>([]);
  const [userSearch, setUserSearch] = useState("");
  const [editingUser, setEditingUser] = useState<AdminUser | null>(null);
  const [devices, setDevices] = useState<DeviceRow[]>([]);
  const [agentKeys, setAgentKeys] = useState<AgentKeyRow[]>([]);
  const [mintedSecret, setMintedSecret] = useState("");
  const [newKeyLabel, setNewKeyLabel] = useState("Main Warehouse Tally LAN");

  const [policies, setPolicies] = useState<PolicyState>({
    geofence_radius_m: 150,
    enforce_geofence_block: true,
    require_shop_closed_photo: true,
    wal_retention_hours: 72,
    conflict_preset: "HYBRID",
    conflict_priority_rules: PRESET_RULES.HYBRID,
    ledger_mappings: DEFAULT_LEDGER_MAPPINGS,
  });
  const [license, setLicense] = useState<LicenseState | null>(null);
  const [licenseToken, setLicenseToken] = useState("");
  const [aliases, setAliases] = useState<AliasRow[]>([]);

  const [newName, setNewName] = useState("");
  const [newPhone, setNewPhone] = useState("");
  const [newEmail, setNewEmail] = useState("");
  const [newRole, setNewRole] = useState<string>("FIELD_REP");
  const [newCanSync, setNewCanSync] = useState(false);

  const [aliasType, setAliasType] = useState("STOCK_ITEM");
  const [aliasCanonical, setAliasCanonical] = useState("");
  const [aliasName, setAliasName] = useState("");
  const [toFY, setToFY] = useState("FY 2027-28");

  const showToast = useCallback((m: string) => {
    setToast(m);
    setTimeout(() => setToast((cur) => (cur === m ? "" : cur)), 3800);
  }, []);

  const loadAdmin = useCallback(async () => {
    if (!session) return;
    const tk = session.access_token;
    const [u, dv, ak, p, l, al, ai] = await Promise.allSettled([
      apiFetch<{ items: AdminUser[] }>("/v1/admin/users", {}, tk),
      apiFetch<{ items: DeviceRow[] }>("/v1/admin/devices", {}, tk),
      apiFetch<{ items: AgentKeyRow[] }>("/v1/admin/agent-keys", {}, tk),
      apiFetch<PolicyState>("/v1/admin/policies", {}, tk),
      apiFetch<LicenseState>("/v1/admin/license", {}, tk),
      apiFetch<{ items: AliasRow[] }>("/v1/master-aliases", {}, tk),
      apiFetch<AIUsageState>("/v1/ai/usage", {}, tk),
    ]);
    if (u.status === "fulfilled") setUsers(u.value.items || []);
    if (dv.status === "fulfilled") setDevices(dv.value.items || []);
    if (ak.status === "fulfilled") setAgentKeys(ak.value.items || []);
    if (p.status === "fulfilled") {
      setPolicies({
        ...p.value,
        wal_retention_hours: p.value.wal_retention_hours || 72,
        conflict_priority_rules: {
          ...PRESET_RULES.HYBRID,
          ...(p.value.conflict_priority_rules || {}),
        },
        ledger_mappings: {
          ...DEFAULT_LEDGER_MAPPINGS,
          ...(p.value.ledger_mappings || {}),
        },
      });
    }
    if (l.status === "fulfilled") setLicense(l.value);
    if (al.status === "fulfilled") setAliases(al.value.items || []);
    if (ai.status === "fulfilled") setAiUsage(ai.value);
  }, [session]);

  useEffect(() => {
    if (!loading && !session) router.replace("/");
    else void loadAdmin();
  }, [loading, session, router, loadAdmin]);

  function applyPreset(nextPreset: string) {
    if (PRESET_RULES[nextPreset]) {
      setPolicies((prev) => ({
        ...prev,
        conflict_preset: nextPreset,
        conflict_priority_rules: { ...PRESET_RULES[nextPreset] },
      }));
    } else {
      setPolicies((prev) => ({ ...prev, conflict_preset: nextPreset }));
    }
  }

  function updateRule(key: keyof ConflictPriorityRules, val: ConflictOutcome) {
    setPolicies((prev) => ({
      ...prev,
      conflict_preset: "CUSTOM",
      conflict_priority_rules: {
        ...prev.conflict_priority_rules,
        [key]: val,
      },
    }));
  }

  async function savePolicies(e: React.FormEvent) {
    e.preventDefault();
    if (!session) return;
    try {
      await apiFetch(
        "/v1/admin/policies",
        { method: "PUT", body: JSON.stringify(policies) },
        session.access_token
      );
      showToast("Saved Tally mapping, conflict rules & field policies.");
      void loadAdmin();
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Failed to save policies");
    }
  }

  async function patchUser(id: string, payload: Record<string, unknown>, okMsg: string) {
    if (!session) return;
    try {
      await apiFetch(
        `/v1/admin/users/${id}`,
        { method: "PATCH", body: JSON.stringify(payload) },
        session.access_token
      );
      showToast(okMsg);
      void loadAdmin();
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Could not update user");
    }
  }

  const activeUsersCount = users.filter((u) => u.status === "ACTIVE").length;
  const filteredUsers = users.filter(
    (u) =>
      !userSearch.trim() ||
      u.full_name.toLowerCase().includes(userSearch.toLowerCase()) ||
      u.phone_e164.toLowerCase().includes(userSearch.toLowerCase()) ||
      (u.email || "").toLowerCase().includes(userSearch.toLowerCase()) ||
      u.role.toLowerCase().includes(userSearch.toLowerCase())
  );

  const agentEnvSnippet = [
    `CLOUD_API_URL=${API_BASE_URL}`,
    `COMPANY_ID=${policies.company_id || session?.company_id || ""}`,
    `TALLY_COMPANY_NAME="${policies.legal_name || session?.legal_name || "Acme Distribution Pvt Ltd"}"`,
    `TALLY_COMPANY_GUID="${policies.tally_company_guid || "ACME-GUID-2627"}"`,
    `TALLY_HTTP_URL=http://127.0.0.1:9000`,
    `AGENT_LAN_TOKEN=${mintedSecret || "<paste_generated_qsa_token>"}`,
  ].join("\n");

  return (
    <AppShell
      title={isSuper ? "OrderBeat Platform Super-Admin" : "Organization Admin"}
      subtitle={
        isSuper
          ? "Tenants, fleet health, usage & margins, renewals, feature flags and .tcp OTA"
          : "Companies & FY, Tally mapping, users & AI caps, field policies, analytics and plan entitlements"
      }
    >
      <div className="space-y-6">
        <div className="flex flex-wrap gap-2 border-b border-slate-200 pb-2 text-xs font-semibold">
          {(isSuper ? SUPER_TABS : TENANT_TABS).map(([k, lbl]) => (
            <button
              key={k}
              onClick={() => changeTab(k)}
              className={`rounded-lg px-3.5 py-2 ${
                tab === k ? "bg-[#0f2744] text-white" : "bg-white text-slate-600 hover:bg-slate-100"
              }`}
            >
              {lbl}
            </button>
          ))}
        </div>

        {tab === "companies" && (
          <div className="grid gap-6 lg:grid-cols-3">
            <div className="rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs lg:col-span-2">
              <div className="mb-4 flex items-center gap-2 text-sm font-bold text-[#0f2744]">
                <Users className="h-4 w-4 text-teal-700" /> Multi-Company Binding ({companies.length})
              </div>
              {companies.length === 0 ? (
                <p className="text-slate-500">No companies found.</p>
              ) : (
                <table className="w-full text-left text-xs">
                  <thead>
                    <tr className="border-b border-slate-200 text-slate-500">
                      <th className="pb-2 pr-4">Legal Name</th>
                      <th className="pb-2 pr-4">Workspace</th>
                      <th className="pb-2 pr-4">GSTIN</th>
                      <th className="pb-2 pr-4">FY</th>
                    </tr>
                  </thead>
                  <tbody>
                    {companies.map((c: any) => (
                      <tr key={c.id} className="border-b border-slate-100">
                        <td className="py-2 pr-4 font-medium">{c.legal_name}</td>
                        <td className="py-2 pr-4 font-mono text-slate-600">{c.workspace_code}</td>
                        <td className="py-2 pr-4 font-mono">{c.company_gstin || "—"}</td>
                        <td className="py-2 pr-4 font-mono">{c.fy_label || "—"}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              )}
            </div>

            <form
              onSubmit={async (e) => {
                e.preventDefault();
                if (!session) return;
                try {
                  const res = await apiFetch<{ split_id: string }>(
                    "/v1/admin/fy-split",
                    {
                      method: "POST",
                      body: JSON.stringify({
                        from_fy_label: fromFY || undefined,
                        to_fy_label: toFY,
                        split_effective_date: splitDate || undefined,
                      }),
                    },
                    session.access_token
                  );
                  showToast(`Recorded April 1 FY Split -> ${toFY} (${res.split_id.slice(0, 8)}).`);
                  void loadRoleData();
                } catch (err) {
                  showToast(err instanceof Error ? err.message : "FY Split failed");
                }
              }}
              className="rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs space-y-3"
            >
              <div className="flex items-center gap-2 text-sm font-bold text-[#0f2744]">
                <CalendarClock className="h-4 w-4 text-teal-700" /> April 1 FY Split Wizard
              </div>
              <p className="text-[11px] text-slate-500">
                Close the current financial year and roll masters and open balances into the next Tally FY.
              </p>
              <label className="block font-semibold">
                From FY (optional)
                <input
                  value={fromFY}
                  onChange={(e) => setFromFY(e.target.value)}
                  placeholder={companies[0]?.fy_label || "FY 2026-27"}
                  className="mt-1 w-full rounded-lg border border-slate-300 px-3 py-1.5 font-mono font-normal"
                />
              </label>
              <label className="block font-semibold">
                To FY
                <input
                  value={toFY}
                  onChange={(e) => setToFY(e.target.value)}
                  className="mt-1 w-full rounded-lg border border-slate-300 px-3 py-1.5 font-mono font-normal"
                />
              </label>
              <label className="block font-semibold">
                Effective date (optional)
                <input
                  type="date"
                  value={splitDate}
                  onChange={(e) => setSplitDate(e.target.value)}
                  className="mt-1 w-full rounded-lg border border-slate-300 px-3 py-1.5 font-mono font-normal"
                />
              </label>
              <button
                type="submit"
                className="inline-flex items-center gap-1 rounded-lg bg-[#0f2744] px-4 py-2 font-semibold text-white"
              >
                <CalendarClock className="h-3.5 w-3.5" /> Run April 1 FY Split
              </button>
            </form>
          </div>
        )}

        {tab === "companies" && (
          <div className="grid gap-6 lg:grid-cols-2 text-xs">
            <div className="space-y-4 rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
              <div className="text-sm font-bold text-[#0f2744]">
                Per-Tenant AGENT_LAN API Credentials
              </div>
              <form
                onSubmit={async (e) => {
                  e.preventDefault();
                  if (!session) return;
                  try {
                    const res = await apiFetch<{ token: string }>(
                      "/v1/admin/agent-keys",
                      { method: "POST", body: JSON.stringify({ label: newKeyLabel }) },
                      session.access_token
                    );
                    setMintedSecret(res.token);
                    showToast("Generated new AGENT_LAN bearer token.");
                    void loadAdmin();
                  } catch (err) {
                    showToast(err instanceof Error ? err.message : "Failed to mint agent key");
                  }
                }}
                className="flex gap-2"
              >
                <input
                  value={newKeyLabel}
                  onChange={(e) => setNewKeyLabel(e.target.value)}
                  className="flex-1 rounded-lg border border-slate-300 px-3 py-1.5"
                />
                <button
                  type="submit"
                  className="rounded-lg bg-[#0f2744] px-4 py-1.5 font-semibold text-white"
                >
                  + Generate Agent Key
                </button>
              </form>
              {mintedSecret && (
                <div className="break-all rounded-xl border border-amber-300 bg-amber-50 p-3 font-mono text-[11px] text-amber-900">
                  Copy now (shown once): <strong>{mintedSecret}</strong>
                </div>
              )}
              <div className="space-y-2">
                {agentKeys.map((k) => (
                  <div
                    key={k.id}
                    className="flex items-center justify-between rounded-xl border border-slate-100 bg-slate-50 p-3"
                  >
                    <div>
                      <strong>{k.label}</strong> · <span className="font-mono">{k.token_prefix}…</span>
                      <div className="font-mono text-[11px] text-slate-500">
                        Status: {k.status} · Last heartbeat: {k.last_seen_at?.slice(0, 19) || "Never"}
                      </div>
                    </div>
                    {k.status === "ACTIVE" && (
                      <button
                        onClick={async () => {
                          if (!session) return;
                          try {
                            await apiFetch(
                              `/v1/admin/agent-keys/${k.id}/revoke`,
                              { method: "POST" },
                              session.access_token
                            );
                            showToast("Revoked AGENT_LAN key.");
                            void loadAdmin();
                          } catch (err) {
                            showToast(err instanceof Error ? err.message : "Failed to revoke key");
                          }
                        }}
                        className="rounded-lg border border-rose-300 px-3 py-1 font-semibold text-rose-700"
                      >
                        Revoke
                      </button>
                    )}
                  </div>
                ))}
              </div>
            </div>

            <div className="space-y-3 rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
              <div className="flex items-center justify-between">
                <div className="flex items-center gap-2 text-sm font-bold text-[#0f2744]">
                  <Terminal className="h-4 w-4 text-teal-700" /> AGENT_LAN Windows / Mac Configuration
                </div>
                <button
                  onClick={() => {
                    void navigator.clipboard?.writeText(agentEnvSnippet);
                    setCopiedEnv(true);
                    setTimeout(() => setCopiedEnv(false), 2000);
                  }}
                  className="inline-flex items-center gap-1 rounded-lg border border-slate-300 px-2.5 py-1 text-[11px] font-semibold hover:bg-slate-50"
                >
                  {copiedEnv ? <Check className="h-3 w-3 text-emerald-600" /> : <Copy className="h-3 w-3" />}
                  {copiedEnv ? "Copied" : "Copy .env"}
                </button>
              </div>
              <p className="text-[11px] text-slate-600">
                Run this connector on the LAN PC where TallyPrime Gateway HTTP server runs (`port 9000`). Company Name &amp; GUID are enforced to prevent cross-company posting.
              </p>
              <pre className="overflow-x-auto rounded-xl bg-slate-900 p-4 font-mono text-[11px] text-teal-200">
                {agentEnvSnippet}
              </pre>
            </div>
          </div>
        )}

        {tab === "sync" && (
          <div className="grid gap-6 xl:grid-cols-3">
            <form
              onSubmit={savePolicies}
              className="space-y-5 rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs xl:col-span-2"
            >
              <div className="flex items-center justify-between">
                <div className="flex items-center gap-2 text-sm font-bold text-[#0f2744]">
                  <RefreshCw className="h-4 w-4 text-teal-700" /> Tally Sync Mapping &amp; Conflict Priority Rules
                </div>
                <span className="rounded bg-slate-100 px-2 py-0.5 font-mono text-[10px] text-slate-600">
                  {policies.workspace_code || session?.workspace_code}
                </span>
              </div>

              <div className="grid gap-3 sm:grid-cols-3">
                <label className="block font-semibold">
                  Tally Company GUID
                  <input
                    value={policies.tally_company_guid || ""}
                    onChange={(e) => setPolicies({ ...policies, tally_company_guid: e.target.value })}
                    placeholder="e.g. ACME-GUID-2627"
                    className="mt-1 w-full rounded-lg border border-slate-300 px-3 py-1.5 font-mono font-normal"
                  />
                </label>
                <label className="block font-semibold">
                  Company GSTIN (Tax Invoice)
                  <input
                    value={policies.company_gstin || ""}
                    onChange={(e) => setPolicies({ ...policies, company_gstin: e.target.value.toUpperCase() })}
                    placeholder="29AABCA1234F1Z5"
                    className="mt-1 w-full rounded-lg border border-slate-300 px-3 py-1.5 font-mono font-normal uppercase"
                  />
                </label>
                <label className="block font-semibold">
                  State Code &amp; Address
                  <div className="mt-1 flex gap-1.5">
                    <input
                      value={policies.state_code || "29"}
                      onChange={(e) => setPolicies({ ...policies, state_code: e.target.value })}
                      className="w-14 rounded-lg border border-slate-300 px-2 py-1.5 font-mono font-normal"
                      placeholder="29"
                    />
                    <input
                      value={policies.company_address || ""}
                      onChange={(e) => setPolicies({ ...policies, company_address: e.target.value })}
                      className="flex-1 rounded-lg border border-slate-300 px-2.5 py-1.5 font-normal"
                      placeholder="Registered office address"
                    />
                  </div>
                </label>
              </div>

              <div className="border-t border-slate-100 pt-4">
                <div className="mb-2.5 text-xs font-bold text-[#0f2744]">
                  Tally Ledger Mappings (All 6 Postings)
                </div>
                <div className="grid gap-3 sm:grid-cols-3">
                  {(
                    [
                      ["cash_ledger", "Cash Ledger"],
                      ["bank_ledger", "Bank Ledger"],
                      ["sales_ledger", "Sales Ledger"],
                      ["cgst_ledger", "Output CGST Ledger"],
                      ["sgst_ledger", "Output SGST Ledger"],
                      ["igst_ledger", "Output IGST Ledger"],
                    ] as [keyof LedgerMappings, string][]
                  ).map(([k, lbl]) => (
                    <label key={k} className="block font-semibold">
                      {lbl}
                      <input
                        value={policies.ledger_mappings?.[k] || ""}
                        onChange={(e) =>
                          setPolicies({
                            ...policies,
                            ledger_mappings: { ...policies.ledger_mappings, [k]: e.target.value },
                          })
                        }
                        className="mt-1 w-full rounded-lg border border-slate-300 px-2.5 py-1.5 font-normal"
                      />
                    </label>
                  ))}
                </div>
              </div>

              <div className="border-t border-slate-100 pt-4">
                <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center gap-2 text-xs font-bold text-[#0f2744]">
                    <Sliders className="h-3.5 w-3.5 text-teal-700" /> 6-Stream Conflict Priority Matrix
                  </div>
                  <select
                    value={policies.conflict_preset}
                    onChange={(e) => applyPreset(e.target.value)}
                    className="rounded-lg border border-slate-300 bg-white px-2.5 py-1 font-semibold"
                  >
                    <option value="HYBRID">Preset: HYBRID (Recommended)</option>
                    <option value="TALLY_FIRST">Preset: TALLY_FIRST</option>
                    <option value="APP_FIRST">Preset: APP_FIRST</option>
                    <option value="CUSTOM">Preset: CUSTOM</option>
                  </select>
                </div>
                <div className="grid gap-2.5 sm:grid-cols-3">
                  {(
                    [
                      ["ledger_master", "Party / Ledger Master"],
                      ["stock_rate", "Stock Item & Rates"],
                      ["credit_limit", "Party Credit Limit"],
                      ["sales_order", "Sales Orders"],
                      ["sales_invoice", "Sales Invoices"],
                      ["receipt", "Payment Receipts"],
                    ] as [keyof ConflictPriorityRules, string][]
                  ).map(([key, lbl]) => (
                    <label key={key} className="block rounded-lg border border-slate-200 bg-slate-50/60 p-2.5 font-semibold">
                      <span className="text-[11px] text-slate-600">{lbl}</span>
                      <select
                        value={policies.conflict_priority_rules?.[key] || "TALLY_WINS"}
                        onChange={(e) => updateRule(key, e.target.value as ConflictOutcome)}
                        className="mt-1 w-full rounded border border-slate-300 bg-white px-2 py-1 font-mono text-[11px] font-normal"
                      >
                        <option value="TALLY_WINS">TALLY_WINS</option>
                        <option value="APP_WINS">APP_WINS</option>
                        <option value="QUARANTINE_COLLISION">QUARANTINE_COLLISION</option>
                      </select>
                    </label>
                  ))}
                </div>
              </div>

              <button
                type="submit"
                className="rounded-lg bg-teal-700 px-4 py-2 font-semibold text-white hover:bg-teal-800"
              >
                Save Tally Mapping &amp; Conflict Rules
              </button>
            </form>

            <div className="space-y-3 rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs">
              <div className="text-sm font-bold text-[#0f2744]">
                Canonical Master Aliases ({aliases.length})
              </div>
              <p className="text-[11px] text-slate-500">
                Resolve Tally Ledger &amp; Stock Item naming mismatches permanently.
              </p>
              <form
                onSubmit={async (e) => {
                  e.preventDefault();
                  if (!session) return;
                  try {
                    await apiFetch(
                      "/v1/master-aliases",
                      {
                        method: "POST",
                        body: JSON.stringify({
                          entity_type: aliasType,
                          canonical_code: aliasCanonical,
                          alias_name: aliasName,
                        }),
                      },
                      session.access_token
                    );
                    setAliasCanonical("");
                    setAliasName("");
                    showToast("Saved canonical alias.");
                    void loadAdmin();
                  } catch (err) {
                    showToast(err instanceof Error ? err.message : "Failed to map alias");
                  }
                }}
                className="space-y-2"
              >
                <select
                  value={aliasType}
                  onChange={(e) => setAliasType(e.target.value)}
                  className="w-full rounded-lg border border-slate-300 px-2.5 py-1.5"
                >
                  <option value="STOCK_ITEM">STOCK_ITEM</option>
                  <option value="LEDGER_PARTY">LEDGER_PARTY</option>
                  <option value="ROUTE_AREA">ROUTE_AREA</option>
                </select>
                <div className="flex gap-2">
                  <input
                    value={aliasCanonical}
                    onChange={(e) => setAliasCanonical(e.target.value)}
                    placeholder="Code (e.g. SKU-TEA-500)"
                    required
                    className="flex-1 rounded-lg border border-slate-300 px-2.5 py-1.5 font-mono"
                  />
                  <input
                    value={aliasName}
                    onChange={(e) => setAliasName(e.target.value)}
                    placeholder="Tally / Colloquial Alias"
                    required
                    className="flex-1 rounded-lg border border-slate-300 px-2.5 py-1.5"
                  />
                </div>
                <button
                  type="submit"
                  className="w-full rounded-lg bg-[#0f2744] px-3 py-1.5 font-semibold text-white"
                >
                  + Map Master Alias
                </button>
              </form>
              <div className="max-h-72 space-y-1.5 overflow-y-auto font-mono text-[11px]">
                {aliases.map((a) => (
                  <div
                    key={a.id}
                    className="flex items-center justify-between gap-2 rounded bg-slate-50 px-2.5 py-1.5"
                  >
                    <span className="truncate">
                      {a.entity_type}: {a.alias_name} &rarr; {a.canonical_code}
                    </span>
                    <span className="shrink-0 text-slate-400">{a.source_system}</span>
                  </div>
                ))}
              </div>
            </div>
          </div>
        )}

        {tab === "users" && (
          <div className="space-y-6 text-xs">
            <div className="space-y-4 rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex items-center gap-2 text-sm font-bold text-[#0f2744]">
                  <Users className="h-4 w-4 text-teal-700" /> Users, Sync Delegation, Seat Cap &amp; AI Caps
                </div>
                <div className="flex items-center gap-2">
                  <span className="rounded-full bg-teal-50 px-2.5 py-1 font-mono text-[11px] font-bold text-teal-800">
                    Active Seats: {activeUsersCount} / {license?.max_active_users ?? "∞"}
                  </span>
                  <input
                    value={userSearch}
                    onChange={(e) => setUserSearch(e.target.value)}
                    placeholder="Search name, phone, role..."
                    className="rounded-lg border border-slate-300 px-3 py-1 text-xs"
                  />
                </div>
              </div>

              <form
                onSubmit={async (e) => {
                  e.preventDefault();
                  if (!session) return;
                  try {
                    await apiFetch(
                      "/v1/admin/users",
                      {
                        method: "POST",
                        body: JSON.stringify({
                          full_name: newName,
                          phone_e164: newPhone,
                          email: newEmail,
                          role: newRole,
                          can_manage_sync: newCanSync,
                        }),
                      },
                      session.access_token
                    );
                    setNewName("");
                    setNewPhone("");
                    setNewEmail("");
                    showToast("Provisioned user.");
                    void loadAdmin();
                  } catch (err) {
                    showToast(err instanceof Error ? err.message : "Failed to provision user");
                  }
                }}
                className="grid gap-2 sm:grid-cols-6"
              >
                <input
                  value={newName}
                  onChange={(e) => setNewName(e.target.value)}
                  placeholder="Full Name"
                  required
                  className="rounded-lg border border-slate-300 px-3 py-1.5"
                />
                <input
                  value={newPhone}
                  onChange={(e) => setNewPhone(e.target.value)}
                  placeholder="+91-98..."
                  required
                  className="rounded-lg border border-slate-300 px-3 py-1.5 font-mono"
                />
                <input
                  type="email"
                  value={newEmail}
                  onChange={(e) => setNewEmail(e.target.value)}
                  placeholder="Email (optional)"
                  className="rounded-lg border border-slate-300 px-3 py-1.5"
                />
                <select
                  value={newRole}
                  onChange={(e) => setNewRole(e.target.value)}
                  className="rounded-lg border border-slate-300 px-3 py-1.5"
                >
                  {TENANT_ROLES.map((r) => (
                    <option key={r} value={r}>
                      {r}
                    </option>
                  ))}
                </select>
                <label className="flex items-center gap-2 px-2">
                  <input
                    type="checkbox"
                    checked={newCanSync}
                    onChange={(e) => setNewCanSync(e.target.checked)}
                  />{" "}
                  Can Manage Sync
                </label>
                <button
                  type="submit"
                  className="rounded-lg bg-teal-700 px-3 py-1.5 font-semibold text-white hover:bg-teal-800"
                >
                  + Provision User
                </button>
              </form>

              <div className="overflow-x-auto rounded-xl border border-slate-200">
                <table className="w-full text-left">
                  <thead className="bg-slate-50 text-slate-500">
                    <tr>
                      <th className="px-3 py-2">User</th>
                      <th className="px-3 py-2">Phone &amp; Email</th>
                      <th className="px-3 py-2">Role</th>
                      <th className="px-3 py-2">Sync Access</th>
                      <th className="px-3 py-2">AI Cap</th>
                      <th className="px-3 py-2">Status</th>
                      <th className="px-3 py-2 text-right">Actions</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-slate-100">
                    {filteredUsers.map((u) => (
                      <tr key={u.id}>
                        <td className="px-3 py-2 font-semibold text-[#0f2744]">
                          {u.full_name}
                          {u.id === session?.user_id && (
                            <span className="ml-1.5 rounded bg-indigo-50 px-1.5 py-0.5 text-[10px] text-indigo-700">
                              YOU
                            </span>
                          )}
                        </td>
                        <td className="px-3 py-2">
                          <div className="font-mono">{u.phone_e164}</div>
                          {u.email && <div className="text-[11px] text-slate-500">{u.email}</div>}
                        </td>
                        <td className="px-3 py-2">
                          <select
                            value={u.role}
                            disabled={u.id === session?.user_id}
                            onChange={(e) =>
                              void patchUser(
                                u.id,
                                { role: e.target.value },
                                `Updated role for ${u.full_name} to ${e.target.value}.`
                              )
                            }
                            className="rounded border border-slate-300 bg-white px-2 py-1 font-mono text-[11px] disabled:opacity-60"
                          >
                            {TENANT_ROLES.map((r) => (
                              <option key={r} value={r}>
                                {r}
                              </option>
                            ))}
                          </select>
                        </td>
                        <td className="px-3 py-2">
                          <button
                            onClick={() =>
                              void patchUser(
                                u.id,
                                { can_manage_sync: !u.can_manage_sync },
                                `${u.can_manage_sync ? "Revoked" : "Delegated"} sync access for ${u.full_name}.`
                              )
                            }
                            className={`rounded px-2 py-0.5 font-mono text-[11px] ${
                              u.can_manage_sync
                                ? "bg-teal-50 text-teal-700"
                                : "bg-slate-100 text-slate-500"
                            }`}
                          >
                            {u.can_manage_sync ? "DELEGATED" : "OFF"}
                          </button>
                        </td>
                        <td className="px-3 py-2">
                          <span
                            title="Per-user AI caps are not stored yet; this user draws from the tenant AI credit pool."
                            className="rounded bg-slate-100 px-1.5 py-0.5 font-mono text-[10px] text-slate-600"
                          >
                            TENANT POOL
                          </span>
                        </td>
                        <td className="px-3 py-2">
                          <span
                            className={`rounded-full px-2 py-0.5 font-mono text-[10px] font-bold ${
                              u.status === "ACTIVE"
                                ? "bg-emerald-50 text-emerald-700"
                                : "bg-rose-50 text-rose-700"
                            }`}
                          >
                            {u.status}
                          </span>
                        </td>
                        <td className="px-3 py-2">
                          <div className="flex flex-wrap justify-end gap-1.5">
                            <button
                              onClick={() => setEditingUser(u)}
                              className="inline-flex items-center gap-1 rounded border border-slate-300 px-2 py-0.5 text-[11px] font-semibold hover:bg-slate-50"
                            >
                              <Pencil className="h-3 w-3" /> Edit
                            </button>
                            <button
                              onClick={() =>
                                void patchUser(
                                  u.id,
                                  { force_logout: true },
                                  `Signed out & revoked devices for ${u.full_name}.`
                                )
                              }
                              className="inline-flex items-center gap-1 rounded border border-amber-300 bg-amber-50 px-2 py-0.5 text-[11px] font-semibold text-amber-800"
                            >
                              <LogOut className="h-3 w-3" /> Force Sign-Out
                            </button>
                            {u.id !== session?.user_id && (
                              <button
                                onClick={() =>
                                  void patchUser(
                                    u.id,
                                    { status: u.status === "ACTIVE" ? "SUSPENDED" : "ACTIVE" },
                                    `${u.status === "ACTIVE" ? "Disabled" : "Re-enabled"} ${u.full_name}.`
                                  )
                                }
                                className="rounded border border-slate-300 px-2.5 py-0.5 text-[11px] font-semibold hover:bg-slate-50"
                              >
                                {u.status === "ACTIVE" ? "Disable & Free Seat" : "Re-Enable"}
                              </button>
                            )}
                          </div>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </div>

            {editingUser && (
              <div className="fixed inset-0 z-50 flex items-center justify-center bg-slate-900/40 p-4">
                <form
                  onSubmit={async (e) => {
                    e.preventDefault();
                    await patchUser(
                      editingUser.id,
                      {
                        full_name: editingUser.full_name,
                        phone_e164: editingUser.phone_e164,
                        email: editingUser.email || "",
                        role: editingUser.role,
                      },
                      `Updated profile for ${editingUser.full_name}.`
                    );
                    setEditingUser(null);
                  }}
                  className="w-full max-w-md space-y-3 rounded-2xl bg-white p-6 text-xs shadow-2xl"
                >
                  <div className="text-sm font-bold text-[#0f2744]">
                    Edit User Account
                  </div>
                  <label className="block font-semibold">
                    Full Name
                    <input
                      value={editingUser.full_name}
                      onChange={(e) =>
                        setEditingUser({ ...editingUser, full_name: e.target.value })
                      }
                      required
                      className="mt-1 w-full rounded-lg border border-slate-300 px-3 py-1.5 font-normal"
                    />
                  </label>
                  <label className="block font-semibold">
                    Mobile Number (E.164)
                    <input
                      value={editingUser.phone_e164}
                      onChange={(e) =>
                        setEditingUser({ ...editingUser, phone_e164: e.target.value })
                      }
                      required
                      className="mt-1 w-full rounded-lg border border-slate-300 px-3 py-1.5 font-mono font-normal"
                    />
                  </label>
                  <label className="block font-semibold">
                    Email
                    <input
                      type="email"
                      value={editingUser.email || ""}
                      onChange={(e) =>
                        setEditingUser({ ...editingUser, email: e.target.value })
                      }
                      className="mt-1 w-full rounded-lg border border-slate-300 px-3 py-1.5 font-normal"
                    />
                  </label>
                  <div className="flex justify-end gap-2 pt-2">
                    <button
                      type="button"
                      onClick={() => setEditingUser(null)}
                      className="rounded-lg border border-slate-300 px-3 py-1.5 font-semibold"
                    >
                      Cancel
                    </button>
                    <button
                      type="submit"
                      className="rounded-lg bg-[#0f2744] px-4 py-1.5 font-semibold text-white"
                    >
                      Save User
                    </button>
                  </div>
                </form>
              </div>
            )}

            <div className="space-y-3 rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
              <div className="flex items-center gap-2 text-sm font-bold text-[#0f2744]">
                <Laptop className="h-4 w-4 text-teal-700" /> Bound Devices ({devices.length})
              </div>
              <div className="space-y-2">
                {devices.map((d) => (
                  <div
                    key={d.id}
                    className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-slate-100 bg-slate-50 p-3"
                  >
                    <div>
                      <strong>{d.user_name}</strong> · {d.device_label}
                      <div className="font-mono text-[11px] text-slate-500">
                        Status: {d.status} · Last seen: {d.last_seen_at?.slice(0, 19) || "—"}
                      </div>
                    </div>
                    {d.status === "ACTIVE" && (
                      <button
                        onClick={async () => {
                          if (!session) return;
                          try {
                            await apiFetch(
                              `/v1/admin/devices/${d.id}/revoke`,
                              { method: "POST" },
                              session.access_token
                            );
                            showToast(`Revoked device ${d.device_label}.`);
                            void loadAdmin();
                          } catch (err) {
                            showToast(err instanceof Error ? err.message : "Device revoke failed");
                          }
                        }}
                        className="rounded-lg border border-rose-300 px-3 py-1 font-semibold text-rose-700"
                      >
                        Revoke Device
                      </button>
                    )}
                  </div>
                ))}
              </div>
            </div>
          </div>
        )}

        {tab === "field_pol" && (
          <div className="grid gap-6 xl:grid-cols-3">
            <form onSubmit={savePolicies} className="rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs space-y-5 xl:col-span-2">
              <div className="flex items-center gap-2 text-sm font-bold text-[#0f2744]">
                <MapPin className="h-4 w-4 text-teal-700" /> Geofence Order Gate, Shop Closed Photos &amp; Presence
              </div>
              <div className="">
                <div className="grid gap-3 sm:grid-cols-2">
                  <label className="block font-semibold">
                    Geofence Radius (m)
                    <input
                      type="number"
                      value={policies.geofence_radius_m}
                      onChange={(e) =>
                        setPolicies({ ...policies, geofence_radius_m: Number(e.target.value) })
                      }
                      className="mt-1 w-full rounded-lg border border-slate-300 px-3 py-1.5 font-mono font-normal"
                    />
                  </label>
                  <label className="block font-semibold">
                    Offline WAL Retention (hours)
                    <input
                      type="number"
                      min={12}
                      value={policies.wal_retention_hours || 72}
                      onChange={(e) =>
                        setPolicies({ ...policies, wal_retention_hours: Number(e.target.value) })
                      }
                      className="mt-1 w-full rounded-lg border border-slate-300 px-3 py-1.5 font-mono font-normal"
                    />
                  </label>
                </div>
                <div className="mt-3 flex flex-wrap gap-4">
                  <label className="flex items-center gap-2 font-medium">
                    <input
                      type="checkbox"
                      checked={policies.enforce_geofence_block}
                      onChange={(e) =>
                        setPolicies({ ...policies, enforce_geofence_block: e.target.checked })
                      }
                    />
                    Hard-block orders outside perimeter
                  </label>
                  <label className="flex items-center gap-2 font-medium">
                    <input
                      type="checkbox"
                      checked={policies.require_shop_closed_photo}
                      onChange={(e) =>
                        setPolicies({ ...policies, require_shop_closed_photo: e.target.checked })
                      }
                    />
                    Require photo proof for Shop Closed
                  </label>
                </div>
              </div>

              <button
                type="submit"
                className="rounded-lg bg-teal-700 px-4 py-2 font-semibold text-white hover:bg-teal-800"
              >
                Save Field Policies
              </button>
            </form>

            <div className="rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs space-y-3">
              <div className="flex items-center gap-2 text-sm font-bold text-[#0f2744]">
                <Activity className="h-4 w-4 text-teal-700" /> Field Presence ({devices.filter((d) => d.status === "ACTIVE").length} active devices)
              </div>
              {devices.length === 0 ? (
                <p className="text-slate-500">No bound devices yet.</p>
              ) : (
                <div className="space-y-1.5">
                  {[...devices]
                    .sort((a, b) => (b.last_seen_at || "").localeCompare(a.last_seen_at || ""))
                    .map((d) => (
                      <div key={d.id} className="flex items-center justify-between gap-2 rounded bg-slate-50 px-2.5 py-1.5">
                        <span className="truncate">
                          <strong>{d.user_name}</strong> · {d.device_label}
                        </span>
                        <span className="shrink-0 font-mono text-[11px] text-slate-500">
                          {d.last_seen_at?.slice(0, 16).replace("T", " ") || "—"}
                        </span>
                      </div>
                    ))}
                </div>
              )}
            </div>
          </div>
        )}

        {tab === "analytics" && (
          <div className="space-y-6 text-xs">
            <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
              {[
                ["Active Users", `${activeUsersCount} / ${license?.max_active_users ?? "∞"}`],
                ["Sync Delegates", String(users.filter((u) => u.can_manage_sync).length)],
                ["Active Devices", String(devices.filter((d) => d.status === "ACTIVE").length)],
                ["AI Credit Balance", aiUsage ? String(aiUsage.ai_credit_balance) : "—"],
              ].map(([lbl, val]) => (
                <div key={lbl} className="rounded-2xl border border-slate-200 bg-white p-4 shadow-xs">
                  <div className="text-[11px] text-slate-500">{lbl}</div>
                  <div className="mt-1 font-mono text-lg font-bold text-[#0f2744]">{val}</div>
                </div>
              ))}
            </div>
            <div className="grid gap-6 lg:grid-cols-2">
              <div className="rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs space-y-3">
                <div className="flex items-center gap-2 text-sm font-bold text-[#0f2744]">
                  <BarChart3 className="h-4 w-4 text-teal-700" /> Users by Role
                </div>
                {TENANT_ROLES.map((r) => {
                  const n = users.filter((u) => u.role === r).length;
                  const pct = users.length ? Math.round((n / users.length) * 100) : 0;
                  return (
                    <div key={r}>
                      <div className="flex justify-between font-mono text-[11px]">
                        <span>{r}</span>
                        <span>{n}</span>
                      </div>
                      <div className="mt-1 h-2 rounded bg-slate-100">
                        <div className="h-2 rounded bg-teal-600" style={{ width: `${pct}%` }} />
                      </div>
                    </div>
                  );
                })}
              </div>
              <div className="rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs space-y-3">
                <div className="flex items-center gap-2 text-sm font-bold text-[#0f2744]">
                  <Activity className="h-4 w-4 text-teal-700" /> Recent AI Usage
                </div>
                {!aiUsage || aiUsage.recent_usage.length === 0 ? (
                  <p className="text-slate-500">No AI usage recorded yet.</p>
                ) : (
                  <table className="w-full text-left">
                    <thead className="text-slate-500">
                      <tr>
                        <th className="pb-2 pr-3">Operation</th>
                        <th className="pb-2 pr-3">Model</th>
                        <th className="pb-2 pr-3 text-right">Credits</th>
                        <th className="pb-2 text-right">When</th>
                      </tr>
                    </thead>
                    <tbody className="font-mono text-[11px]">
                      {aiUsage.recent_usage.slice(0, 10).map((r, i) => (
                        <tr key={i} className="border-t border-slate-100">
                          <td className="py-1.5 pr-3">{r.operation_type}</td>
                          <td className="py-1.5 pr-3">{r.model_id}</td>
                          <td className="py-1.5 pr-3 text-right">{r.credits_used}</td>
                          <td className="py-1.5 text-right">{r.created_at?.slice(0, 10)}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                )}
              </div>
            </div>
          </div>
        )}

        {tab === "billing" && (
          <div className="grid gap-3 text-xs sm:grid-cols-2 lg:grid-cols-4">
            <div className="rounded-2xl border border-slate-200 bg-white p-4 shadow-xs">
              <div className="flex items-center gap-1.5 text-[11px] text-slate-500">
                <Package className="h-3.5 w-3.5" /> Plan
              </div>
              <div className="mt-1 font-mono text-lg font-bold text-[#0f2744]">{license?.plan_tier || "DEV"}</div>
              <div className="text-[11px] text-slate-500">{license?.deployment_mode || "DEV"} · {license?.status || "UNCONFIGURED"}</div>
            </div>
            <div className="rounded-2xl border border-slate-200 bg-white p-4 shadow-xs">
              <div className="flex items-center gap-1.5 text-[11px] text-slate-500">
                <Users className="h-3.5 w-3.5" /> Seats
              </div>
              <div className="mt-1 font-mono text-lg font-bold text-[#0f2744]">
                {license?.active_users_count ?? activeUsersCount} / {license?.max_active_users ?? "∞"}
              </div>
            </div>
            <div className="rounded-2xl border border-teal-200 bg-teal-50 p-4 shadow-xs">
              <div className="flex items-center gap-1.5 text-[11px] text-teal-800">
                <Wallet className="h-3.5 w-3.5" /> AI Credits
              </div>
              <div className="mt-1 font-mono text-lg font-bold text-teal-900">{aiUsage ? aiUsage.ai_credit_balance : "—"}</div>
              <div className="text-[11px] text-teal-800">Top-up packs are added by the platform operator.</div>
            </div>
            <div className="rounded-2xl border border-emerald-200 bg-emerald-50 p-4 shadow-xs">
              <div className="flex items-center gap-1.5 text-[11px] text-emerald-800">
                <MessageSquare className="h-3.5 w-3.5" /> WhatsApp Credits
              </div>
              <div className="mt-1 font-mono text-lg font-bold text-emerald-900">—</div>
              <div className="text-[11px] text-emerald-800">WhatsApp packs are not provisioned yet.</div>
            </div>
          </div>
        )}

        {tab === "billing" && (
          <div className="grid gap-6 lg:grid-cols-2">
            <form
              onSubmit={async (e) => {
                e.preventDefault();
                if (!session) return;
                try {
                  const res = await apiFetch<{ license_id: string; status: string }>(
                    "/v1/admin/license",
                    { method: "POST", body: JSON.stringify({ token: licenseToken }) },
                    session.access_token
                  );
                  showToast(`Activated license ${res.license_id} (${res.status}).`);
                  setLicenseToken("");
                  void loadAdmin();
                } catch (err) {
                  showToast(err instanceof Error ? err.message : "License activation failed");
                }
              }}
              className="space-y-3 rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs"
            >
              <div className="flex items-center justify-between">
                <div className="flex items-center gap-2 text-sm font-bold text-[#0f2744]">
                  <Key className="h-4 w-4 text-teal-700" /> SaaS / On-Prem Ed25519 License
                </div>
                <span className="rounded-full bg-indigo-50 px-2.5 py-0.5 font-mono font-semibold text-indigo-700">
                  {license?.status || "UNCONFIGURED"}
                </span>
              </div>
              {license && (
                <div className="grid grid-cols-3 gap-2 rounded-xl bg-slate-50 p-3 font-mono text-[11px]">
                  <div>Mode: {license.deployment_mode || "DEV"}</div>
                  <div>
                    Seats: {license.active_users_count ?? 0}/{license.max_active_users ?? "∞"}
                  </div>
                  <div>Plan: {license.plan_tier || "DEV"}</div>
                </div>
              )}
              <textarea
                rows={3}
                value={licenseToken}
                onChange={(e) => setLicenseToken(e.target.value)}
                placeholder="Paste signed qsl1... token"
                className="w-full rounded-lg border border-slate-300 p-2.5 font-mono text-[11px]"
              />
              <button
                type="submit"
                className="rounded-lg bg-[#0f2744] px-4 py-2 font-semibold text-white"
              >
                Verify &amp; Activate License
              </button>
            </form>

            <div className="space-y-3 rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs">
              <div className="flex items-center gap-2 text-sm font-bold text-[#0f2744]">
                <Crown className="h-4 w-4 text-teal-700" /> Tenant Scope &amp; Platform Governance
              </div>
              <p className="text-slate-600">
                Multi-tenant provisioning, AI credit top-ups, retailer portal activation, and Ed25519 license signing are isolated to the OrderBeat Platform Operator console (
                <span className="font-mono font-semibold">QS-PLATFORM</span>).
              </p>
              <div className="rounded-xl bg-slate-50 p-3 text-[11px] text-slate-600">
                Current Tenant: <strong className="text-[#0f2744]">{session?.legal_name}</strong> (
                {session?.workspace_code}) · Role: <span className="font-mono">{session?.role}</span>
              </div>
              {isSuper && (
                <Link
                  href="/super-admin"
                  className="inline-flex items-center gap-1.5 rounded-lg bg-teal-700 px-3.5 py-2 font-semibold text-white hover:bg-teal-800"
                >
                  <Crown className="h-3.5 w-3.5" /> Open Platform Super-Admin Console
                </Link>
              )}
            </div>
          </div>
        )}

        {tab === "tenants" && (
          <div className="rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs">
            <div className="mb-4 flex items-center justify-between gap-2">
              <div className="flex items-center gap-2 text-sm font-bold text-[#0f2744]">
                <Crown className="h-4 w-4 text-teal-700" /> Tenant Directory, Active Seats &amp; Fleet Health ({tenants.length})
              </div>
              <Link href="/super-admin" className="rounded-lg bg-teal-700 px-3 py-1.5 font-semibold text-white hover:bg-teal-800">
                Onboard / Manage Tenants
              </Link>
            </div>
            {tenants.length === 0 ? (
              <p className="text-slate-500">No tenants found.</p>
            ) : (
              <table className="w-full text-left text-xs">
                <thead>
                  <tr className="border-b border-slate-200 text-slate-500">
                    <th className="pb-2 pr-4">Tenant</th>
                    <th className="pb-2 pr-4">Workspace</th>
                    <th className="pb-2 pr-4">Plan</th>
                    <th className="pb-2 pr-4">Seats</th>
                    <th className="pb-2 pr-4">Transport</th>
                    <th className="pb-2 pr-4">Status</th>
                  </tr>
                </thead>
                <tbody>
                  {tenants.map((t) => (
                    <tr key={t.id} className="border-b border-slate-100">
                      <td className="py-2 pr-4 font-medium">
                        {t.legal_name}
                        {t.is_platform_hq && (
                          <span className="ml-1.5 rounded bg-indigo-50 px-1.5 py-0.5 text-[10px] text-indigo-700">HQ</span>
                        )}
                      </td>
                      <td className="py-2 pr-4 font-mono text-slate-600">{t.workspace_code}</td>
                      <td className="py-2 pr-4 font-mono">{t.plan_tier || "—"}</td>
                      <td className="py-2 pr-4 font-mono">
                        {t.active_users_count} / {t.max_active_users || "∞"}
                      </td>
                      <td className="py-2 pr-4">{transportLabel(t.deployment_mode)}</td>
                      <td className="py-2 pr-4">
                        <span
                          className={`rounded px-1.5 py-0.5 text-[10px] font-semibold ${
                            t.is_read_only
                              ? "bg-rose-100 text-rose-700"
                              : t.license_status === "ACTIVE"
                                ? "bg-green-100 text-green-700"
                                : "bg-amber-100 text-amber-700"
                          }`}
                        >
                          {t.is_read_only ? "READ-ONLY" : t.license_status || "UNLICENSED"}
                        </span>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
          </div>
        )}

        {tab === "usage" && (
          <div className="rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs space-y-4">
            <div className="flex items-center gap-2 text-sm font-bold text-[#0f2744]">
              <BarChart3 className="h-4 w-4 text-teal-700" /> Per-Tenant Usage, Variable Cost &amp; Gross Margin
            </div>
            <div className="grid gap-3 sm:grid-cols-3">
              {[
                ["Active Seats", String(tenants.reduce((n, t) => n + (t.active_users_count || 0), 0))],
                ["Committed Vouchers", String(tenants.reduce((n, t) => n + (t.committed_vouchers_count || 0), 0))],
                ["AI Credits Outstanding", String(tenants.reduce((n, t) => n + (t.ai_credit_balance || 0), 0))],
              ].map(([lbl, val]) => (
                <div key={lbl} className="rounded-xl bg-slate-50 p-3">
                  <div className="text-[11px] text-slate-500">{lbl}</div>
                  <div className="mt-1 font-mono text-lg font-bold text-[#0f2744]">{val}</div>
                </div>
              ))}
            </div>
            <table className="w-full text-left text-xs">
              <thead>
                <tr className="border-b border-slate-200 text-slate-500">
                  <th className="pb-2 pr-4">Tenant</th>
                  <th className="pb-2 pr-4">Plan</th>
                  <th className="pb-2 pr-4 text-right">Seats Used</th>
                  <th className="pb-2 pr-4 text-right">Vouchers</th>
                  <th className="pb-2 pr-4 text-right">AI Credits Left</th>
                  <th className="pb-2 pr-4 text-right">Variable Cost</th>
                  <th className="pb-2 text-right">Gross Margin</th>
                </tr>
              </thead>
              <tbody className="font-mono">
                {tenants.map((t) => (
                  <tr key={t.id} className="border-b border-slate-100">
                    <td className="py-2 pr-4 font-sans font-medium">{t.legal_name}</td>
                    <td className="py-2 pr-4">{t.plan_tier || "—"}</td>
                    <td className="py-2 pr-4 text-right">{t.active_users_count}</td>
                    <td className="py-2 pr-4 text-right">{t.committed_vouchers_count}</td>
                    <td className="py-2 pr-4 text-right">{t.ai_credit_balance}</td>
                    <td className="py-2 pr-4 text-right text-slate-400">—</td>
                    <td className="py-2 text-right text-slate-400">—</td>
                  </tr>
                ))}
              </tbody>
            </table>
            <p className="text-[11px] text-slate-500">
              Variable cost and margin need the AI/WhatsApp/storage cost feed, which is not connected yet.
            </p>
          </div>
        )}

        {tab === "renewals" && (
          <div className="grid gap-6 lg:grid-cols-3">
            <div className="rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs space-y-3 lg:col-span-2">
              <div className="flex items-center gap-2 text-sm font-bold text-[#0f2744]">
                <CalendarClock className="h-4 w-4 text-teal-700" /> Subscription Renewals, Grace Alerts &amp; Trials
              </div>
              <table className="w-full text-left text-xs">
                <thead>
                  <tr className="border-b border-slate-200 text-slate-500">
                    <th className="pb-2 pr-4">Tenant</th>
                    <th className="pb-2 pr-4">Plan</th>
                    <th className="pb-2 pr-4">Expires</th>
                    <th className="pb-2 pr-4 text-right">Days Left</th>
                    <th className="pb-2">Alert</th>
                  </tr>
                </thead>
                <tbody>
                  {[...tenants]
                    .sort((a, b) => (daysUntil(a.license_expires_at) ?? 99999) - (daysUntil(b.license_expires_at) ?? 99999))
                    .map((t) => {
                      const d = daysUntil(t.license_expires_at);
                      const alert =
                        d === null ? "NO LICENSE" : d < 0 ? "EXPIRED / GRACE" : d <= 30 ? "RENEW SOON" : "OK";
                      return (
                        <tr key={t.id} className="border-b border-slate-100">
                          <td className="py-2 pr-4 font-medium">{t.legal_name}</td>
                          <td className="py-2 pr-4 font-mono">{t.plan_tier || "—"}</td>
                          <td className="py-2 pr-4 font-mono">{t.license_expires_at?.slice(0, 10) || "—"}</td>
                          <td className="py-2 pr-4 text-right font-mono">{d ?? "—"}</td>
                          <td className="py-2">
                            <span
                              className={`rounded px-1.5 py-0.5 text-[10px] font-semibold ${
                                alert === "OK"
                                  ? "bg-green-100 text-green-700"
                                  : alert === "RENEW SOON"
                                    ? "bg-amber-100 text-amber-700"
                                    : "bg-rose-100 text-rose-700"
                              }`}
                            >
                              {alert}
                            </span>
                          </td>
                        </tr>
                      );
                    })}
                </tbody>
              </table>
            </div>
            <div className="rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs space-y-3">
              <div className="flex items-center gap-2 text-sm font-bold text-[#0f2744]">
                <Wallet className="h-4 w-4 text-teal-700" /> Manual NEFT / UTR Approvals
              </div>
              <p className="text-slate-500">No pending NEFT/UTR submissions.</p>
              <p className="text-[11px] text-slate-500">
                The approval queue needs a payments endpoint, which is not built yet. Issue or extend licenses from the
                tenant console meanwhile.
              </p>
              <Link href="/super-admin" className="inline-flex rounded-lg bg-[#0f2744] px-3 py-1.5 font-semibold text-white">
                Open License Console
              </Link>
            </div>
          </div>
        )}

        {tab === "flags_sa" && (
          <div className="rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs space-y-3">
            <div className="flex items-center gap-2 text-sm font-bold text-[#0f2744]">
              <Flag className="h-4 w-4 text-teal-700" /> Platform Feature Flag Governance
            </div>
            <table className="w-full text-left text-xs">
              <thead>
                <tr className="border-b border-slate-200 text-slate-500">
                  <th className="pb-2 pr-4">Tenant</th>
                  <th className="pb-2 pr-4">Retailer Portal</th>
                  <th className="pb-2">Read-Only Freeze</th>
                </tr>
              </thead>
              <tbody>
                {tenants.map((t) => (
                  <tr key={t.id} className="border-b border-slate-100">
                    <td className="py-2 pr-4 font-medium">{t.legal_name}</td>
                    {(
                      [
                        ["retailer_portal_enabled", "Retailer portal"],
                        ["is_read_only", "Read-only freeze"],
                      ] as const
                    ).map(([flag, lbl]) => (
                      <td key={flag} className="py-2 pr-4">
                        <button
                          onClick={async () => {
                            if (!session) return;
                            try {
                              await apiFetch(
                                "/v1/super-admin/tenants",
                                {
                                  method: "PATCH",
                                  body: JSON.stringify({ company_id: t.id, [flag]: !t[flag] }),
                                },
                                session.access_token
                              );
                              showToast(`${lbl} ${t[flag] ? "off" : "on"} for ${t.legal_name}.`);
                              void loadRoleData();
                            } catch (err) {
                              showToast(err instanceof Error ? err.message : "Flag update failed");
                            }
                          }}
                          className={`rounded px-2 py-0.5 font-mono text-[11px] ${
                            t[flag] ? "bg-teal-50 text-teal-700" : "bg-slate-100 text-slate-500"
                          }`}
                        >
                          {t[flag] ? "ON" : "OFF"}
                        </button>
                      </td>
                    ))}
                  </tr>
                ))}
              </tbody>
            </table>
            <p className="text-[11px] text-slate-500">
              Other entitlements (AI, FY split, sync delegation) are set in each tenant&apos;s signed license.
            </p>
          </div>
        )}

        {tab === "tcp" && (
          <div className="grid gap-6 lg:grid-cols-2">
            <div className="rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs space-y-3">
              <div className="flex items-center gap-2 text-sm font-bold text-[#0f2744]">
                <ShieldCheck className="h-4 w-4 text-teal-700" /> Compiled .tcp TDL Build Signing
              </div>
              <p className="text-slate-500">No signed .tcp builds yet.</p>
              <p className="text-[11px] text-slate-500">
                Build upload, signing and verification need a TDL build pipeline endpoint, which is not built yet.
              </p>
            </div>
            <div className="rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs space-y-3">
              <div className="flex items-center gap-2 text-sm font-bold text-[#0f2744]">
                <RefreshCw className="h-4 w-4 text-teal-700" /> Canary OTA Rollout
              </div>
              <div className="grid grid-cols-3 gap-2 font-mono text-[11px]">
                {["STABLE", "BETA", "LOCKED"].map((ch) => (
                  <div key={ch} className="rounded-xl bg-slate-50 p-3 text-center font-semibold">
                    {ch}
                  </div>
                ))}
              </div>
              <p className="text-[11px] text-slate-500">
                Each tenant license carries an OTA channel. Rollout controls arrive with the build pipeline.
              </p>
            </div>
          </div>
        )}

      </div>

      {toast && (
        <div className="fixed right-5 bottom-5 z-50 rounded-xl border border-teal-400 bg-[#0f2744] px-4 py-2.5 text-xs font-semibold text-white shadow-lg">
          {toast}
        </div>
      )}
    </AppShell>
  );
}
