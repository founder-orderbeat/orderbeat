"use client";

import { useCallback, useEffect, useRef, useState } from "react";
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
  ai_daily_credit_cap?: number | null;
  ai_credits_used_today?: number;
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
  wa_credit_balance?: number;
  trial_ends_at?: string;
  ota_channel?: string;
  agent_last_seen_at?: string;
  sync_halted?: boolean;
}

interface PackRow {
  pack_code: string;
  credit_type: string;
  credits: number;
  price_inr: number;
  active: boolean;
}

interface BillingState {
  ai_credit_balance: number;
  wa_credit_balance: number;
  ai_credits_used_30d: number;
  wa_messages_used_30d: number;
  trial_ends_at: string;
  packs: PackRow[];
  pack_history: { credit_type: string; credits: number; amount_inr: number; source: string; created_at: string }[];
}

interface PaymentRow {
  id: string;
  company_id: string;
  legal_name?: string;
  purpose: string;
  pack_code?: string;
  renewal_days: number;
  amount_inr: number;
  utr_reference: string;
  status: string;
  review_note?: string;
  submitted_at: string;
  reviewed_at?: string;
}

interface FlagDef {
  flag_key: string;
  description: string;
  default_enabled: boolean;
}

interface TenantFlagsRow {
  company_id: string;
  legal_name: string;
  flags: Record<string, boolean>;
  overrides: Record<string, boolean>;
}

interface UsageRow {
  company_id: string;
  workspace_code: string;
  legal_name: string;
  plan_tier: string;
  active_seats: number;
  ai_credits_used: number;
  wa_messages_used: number;
  storage_mb: number;
  revenue_inr: number;
  variable_cost_inr: number;
  gross_margin_inr: number;
  gross_margin_pct: number;
}

interface UsageState {
  days: number;
  items: UsageRow[];
  totals: {
    active_seats: number;
    ai_credits_used: number;
    wa_messages_used: number;
    revenue_inr: number;
    variable_cost_inr: number;
    gross_margin_inr: number;
    gross_margin_pct: number;
  };
}

interface PricingState {
  unit_costs: Record<string, number>;
  plan_prices: { plan_tier: string; seat_price_inr_month: number }[];
  packs: PackRow[];
}

interface TCPBuild {
  id: string;
  version: string;
  sha256_hex: string;
  size_bytes: number;
  signature_b64: string;
  release_notes: string;
  channel: string;
  rollout_percent: number;
  created_at: string;
}

const inr = (n: number) => `₹${(n || 0).toLocaleString("en-IN", { maximumFractionDigits: 2 })}`;

async function fileToBase64(f: File): Promise<string> {
  const bytes = new Uint8Array(await f.arrayBuffer());
  let bin = "";
  for (let i = 0; i < bytes.length; i += 0x8000) {
    bin += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  }
  return btoa(bin);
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
  const [billing, setBilling] = useState<BillingState | null>(null);
  const [payments, setPayments] = useState<PaymentRow[]>([]);
  const [tenantFlags, setTenantFlags] = useState<Record<string, boolean>>({});
  const [payPurpose, setPayPurpose] = useState("AI_PACK");
  const [payPack, setPayPack] = useState("AI_1K");
  const [payDays, setPayDays] = useState(365);
  const [payAmount, setPayAmount] = useState(0);
  const [payUTR, setPayUTR] = useState("");
  const [usage, setUsage] = useState<UsageState | null>(null);
  const [usageDays, setUsageDays] = useState(30);
  const [pricing, setPricing] = useState<PricingState | null>(null);
  const [saPayments, setSaPayments] = useState<PaymentRow[]>([]);
  const [flagDefs, setFlagDefs] = useState<FlagDef[]>([]);
  const [flagRows, setFlagRows] = useState<TenantFlagsRow[]>([]);
  const [newFlagKey, setNewFlagKey] = useState("");
  const [newFlagDesc, setNewFlagDesc] = useState("");
  const [tcpBuilds, setTcpBuilds] = useState<TCPBuild[]>([]);
  const [tcpChannels, setTcpChannels] = useState<Record<string, number>>({});
  const [tcpVersion, setTcpVersion] = useState("");
  const [tcpNotes, setTcpNotes] = useState("");
  const [tcpFile, setTcpFile] = useState<File | null>(null);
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
    if (!allowed.includes(tab)) {
      const q = new URLSearchParams(window.location.search).get("tab") as AdminTab | null;
      setTab(q && allowed.includes(q) ? q : allowed[0]);
    }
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

  const loadSuper = useCallback(async () => {
    if (!session || session.role !== "SUPER_ADMIN") return;
    const tk = session.access_token;
    const [us, pr, pa, fl, tb] = await Promise.allSettled([
      apiFetch<UsageState>(`/v1/super-admin/usage?days=${usageDays}`, {}, tk),
      apiFetch<PricingState>("/v1/super-admin/pricing", {}, tk),
      apiFetch<{ items: PaymentRow[] }>("/v1/super-admin/payments", {}, tk),
      apiFetch<{ definitions: FlagDef[]; items: TenantFlagsRow[] }>("/v1/super-admin/feature-flags", {}, tk),
      apiFetch<{ items: TCPBuild[]; tenant_channels: Record<string, number> }>("/v1/super-admin/tcp-builds", {}, tk),
    ]);
    if (us.status === "fulfilled") setUsage(us.value);
    if (pr.status === "fulfilled") setPricing(pr.value);
    if (pa.status === "fulfilled") setSaPayments(pa.value.items || []);
    if (fl.status === "fulfilled") {
      setFlagDefs(fl.value.definitions || []);
      setFlagRows(fl.value.items || []);
    }
    if (tb.status === "fulfilled") {
      setTcpBuilds(tb.value.items || []);
      setTcpChannels(tb.value.tenant_channels || {});
    }
  }, [session, usageDays]);

  useEffect(() => {
    if (!loading && session) {
      void loadRoleData();
      void loadSuper();
    }
  }, [loading, session, loadRoleData, loadSuper]);

  const superCall = useCallback(
    async (path: string, method: string, body: unknown, okMsg: string) => {
      if (!session) return;
      try {
        await apiFetch(path, { method, body: JSON.stringify(body) }, session.access_token);
        showToastRef.current(okMsg);
        void loadRoleData();
        void loadSuper();
      } catch (err) {
        showToastRef.current(err instanceof Error ? err.message : "Request failed");
      }
    },
    [session, loadRoleData, loadSuper]
  );
  const showToastRef = useRef<(m: string) => void>(() => {});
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
  showToastRef.current = showToast;

  const loadAdmin = useCallback(async () => {
    if (!session) return;
    const tk = session.access_token;
    const [u, dv, ak, p, l, al, ai, bl, pm, ff] = await Promise.allSettled([
      apiFetch<{ items: AdminUser[] }>("/v1/admin/users", {}, tk),
      apiFetch<{ items: DeviceRow[] }>("/v1/admin/devices", {}, tk),
      apiFetch<{ items: AgentKeyRow[] }>("/v1/admin/agent-keys", {}, tk),
      apiFetch<PolicyState>("/v1/admin/policies", {}, tk),
      apiFetch<LicenseState>("/v1/admin/license", {}, tk),
      apiFetch<{ items: AliasRow[] }>("/v1/master-aliases", {}, tk),
      apiFetch<AIUsageState>("/v1/ai/usage", {}, tk),
      apiFetch<BillingState>("/v1/admin/billing", {}, tk),
      apiFetch<{ items: PaymentRow[] }>("/v1/admin/payments", {}, tk),
      apiFetch<{ flags: Record<string, boolean> }>("/v1/admin/feature-flags", {}, tk),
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
    if (bl.status === "fulfilled") setBilling(bl.value);
    if (pm.status === "fulfilled") setPayments(pm.value.items || []);
    if (ff.status === "fulfilled") setTenantFlags(ff.value.flags || {});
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
<div className="flex items-center gap-1.5">
                            <input
                              key={`${u.id}-${u.ai_daily_credit_cap ?? "none"}`}
                              type="number"
                              min={0}
                              defaultValue={u.ai_daily_credit_cap ?? ""}
                              placeholder="∞"
                              title="Daily AI credit cap (blank = no cap, draws from tenant pool)"
                              onBlur={(e) => {
                                const raw = e.target.value.trim();
                                const next = raw === "" ? null : Number(raw);
                                if (next === (u.ai_daily_credit_cap ?? null)) return;
                                void patchUser(
                                  u.id,
                                  next === null ? { clear_ai_daily_credit_cap: true } : { ai_daily_credit_cap: next },
                                  next === null ? `Removed AI cap for ${u.full_name}.` : `AI cap for ${u.full_name}: ${next}/day.`
                                );
                              }}
                              className="w-16 rounded border border-slate-300 px-1.5 py-0.5 font-mono text-[11px]"
                            />
                            <span className="font-mono text-[10px] text-slate-500">used {u.ai_credits_used_today ?? 0} today</span>
                          </div>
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
          <div className="space-y-6 text-xs">
            <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
              <div className="rounded-2xl border border-slate-200 bg-white p-4 shadow-xs">
                <div className="flex items-center gap-1.5 text-[11px] text-slate-500">
                  <Package className="h-3.5 w-3.5" /> Plan
                </div>
                <div className="mt-1 font-mono text-lg font-bold text-[#0f2744]">{license?.plan_tier || "DEV"}</div>
                <div className="text-[11px] text-slate-500">
                  {license?.deployment_mode || "DEV"} · {license?.status || "UNCONFIGURED"}
                  {billing?.trial_ends_at ? ` · Trial until ${billing.trial_ends_at.slice(0, 10)}` : ""}
                </div>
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
                <div className="mt-1 font-mono text-lg font-bold text-teal-900">{billing?.ai_credit_balance ?? aiUsage?.ai_credit_balance ?? "—"}</div>
                <div className="text-[11px] text-teal-800">{billing?.ai_credits_used_30d ?? 0} used in last 30 days</div>
              </div>
              <div className="rounded-2xl border border-emerald-200 bg-emerald-50 p-4 shadow-xs">
                <div className="flex items-center gap-1.5 text-[11px] text-emerald-800">
                  <MessageSquare className="h-3.5 w-3.5" /> WhatsApp Credits
                </div>
                <div className="mt-1 font-mono text-lg font-bold text-emerald-900">{billing?.wa_credit_balance ?? "—"}</div>
                <div className="text-[11px] text-emerald-800">{billing?.wa_messages_used_30d ?? 0} messages in last 30 days</div>
              </div>
            </div>

            <div className="grid gap-6 lg:grid-cols-3">
              <form
                onSubmit={async (e) => {
                  e.preventDefault();
                  if (!session) return;
                  try {
                    await apiFetch(
                      "/v1/admin/payments",
                      {
                        method: "POST",
                        body: JSON.stringify(
                          payPurpose === "RENEWAL"
                            ? { purpose: "RENEWAL", renewal_days: payDays, amount_inr: payAmount, utr_reference: payUTR }
                            : { purpose: payPurpose, pack_code: payPack, utr_reference: payUTR }
                        ),
                      },
                      session.access_token
                    );
                    showToast(`Submitted UTR ${payUTR} for platform approval.`);
                    setPayUTR("");
                    void loadAdmin();
                  } catch (err) {
                    showToast(err instanceof Error ? err.message : "Payment submission failed");
                  }
                }}
                className="rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs space-y-3"
              >
                <div className="flex items-center gap-2 text-sm font-bold text-[#0f2744]">
                  <Wallet className="h-4 w-4 text-teal-700" /> Top-Up Packs &amp; Renewal via NEFT
                </div>
                <label className="block font-semibold">
                  Purpose
                  <select
                    value={payPurpose}
                    onChange={(e) => {
                      setPayPurpose(e.target.value);
                      const first = (billing?.packs || []).find(
                        (p) => p.active && p.credit_type === (e.target.value === "WA_PACK" ? "WHATSAPP" : "AI")
                      );
                      if (first) setPayPack(first.pack_code);
                    }}
                    className="mt-1 w-full rounded-lg border border-slate-300 px-2 py-1.5 font-normal"
                  >
                    <option value="AI_PACK">AI credit pack</option>
                    <option value="WA_PACK">WhatsApp credit pack</option>
                    <option value="RENEWAL">Subscription renewal</option>
                  </select>
                </label>
                {payPurpose === "RENEWAL" ? (
                  <div className="grid grid-cols-2 gap-2">
                    <label className="block font-semibold">
                      Days
                      <input type="number" min={1} value={payDays} onChange={(e) => setPayDays(Number(e.target.value))} className="mt-1 w-full rounded-lg border border-slate-300 px-2 py-1.5 font-mono font-normal" />
                    </label>
                    <label className="block font-semibold">
                      Amount (₹)
                      <input type="number" min={1} value={payAmount} onChange={(e) => setPayAmount(Number(e.target.value))} className="mt-1 w-full rounded-lg border border-slate-300 px-2 py-1.5 font-mono font-normal" />
                    </label>
                  </div>
                ) : (
                  <label className="block font-semibold">
                    Pack
                    <select value={payPack} onChange={(e) => setPayPack(e.target.value)} className="mt-1 w-full rounded-lg border border-slate-300 px-2 py-1.5 font-normal">
                      {(billing?.packs || [])
                        .filter((p) => p.active && p.credit_type === (payPurpose === "WA_PACK" ? "WHATSAPP" : "AI"))
                        .map((p) => (
                          <option key={p.pack_code} value={p.pack_code}>
                            {p.pack_code} · {p.credits.toLocaleString("en-IN")} credits · {inr(p.price_inr)}
                          </option>
                        ))}
                    </select>
                  </label>
                )}
                <label className="block font-semibold">
                  NEFT / UTR reference
                  <input value={payUTR} onChange={(e) => setPayUTR(e.target.value)} placeholder="e.g. HDFCN52026113012345" className="mt-1 w-full rounded-lg border border-slate-300 px-2 py-1.5 font-mono font-normal" />
                </label>
                <button type="submit" className="rounded-lg bg-[#0f2744] px-4 py-2 font-semibold text-white">
                  Submit for Approval
                </button>
              </form>

              <div className="rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs space-y-3 lg:col-span-2">
                <div className="text-sm font-bold text-[#0f2744]">Payments &amp; Pack History</div>
                {payments.length === 0 ? (
                  <p className="text-slate-500">No NEFT/UTR submissions yet.</p>
                ) : (
                  <table className="w-full text-left">
                    <thead className="text-slate-500">
                      <tr>
                        <th className="pb-2 pr-3">Submitted</th>
                        <th className="pb-2 pr-3">Purpose</th>
                        <th className="pb-2 pr-3">UTR</th>
                        <th className="pb-2 pr-3 text-right">Amount</th>
                        <th className="pb-2">Status</th>
                      </tr>
                    </thead>
                    <tbody className="font-mono text-[11px]">
                      {payments.map((p) => (
                        <tr key={p.id} className="border-t border-slate-100">
                          <td className="py-1.5 pr-3">{p.submitted_at.slice(0, 10)}</td>
                          <td className="py-1.5 pr-3">{p.purpose === "RENEWAL" ? `RENEWAL ${p.renewal_days}d` : p.pack_code}</td>
                          <td className="py-1.5 pr-3">{p.utr_reference}</td>
                          <td className="py-1.5 pr-3 text-right">{inr(p.amount_inr)}</td>
                          <td className="py-1.5" title={p.review_note || ""}>{p.status}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                )}
                {(billing?.pack_history || []).length > 0 && (
                  <div className="space-y-1 font-mono text-[11px] text-slate-600">
                    {billing!.pack_history.slice(0, 8).map((h, i) => (
                      <div key={i}>
                        {h.created_at.slice(0, 10)} · +{h.credits} {h.credit_type} · {h.source}
                        {h.amount_inr ? ` · ${inr(h.amount_inr)}` : ""}
                      </div>
                    ))}
                  </div>
                )}
                <div className="border-t border-slate-100 pt-3">
                  <div className="mb-2 font-semibold text-[#0f2744]">Provisioned Modules</div>
                  <div className="flex flex-wrap gap-1.5">
                    {Object.entries(tenantFlags).map(([k, v]) => (
                      <span key={k} className={`rounded px-2 py-0.5 font-mono text-[10px] ${v ? "bg-teal-50 text-teal-700" : "bg-slate-100 text-slate-400 line-through"}`}>
                        {k}
                      </span>
                    ))}
                  </div>
                </div>
              </div>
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
                <Crown className="h-4 w-4 text-teal-700" /> Tenant Directory, Active Seats &amp; Tally Fleet Health ({tenants.length})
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
                    <th className="pb-2 pr-4">Plan</th>
                    <th className="pb-2 pr-4">Seats</th>
                    <th className="pb-2 pr-4">Transport</th>
                    <th className="pb-2 pr-4">Tally Agent</th>
                    <th className="pb-2 pr-4 text-right">AI / WA Credits</th>
                    <th className="pb-2 pr-4">Status</th>
                    <th className="pb-2">Break-Glass</th>
                  </tr>
                </thead>
                <tbody>
                  {tenants.map((t) => {
                    const seenH = t.agent_last_seen_at ? (Date.now() - Date.parse(t.agent_last_seen_at)) / 3600000 : null;
                    return (
                      <tr key={t.id} className="border-b border-slate-100">
                        <td className="py-2 pr-4 font-medium">
                          {t.legal_name}
                          {t.is_platform_hq && <span className="ml-1.5 rounded bg-indigo-50 px-1.5 py-0.5 text-[10px] text-indigo-700">HQ</span>}
                          <div className="font-mono text-[10px] text-slate-500">{t.workspace_code}</div>
                        </td>
                        <td className="py-2 pr-4 font-mono">{t.plan_tier || "—"}</td>
                        <td className="py-2 pr-4 font-mono">{t.active_users_count} / {t.max_active_users || "∞"}</td>
                        <td className="py-2 pr-4">{transportLabel(t.deployment_mode)}</td>
                        <td className="py-2 pr-4">
                          <span className={`rounded px-1.5 py-0.5 text-[10px] font-semibold ${seenH === null ? "bg-slate-100 text-slate-500" : seenH < 1 ? "bg-green-100 text-green-700" : seenH < 24 ? "bg-amber-100 text-amber-700" : "bg-rose-100 text-rose-700"}`}>
                            {seenH === null ? "NEVER SEEN" : seenH < 1 ? "ONLINE" : `${Math.round(seenH)}h ago`}
                          </span>
                          {t.sync_halted && <span className="ml-1 rounded bg-rose-100 px-1.5 py-0.5 text-[10px] font-semibold text-rose-700">SYNC HALTED</span>}
                        </td>
                        <td className="py-2 pr-4 text-right font-mono">{t.ai_credit_balance} / {t.wa_credit_balance ?? 0}</td>
                        <td className="py-2 pr-4">
                          <span className={`rounded px-1.5 py-0.5 text-[10px] font-semibold ${t.is_read_only ? "bg-rose-100 text-rose-700" : t.license_status === "ACTIVE" ? "bg-green-100 text-green-700" : "bg-amber-100 text-amber-700"}`}>
                            {t.is_read_only ? "READ-ONLY" : t.license_status || "UNLICENSED"}
                          </span>
                        </td>
                        <td className="py-2">
                          {!t.is_platform_hq && (
                            <button
                              onClick={() => void superCall("/v1/super-admin/tenants", "PATCH", { company_id: t.id, is_read_only: !t.is_read_only }, `${t.is_read_only ? "Unfroze" : "Froze"} ${t.legal_name}.`)}
                              className="rounded border border-rose-300 px-2 py-0.5 text-[11px] font-semibold text-rose-700"
                            >
                              {t.is_read_only ? "Unfreeze" : "Freeze"}
                            </button>
                          )}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            )}
          </div>
        )}

        {tab === "usage" && (
          <div className="space-y-6 text-xs">
            <div className="rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs space-y-4">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex items-center gap-2 text-sm font-bold text-[#0f2744]">
                  <BarChart3 className="h-4 w-4 text-teal-700" /> Per-Tenant Usage, Variable AI/WA/Storage Cost &amp; Gross Margin
                </div>
                <select value={usageDays} onChange={(e) => setUsageDays(Number(e.target.value))} className="rounded-lg border border-slate-300 px-2 py-1">
                  {[7, 30, 90, 365].map((d) => (
                    <option key={d} value={d}>Last {d} days</option>
                  ))}
                </select>
              </div>
              <div className="grid gap-3 sm:grid-cols-4">
                {[
                  ["Revenue", inr(usage?.totals.revenue_inr ?? 0)],
                  ["Variable Cost", inr(usage?.totals.variable_cost_inr ?? 0)],
                  ["Gross Margin", inr(usage?.totals.gross_margin_inr ?? 0)],
                  ["Margin %", `${(usage?.totals.gross_margin_pct ?? 0).toFixed(1)}%`],
                ].map(([lbl, val]) => (
                  <div key={lbl} className="rounded-xl bg-slate-50 p-3">
                    <div className="text-[11px] text-slate-500">{lbl}</div>
                    <div className="mt-1 font-mono text-lg font-bold text-[#0f2744]">{val}</div>
                  </div>
                ))}
              </div>
              <table className="w-full text-left">
                <thead>
                  <tr className="border-b border-slate-200 text-slate-500">
                    <th className="pb-2 pr-3">Tenant</th>
                    <th className="pb-2 pr-3">Plan</th>
                    <th className="pb-2 pr-3 text-right">Seats</th>
                    <th className="pb-2 pr-3 text-right">AI Credits</th>
                    <th className="pb-2 pr-3 text-right">WA Msgs</th>
                    <th className="pb-2 pr-3 text-right">Storage MB</th>
                    <th className="pb-2 pr-3 text-right">Revenue</th>
                    <th className="pb-2 pr-3 text-right">Var. Cost</th>
                    <th className="pb-2 text-right">Margin</th>
                  </tr>
                </thead>
                <tbody className="font-mono">
                  {(usage?.items || []).map((u) => (
                    <tr key={u.company_id} className="border-b border-slate-100">
                      <td className="py-2 pr-3 font-sans font-medium">{u.legal_name}</td>
                      <td className="py-2 pr-3">{u.plan_tier || "—"}</td>
                      <td className="py-2 pr-3 text-right">{u.active_seats}</td>
                      <td className="py-2 pr-3 text-right">{u.ai_credits_used}</td>
                      <td className="py-2 pr-3 text-right">{u.wa_messages_used}</td>
                      <td className="py-2 pr-3 text-right">{u.storage_mb}</td>
                      <td className="py-2 pr-3 text-right">{inr(u.revenue_inr)}</td>
                      <td className="py-2 pr-3 text-right">{inr(u.variable_cost_inr)}</td>
                      <td className={`py-2 text-right ${u.gross_margin_inr < 0 ? "text-rose-700" : "text-emerald-700"}`}>
                        {inr(u.gross_margin_inr)} ({u.gross_margin_pct.toFixed(0)}%)
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>

            {pricing && (
              <form
                onSubmit={(e) => {
                  e.preventDefault();
                  void superCall("/v1/super-admin/pricing", "PUT", pricing, "Saved platform pricing.");
                }}
                className="rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs space-y-3"
              >
                <div className="text-sm font-bold text-[#0f2744]">Unit Costs, Seat Prices &amp; Packs</div>
                <div className="grid gap-3 sm:grid-cols-3">
                  {Object.entries(pricing.unit_costs).map(([k, v]) => (
                    <label key={k} className="block font-semibold">
                      {k} cost (₹)
                      <input type="number" step="0.01" min={0} value={v} onChange={(e) => setPricing({ ...pricing, unit_costs: { ...pricing.unit_costs, [k]: Number(e.target.value) } })} className="mt-1 w-full rounded-lg border border-slate-300 px-2 py-1.5 font-mono font-normal" />
                    </label>
                  ))}
                </div>
                <div className="grid gap-3 sm:grid-cols-4">
                  {pricing.plan_prices.map((p, i) => (
                    <label key={p.plan_tier} className="block font-semibold">
                      {p.plan_tier} seat / month (₹)
                      <input type="number" min={0} value={p.seat_price_inr_month} onChange={(e) => { const next = [...pricing.plan_prices]; next[i] = { ...p, seat_price_inr_month: Number(e.target.value) }; setPricing({ ...pricing, plan_prices: next }); }} className="mt-1 w-full rounded-lg border border-slate-300 px-2 py-1.5 font-mono font-normal" />
                    </label>
                  ))}
                </div>
                <div className="grid gap-3 sm:grid-cols-4">
                  {pricing.packs.map((p, i) => (
                    <label key={p.pack_code} className="block font-semibold">
                      {p.pack_code} ({p.credits} {p.credit_type}) ₹
                      <input type="number" min={0} value={p.price_inr} onChange={(e) => { const next = [...pricing.packs]; next[i] = { ...p, price_inr: Number(e.target.value) }; setPricing({ ...pricing, packs: next }); }} className="mt-1 w-full rounded-lg border border-slate-300 px-2 py-1.5 font-mono font-normal" />
                    </label>
                  ))}
                </div>
                <button type="submit" className="rounded-lg bg-[#0f2744] px-4 py-2 font-semibold text-white">Save Pricing</button>
              </form>
            )}
          </div>
        )}

        {tab === "renewals" && (
          <div className="space-y-6 text-xs">
            <div className="rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs space-y-3">
              <div className="flex items-center gap-2 text-sm font-bold text-[#0f2744]">
                <CalendarClock className="h-4 w-4 text-teal-700" /> Subscription Renewals, Grace Alerts &amp; Trials
              </div>
              <table className="w-full text-left">
                <thead>
                  <tr className="border-b border-slate-200 text-slate-500">
                    <th className="pb-2 pr-4">Tenant</th>
                    <th className="pb-2 pr-4">Plan</th>
                    <th className="pb-2 pr-4">Expires</th>
                    <th className="pb-2 pr-4 text-right">Days Left</th>
                    <th className="pb-2 pr-4">Alert</th>
                    <th className="pb-2 pr-4">Trial</th>
                    <th className="pb-2">Actions</th>
                  </tr>
                </thead>
                <tbody>
                  {[...tenants]
                    .filter((t) => !t.is_platform_hq)
                    .sort((a, b) => (daysUntil(a.license_expires_at) ?? 99999) - (daysUntil(b.license_expires_at) ?? 99999))
                    .map((t) => {
                      const d = daysUntil(t.license_expires_at);
                      const trialD = daysUntil(t.trial_ends_at);
                      const alert = d === null ? "NO LICENSE" : d < 0 ? "EXPIRED / GRACE" : d <= 30 ? "RENEW SOON" : "OK";
                      return (
                        <tr key={t.id} className="border-b border-slate-100">
                          <td className="py-2 pr-4 font-medium">{t.legal_name}</td>
                          <td className="py-2 pr-4 font-mono">{t.plan_tier || "—"}</td>
                          <td className="py-2 pr-4 font-mono">{t.license_expires_at?.slice(0, 10) || "—"}</td>
                          <td className="py-2 pr-4 text-right font-mono">{d ?? "—"}</td>
                          <td className="py-2 pr-4">
                            <span className={`rounded px-1.5 py-0.5 text-[10px] font-semibold ${alert === "OK" ? "bg-green-100 text-green-700" : alert === "RENEW SOON" ? "bg-amber-100 text-amber-700" : "bg-rose-100 text-rose-700"}`}>{alert}</span>
                          </td>
                          <td className="py-2 pr-4 font-mono">{trialD !== null && trialD > 0 ? `${trialD}d left` : "—"}</td>
                          <td className="py-2">
                            <div className="flex gap-1.5">
                              <button onClick={() => void superCall(`/v1/super-admin/tenants/${t.id}/trial`, "POST", { days: 14 }, `Started 14-day trial for ${t.legal_name}.`)} className="rounded border border-slate-300 px-2 py-0.5 text-[11px] font-semibold">14d Trial</button>
                              {trialD !== null && trialD > 0 && (
                                <button onClick={() => void superCall(`/v1/super-admin/tenants/${t.id}/trial`, "POST", { days: 0 }, `Ended trial for ${t.legal_name}.`)} className="rounded border border-slate-300 px-2 py-0.5 text-[11px] font-semibold">End Trial</button>
                              )}
                            </div>
                          </td>
                        </tr>
                      );
                    })}
                </tbody>
              </table>
            </div>
            <div className="rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs space-y-3">
              <div className="flex items-center gap-2 text-sm font-bold text-[#0f2744]">
                <Wallet className="h-4 w-4 text-teal-700" /> Manual NEFT / UTR Approvals ({saPayments.filter((p) => p.status === "PENDING").length} pending)
              </div>
              {saPayments.length === 0 ? (
                <p className="text-slate-500">No NEFT/UTR submissions.</p>
              ) : (
                <table className="w-full text-left">
                  <thead className="text-slate-500">
                    <tr>
                      <th className="pb-2 pr-3">Submitted</th>
                      <th className="pb-2 pr-3">Tenant</th>
                      <th className="pb-2 pr-3">Purpose</th>
                      <th className="pb-2 pr-3">UTR</th>
                      <th className="pb-2 pr-3 text-right">Amount</th>
                      <th className="pb-2 pr-3">Status</th>
                      <th className="pb-2">Review</th>
                    </tr>
                  </thead>
                  <tbody className="font-mono text-[11px]">
                    {saPayments.map((p) => (
                      <tr key={p.id} className="border-t border-slate-100">
                        <td className="py-1.5 pr-3">{p.submitted_at.slice(0, 10)}</td>
                        <td className="py-1.5 pr-3 font-sans">{p.legal_name}</td>
                        <td className="py-1.5 pr-3">{p.purpose === "RENEWAL" ? `RENEWAL ${p.renewal_days}d` : p.pack_code}</td>
                        <td className="py-1.5 pr-3">{p.utr_reference}</td>
                        <td className="py-1.5 pr-3 text-right">{inr(p.amount_inr)}</td>
                        <td className="py-1.5 pr-3">{p.status}</td>
                        <td className="py-1.5">
                          {p.status === "PENDING" && (
                            <div className="flex gap-1.5">
                              <button onClick={() => void superCall(`/v1/super-admin/payments/${p.id}/review`, "POST", { company_id: p.company_id, decision: "APPROVED" }, `Approved UTR ${p.utr_reference}.`)} className="rounded bg-teal-700 px-2 py-0.5 font-sans font-semibold text-white">Approve</button>
                              <button
                                onClick={() => {
                                  const note = window.prompt("Reason for rejection?") || "";
                                  void superCall(`/v1/super-admin/payments/${p.id}/review`, "POST", { company_id: p.company_id, decision: "REJECTED", note }, `Rejected UTR ${p.utr_reference}.`);
                                }}
                                className="rounded border border-rose-300 px-2 py-0.5 font-sans font-semibold text-rose-700"
                              >
                                Reject
                              </button>
                            </div>
                          )}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              )}
            </div>
          </div>
        )}

        {tab === "flags_sa" && (
          <div className="space-y-6 text-xs">
            <div className="rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs space-y-3 overflow-x-auto">
              <div className="flex items-center gap-2 text-sm font-bold text-[#0f2744]">
                <Flag className="h-4 w-4 text-teal-700" /> Platform Feature Flag Governance
              </div>
              <table className="w-full text-left">
                <thead>
                  <tr className="border-b border-slate-200 text-slate-500">
                    <th className="pb-2 pr-3">Tenant</th>
                    <th className="pb-2 pr-3">retailer_portal</th>
                    {flagDefs.map((f) => (
                      <th key={f.flag_key} className="pb-2 pr-3" title={f.description}>{f.flag_key}</th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {flagRows.map((row) => {
                    const t = tenants.find((x) => x.id === row.company_id);
                    return (
                      <tr key={row.company_id} className="border-b border-slate-100">
                        <td className="py-2 pr-3 font-medium">{row.legal_name}</td>
                        <td className="py-2 pr-3">
                          {t && (
                            <button onClick={() => void superCall("/v1/super-admin/tenants", "PATCH", { company_id: t.id, retailer_portal_enabled: !t.retailer_portal_enabled }, `Retailer portal ${t.retailer_portal_enabled ? "off" : "on"} for ${t.legal_name}.`)} className={`rounded px-2 py-0.5 font-mono text-[11px] ${t.retailer_portal_enabled ? "bg-teal-50 text-teal-700" : "bg-slate-100 text-slate-500"}`}>
                              {t.retailer_portal_enabled ? "ON" : "OFF"}
                            </button>
                          )}
                        </td>
                        {flagDefs.map((f) => {
                          const on = row.flags[f.flag_key];
                          const overridden = f.flag_key in row.overrides;
                          return (
                            <td key={f.flag_key} className="py-2 pr-3">
                              <div className="flex items-center gap-1">
                                <button onClick={() => void superCall("/v1/super-admin/feature-flags", "PUT", { company_id: row.company_id, flag_key: f.flag_key, enabled: !on }, `${f.flag_key} ${on ? "off" : "on"} for ${row.legal_name}.`)} className={`rounded px-2 py-0.5 font-mono text-[11px] ${on ? "bg-teal-50 text-teal-700" : "bg-slate-100 text-slate-500"} ${overridden ? "ring-1 ring-indigo-300" : ""}`}>
                                  {on ? "ON" : "OFF"}
                                </button>
                                {overridden && (
                                  <button title="Reset to platform default" onClick={() => void superCall("/v1/super-admin/feature-flags", "PUT", { company_id: row.company_id, flag_key: f.flag_key }, `${f.flag_key} reset to default for ${row.legal_name}.`)} className="text-[10px] text-indigo-600">↺</button>
                                )}
                              </div>
                            </td>
                          );
                        })}
                      </tr>
                    );
                  })}
                </tbody>
              </table>
              <p className="text-[11px] text-slate-500">Outlined values override the platform default; ↺ resets them.</p>
            </div>
            <form
              onSubmit={(e) => {
                e.preventDefault();
                void superCall("/v1/super-admin/feature-flags", "POST", { flag_key: newFlagKey, description: newFlagDesc, default_enabled: false }, `Created flag ${newFlagKey}.`);
                setNewFlagKey("");
                setNewFlagDesc("");
              }}
              className="rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs flex flex-wrap items-end gap-2"
            >
              <label className="block font-semibold">
                New flag key
                <input value={newFlagKey} onChange={(e) => setNewFlagKey(e.target.value)} placeholder="snake_case_key" className="mt-1 rounded-lg border border-slate-300 px-2 py-1.5 font-mono font-normal" />
              </label>
              <label className="block flex-1 font-semibold">
                Description
                <input value={newFlagDesc} onChange={(e) => setNewFlagDesc(e.target.value)} className="mt-1 w-full rounded-lg border border-slate-300 px-2 py-1.5 font-normal" />
              </label>
              <button type="submit" className="rounded-lg bg-[#0f2744] px-4 py-2 font-semibold text-white">Add Flag (default off)</button>
            </form>
          </div>
        )}

        {tab === "tcp" && (
          <div className="space-y-6 text-xs">
            <div className="grid gap-6 lg:grid-cols-3">
              <form
                onSubmit={async (e) => {
                  e.preventDefault();
                  if (!tcpFile) {
                    showToast("Choose a compiled .tcp file first.");
                    return;
                  }
                  const artifact_b64 = await fileToBase64(tcpFile);
                  await superCall("/v1/super-admin/tcp-builds", "POST", { version: tcpVersion, release_notes: tcpNotes, artifact_b64 }, `Signed .tcp build ${tcpVersion} (BETA, 0% rollout).`);
                  setTcpVersion("");
                  setTcpNotes("");
                  setTcpFile(null);
                }}
                className="rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs space-y-3"
              >
                <div className="flex items-center gap-2 text-sm font-bold text-[#0f2744]">
                  <ShieldCheck className="h-4 w-4 text-teal-700" /> Sign Compiled .tcp Build
                </div>
                <label className="block font-semibold">
                  Version
                  <input value={tcpVersion} onChange={(e) => setTcpVersion(e.target.value)} placeholder="13.18.2" className="mt-1 w-full rounded-lg border border-slate-300 px-2 py-1.5 font-mono font-normal" />
                </label>
                <label className="block font-semibold">
                  Release notes
                  <textarea rows={2} value={tcpNotes} onChange={(e) => setTcpNotes(e.target.value)} className="mt-1 w-full rounded-lg border border-slate-300 px-2 py-1.5 font-normal" />
                </label>
                <input type="file" accept=".tcp" onChange={(e) => setTcpFile(e.target.files?.[0] || null)} className="block w-full text-[11px]" />
                <button type="submit" className="rounded-lg bg-[#0f2744] px-4 py-2 font-semibold text-white">Upload &amp; Ed25519 Sign</button>
              </form>
              <div className="rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs space-y-3 lg:col-span-2">
                <div className="flex items-center gap-2 text-sm font-bold text-[#0f2744]">
                  <RefreshCw className="h-4 w-4 text-teal-700" /> Canary OTA Rollout
                </div>
                <div className="flex gap-2 font-mono text-[11px]">
                  {["STABLE", "BETA", "LOCKED"].map((ch) => (
                    <span key={ch} className="rounded bg-slate-100 px-2 py-1">{ch}: {tcpChannels[ch] || 0} tenants</span>
                  ))}
                </div>
                {tcpBuilds.length === 0 ? (
                  <p className="text-slate-500">No signed builds yet.</p>
                ) : (
                  <table className="w-full text-left">
                    <thead className="text-slate-500">
                      <tr>
                        <th className="pb-2 pr-3">Version</th>
                        <th className="pb-2 pr-3">SHA-256</th>
                        <th className="pb-2 pr-3 text-right">Size</th>
                        <th className="pb-2 pr-3">Channel</th>
                        <th className="pb-2">Rollout %</th>
                      </tr>
                    </thead>
                    <tbody className="font-mono text-[11px]">
                      {tcpBuilds.map((b) => (
                        <tr key={b.id} className="border-t border-slate-100" title={b.release_notes}>
                          <td className="py-1.5 pr-3 font-semibold">{b.version}</td>
                          <td className="py-1.5 pr-3" title={b.signature_b64}>{b.sha256_hex.slice(0, 12)}…</td>
                          <td className="py-1.5 pr-3 text-right">{(b.size_bytes / 1024).toFixed(1)} KB</td>
                          <td className="py-1.5 pr-3">
                            <select value={b.channel} onChange={(e) => void superCall(`/v1/super-admin/tcp-builds/${b.id}/rollout`, "POST", { channel: e.target.value }, `${b.version} moved to ${e.target.value}.`)} className="rounded border border-slate-300 px-1 py-0.5">
                              {["BETA", "STABLE", "REVOKED"].map((c) => (
                                <option key={c} value={c}>{c}</option>
                              ))}
                            </select>
                          </td>
                          <td className="py-1.5">
                            <input
                              key={`${b.id}-${b.rollout_percent}`}
                              type="number"
                              min={0}
                              max={100}
                              defaultValue={b.rollout_percent}
                              disabled={b.channel !== "STABLE"}
                              onBlur={(e) => {
                                const v = Number(e.target.value);
                                if (v !== b.rollout_percent) void superCall(`/v1/super-admin/tcp-builds/${b.id}/rollout`, "POST", { rollout_percent: v }, `${b.version} rollout set to ${v}%.`);
                              }}
                              className="w-16 rounded border border-slate-300 px-1.5 py-0.5 disabled:bg-slate-50"
                            />
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                )}
              </div>
            </div>
            <div className="rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs space-y-3">
              <div className="text-sm font-bold text-[#0f2744]">Tenant OTA Channels</div>
              <div className="grid gap-2 sm:grid-cols-2 lg:grid-cols-3">
                {tenants.filter((t) => !t.is_platform_hq).map((t) => (
                  <div key={t.id} className="flex items-center justify-between gap-2 rounded-xl bg-slate-50 px-3 py-2">
                    <span className="truncate font-medium">{t.legal_name}</span>
                    <select value={t.ota_channel || "STABLE"} onChange={(e) => void superCall(`/v1/super-admin/tenants/${t.id}/ota-channel`, "POST", { channel: e.target.value }, `${t.legal_name} OTA channel: ${e.target.value}.`)} className="rounded border border-slate-300 px-1 py-0.5 font-mono text-[11px]">
                      {["STABLE", "BETA", "LOCKED"].map((c) => (
                        <option key={c} value={c}>{c}</option>
                      ))}
                    </select>
                  </div>
                ))}
              </div>
              <p className="text-[11px] text-slate-500">
                AGENT_LAN polls <span className="font-mono">GET /v1/agent/tdl/latest</span>, downloads the artifact and verifies the Ed25519 signature over <span className="font-mono">orderbeat-tcp:v1:&lt;version&gt;:&lt;sha256&gt;</span> before loading it into Tally.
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
