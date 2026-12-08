"use client";

import { Suspense, useCallback, useEffect, useRef, useState } from "react";
import { useRouter, useSearchParams } from "next/navigation";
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
import { firstLoadError, LoadErrorBanner } from "@/components/LoadErrorBanner";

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
  manager_user_id?: string;
  manager_name?: string;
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
  gstin_tax?: ConflictOutcome;
  price_level?: ConflictOutcome;
  whatsapp_phone?: ConflictOutcome;
  area_beat_rep?: ConflictOutcome;
  voucher_amounts?: ConflictOutcome;
}

interface LedgerMappings {
  cash_ledger: string;
  bank_ledger: string;
  sales_ledger: string;
  cgst_ledger: string;
  sgst_ledger: string;
  igst_ledger: string;
  cheque_bank_ledger?: string;
  receipt_alloc_rule?: string;
  round_off_ledger?: string;
}

interface VoucherMappingRow {
  cat: string;
  tallyOpts: string[];
  selectedTally: string;
  dir: string;
  num: string;
}

interface IncludedGroupsState {
  salesVch: string[];
  receiptVch: string[];
  ledger: string[];
  stock: string[];
  godown: string[];
}

interface PolicyState {
  company_id?: string;
  legal_name?: string;
  workspace_code?: string;
  tally_company_guid?: string;
  company_gstin?: string;
  company_address?: string;
  state_code?: string;
  logo_url?: string;
  brand_color?: string;
  brand_tagline?: string;
  geofence_radius_m: number;
  enforce_geofence_block: boolean;
  require_shop_closed_photo: boolean;
  require_customer_approval?: boolean;
  wal_retention_hours: number;
  conflict_preset: string;
  conflict_priority_rules: ConflictPriorityRules;
  ledger_mappings: LedgerMappings;
  voucher_mappings?: VoucherMappingRow[];
  included_groups?: IncludedGroupsState;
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
    gstin_tax: "TALLY_WINS",
    price_level: "TALLY_WINS",
    whatsapp_phone: "APP_WINS",
    area_beat_rep: "APP_WINS",
    voucher_amounts: "QUARANTINE_COLLISION",
  },
  TALLY_FIRST: {
    ledger_master: "TALLY_WINS",
    stock_rate: "TALLY_WINS",
    credit_limit: "TALLY_WINS",
    sales_order: "TALLY_WINS",
    sales_invoice: "TALLY_WINS",
    receipt: "TALLY_WINS",
    gstin_tax: "TALLY_WINS",
    price_level: "TALLY_WINS",
    whatsapp_phone: "TALLY_WINS",
    area_beat_rep: "TALLY_WINS",
    voucher_amounts: "QUARANTINE_COLLISION",
  },
  APP_FIRST: {
    ledger_master: "APP_WINS",
    stock_rate: "APP_WINS",
    credit_limit: "APP_WINS",
    sales_order: "APP_WINS",
    sales_invoice: "APP_WINS",
    receipt: "APP_WINS",
    gstin_tax: "APP_WINS",
    price_level: "APP_WINS",
    whatsapp_phone: "APP_WINS",
    area_beat_rep: "APP_WINS",
    voucher_amounts: "QUARANTINE_COLLISION",
  },
};

const DEFAULT_LEDGER_MAPPINGS: LedgerMappings = {
  cash_ledger: "Cash",
  bank_ledger: "HDFC Bank Current A/c - 4412",
  cheque_bank_ledger: "HDFC Bank Current A/c - 4412",
  receipt_alloc_rule: "Agst Ref (Exact Invoice Match) -> New Ref fallback",
  sales_ledger: "Sales - GST",
  cgst_ledger: "Output CGST",
  sgst_ledger: "Output SGST",
  igst_ledger: "Output IGST",
  round_off_ledger: "Round Off (Indirect Expenses/Income)",
};

const DEFAULT_VOUCHER_MAPPINGS: VoucherMappingRow[] = [
  { cat: "Sales Order", tallyOpts: ["Sales Order", "B2B Sales Order", "Van Order"], selectedTally: "Sales Order", dir: "Two-Way Sync", num: "Automatic (Ref Mapped)" },
  { cat: "Sales Invoice", tallyOpts: ["GST Sales - B2B", "Sales", "Tax Invoice"], selectedTally: "GST Sales - B2B", dir: "Tally -> App (F8)", num: "Automatic (Tally Series)" },
  { cat: "Receipt (Agst Ref)", tallyOpts: ["Receipt", "Bank Receipt", "UPI / NEFT Receipt"], selectedTally: "Receipt", dir: "Two-Way Sync", num: "Automatic (Tally Series)" },
  { cat: "Credit Note", tallyOpts: ["Credit Note", "Sales Return Credit Note"], selectedTally: "Credit Note", dir: "Two-Way Sync", num: "Automatic (Tally Series)" },
  { cat: "Stock Transfer", tallyOpts: ["Stock Journal", "Van Load Transfer"], selectedTally: "Stock Journal", dir: "Two-Way Sync", num: "Automatic (Tally Series)" },
];

const DEFAULT_INCLUDED_GROUPS: IncludedGroupsState = {
  salesVch: ["GST Sales - B2B", "Van Sales", "Sales Order", "Credit Note"],
  receiptVch: ["Receipt", "Bank Receipt", "UPI / NEFT Receipt", "Stock Journal"],
  ledger: ["Sundry Debtors"],
  stock: ["Finished Goods"],
  godown: ["Main Godown", "Delivery Van 01"],
};

const CONFLICT_SPEC_CARDS: { key: keyof ConflictPriorityRules; label: string; hint: string; locked?: boolean }[] = [
  { key: "credit_limit", label: "Party Credit Limit & Credit Days", hint: "CA / Tally controls credit limits" },
  { key: "gstin_tax", label: "GSTIN, State Code, HSN & Tax %", hint: "Statutory tax master in Tally" },
  { key: "price_level", label: "Party Price Level & Item MRP/Rate", hint: "Accounting price list master" },
  { key: "whatsapp_phone", label: "Party WhatsApp & Mobile Contact", hint: "Updated on-site by field reps" },
  { key: "area_beat_rep", label: "City Area, Route Beat & Rep Allocation", hint: "Managed in App Territory Mind-Map" },
  { key: "voucher_amounts", label: "Confirmed Voucher Qty / Rate / Amount", hint: "Never auto-overwritten; routed to Sync Center", locked: true },
];

type TenantTab = "companies" | "sync" | "users" | "field_pol" | "analytics" | "billing";
type SuperTab = "tenants" | "usage" | "renewals" | "flags_sa" | "tcp" | "integrations" | "support" | "leads" | "licenses" | "team";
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
  ["integrations", "6. Integrations & Providers"],
  ["support", "7. Support Access Requests"],
  ["leads", "8. Demo Leads"],
  ["licenses", "9. License Approvals"],
  ["team", "10. Platform Team"],
];

const PLATFORM_ADMIN_TABS: [SuperTab, string][] = [
  ["tenants", "1. Tenants & Health"],
  ["licenses", "2. License Approvals"],
  ["flags_sa", "3. Tenant Feature Flags"],
  ["leads", "4. Demo Leads"],
  ["team", "5. Platform Team"],
];

const SUPPORT_TABS: [SuperTab, string][] = [
  ["tenants", "1. Tenants & Health"],
  ["support", "2. Support Access Requests"],
  ["licenses", "3. License Extensions"],
  ["leads", "4. Demo Leads"],
];

const SALES_TABS: [SuperTab, string][] = [
  ["leads", "1. Sales Pipeline & Leads"],
  ["licenses", "2. License Extensions"],
];

const LEAD_STAGES = [
  "NEW",
  "CONTACTED",
  "DEMO_SCHEDULED",
  "DEMO_DONE",
  "PILOT_TRIAL",
  "WON",
  "LOST",
] as const;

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
  tdl_version?: string;
  tdl_last_seen_at?: string;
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

interface TallySyncLicenseState {
  enabled: boolean;
  max_companies: number;
  used_companies: number;
  expires_at: string;
  expired: boolean;
  locked_company_ids: string[];
}

interface TenantFlagsRow {
  company_id: string;
  legal_name: string;
  flags: Record<string, boolean>;
  overrides: Record<string, boolean>;
  tally_sync_license?: TallySyncLicenseState;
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
  if (mode === "ONPREM_CONNECTED") return "On-premise + LAN connector";
  return "Cloud + LAN connector";
}

function daysUntil(iso?: string) {
  if (!iso) return null;
  const t = Date.parse(iso);
  if (Number.isNaN(t)) return null;
  return Math.ceil((t - Date.now()) / 86400000);
}

function AdminConsolePageInner() {
  const router = useRouter();
  const searchParams = useSearchParams();
  const { session, loading } = useAuth();
  // Tenant tabs: companies, sync, users, field_pol, analytics, billing
  // Super-admin tabs: tenants, usage, renewals, flags_sa, tcp
  const [tab, setTab] = useState<AdminTab>("companies");
  const isSuper = session?.role === "SUPER_ADMIN";
  const isPlatformAdmin = session?.role === "PLATFORM_ADMIN";
  const isSupport = session?.role === "PLATFORM_SUPPORT";
  const isSales = session?.role === "PLATFORM_SALES";
  const isAdmin = session?.role === "ADMIN";
  const canSyncDelegated = Boolean(session && !isSuper && !isPlatformAdmin && !isSupport && !isSales && !isAdmin && session.can_manage_sync);
  const noAdminAccess = Boolean(session && !isSuper && !isPlatformAdmin && !isSupport && !isSales && !isAdmin && !session.can_manage_sync);
  const [companies, setCompanies] = useState<any[]>([]);
  const [tenants, setTenants] = useState<PlatformTenantRow[]>([]);
  const [platformTeam, setPlatformTeam] = useState<any[]>([]);
  const [teamName, setTeamName] = useState("");
  const [teamPhone, setTeamPhone] = useState("");
  const [teamEmail, setTeamEmail] = useState("");
  const [teamRole, setTeamRole] = useState("PLATFORM_SALES");
  const [licenseReqs, setLicenseReqs] = useState<any[]>([]);
  const [lrCompanyId, setLrCompanyId] = useState("");
  const [lrType, setLrType] = useState("RENEWAL");
  const [lrDays, setLrDays] = useState(30);
  const [lrReason, setLrReason] = useState("");
  const [demoLeads, setDemoLeads] = useState<any[]>([]);
  const [leadFilter, setLeadFilter] = useState<string>("ALL");
  const [newLeadName, setNewLeadName] = useState("");
  const [newLeadCompany, setNewLeadCompany] = useState("");
  const [newLeadPhone, setNewLeadPhone] = useState("");
  const [newLeadSetup, setNewLeadSetup] = useState("Single Tally Company");
  const [newLeadFollowUp, setNewLeadFollowUp] = useState("");
  const [newLeadNotes, setNewLeadNotes] = useState("");
  const [activeLeadId, setActiveLeadId] = useState<string>("");
  const [leadTimeline, setLeadTimeline] = useState<any[]>([]);
  const [timelineNote, setTimelineNote] = useState("");
  const [timelineType, setTimelineType] = useState("CALL");
  const [pendingStageMove, setPendingStageMove] = useState<{
    leadId: string;
    companyName: string;
    fromStage: string;
    toStage: string;
    note: string;
    nextFollowUp: string;
  } | null>(null);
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
  const [newFlagDefault, setNewFlagDefault] = useState(false);
  const [tcpBuilds, setTcpBuilds] = useState<TCPBuild[]>([]);
  const [tenantTDL, setTenantTDL] = useState<{ ota_channel: string; build: TCPBuild | null; download_url?: string } | null>(null);
  const [sisterName, setSisterName] = useState("");
  const [sisterGuid, setSisterGuid] = useState("");
  const [sisterGstin, setSisterGstin] = useState("");
  const [sisterFy, setSisterFy] = useState("FY 2026-27");
  const [sisterTransport, setSisterTransport] = useState("AGENT_LAN");
  const [envCompany, setEnvCompany] = useState<{ legal_name: string; tally_company_guid: string } | null>(null);
  const [tallySyncLic, setTallySyncLic] = useState<TallySyncLicenseState | null>(null);
  const [saSyncEdits, setSaSyncEdits] = useState<Record<string, { max_companies: number; expires_at: string }>>({});
  const [integrations, setIntegrations] = useState({
    ai_provider: "auto",
    gemini_api_key: "",
    gemini_model: "gemini-2.0-flash",
    openai_api_key: "",
    openai_base_url: "https://api.openai.com/v1",
    openai_model: "gpt-4o-mini",
    anthropic_api_key: "",
    anthropic_model: "claude-3-5-sonnet-latest",
    sms_provider: "dev_console",
    sms_webhook_url: "",
    sms_sender_id: "",
    sms_api_key: "",
    wa_provider: "disabled",
    wa_phone_number_id: "",
    wa_endpoint_url: "",
    wa_access_token: "",
    email_provider: "disabled",
    email_from: "",
    email_smtp_host: "",
    email_smtp_port: "587",
    email_api_key: "",
  });
  const [supportReqs, setSupportReqs] = useState<any[]>([]);
  const [adminSupportReqs, setAdminSupportReqs] = useState<any[]>([]);
  const [supTargetCo, setSupTargetCo] = useState("");
  const [supReason, setSupReason] = useState("");
  const [supHours, setSupHours] = useState(2);
  const [supScope, setSupScope] = useState<"VIEW_AND_SYNC" | "FULL_ADMIN">("VIEW_AND_SYNC");
  const [tcpChannels, setTcpChannels] = useState<Record<string, number>>({});
  const [tcpVersion, setTcpVersion] = useState("");
  const [tcpNotes, setTcpNotes] = useState("");
  const [tcpFile, setTcpFile] = useState<File | null>(null);
  const [fromFY, setFromFY] = useState("");
  const [splitDate, setSplitDate] = useState("");

  // Sync tab with URL query param
  const queryTab = searchParams.get("tab");
  useEffect(() => {
    if (queryTab && [...TENANT_TABS, ...SUPER_TABS].some(([k]) => k === queryTab)) {
      setTab(queryTab as AdminTab);
    }
  }, [queryTab]);

  useEffect(() => {
    if (!session) return;
    if (noAdminAccess) {
      router.replace("/ops");
      return;
    }
    const allowed: AdminTab[] = isSuper
      ? SUPER_TABS.map(([k]) => k)
      : isPlatformAdmin
      ? PLATFORM_ADMIN_TABS.map(([k]) => k)
      : isSupport
      ? SUPPORT_TABS.map(([k]) => k)
      : isSales
      ? SALES_TABS.map(([k]) => k)
      : canSyncDelegated
      ? ["sync"]
      : TENANT_TABS.map(([k]) => k);
    if (!allowed.includes(tab)) {
      setTab(queryTab && allowed.includes(queryTab as AdminTab) ? (queryTab as AdminTab) : allowed[0]);
    }
  }, [session, isSuper, isPlatformAdmin, isSupport, isSales, canSyncDelegated, noAdminAccess, tab, queryTab, router]);

  const changeTab = (t: AdminTab) => {
    setTab(t);
    setActiveLeadId("");
    setLeadTimeline([]);
    setPendingStageMove(null);
    router.replace(`?tab=${t}`);
  };

  // Load role-based data (companies or tenants)
  const loadRoleData = useCallback(async () => {
    if (!session) return;
    const tk = session.access_token;
    if (session.role === "SUPER_ADMIN" || session.role === "PLATFORM_ADMIN" || session.role === "PLATFORM_SUPPORT" || session.role === "PLATFORM_SALES") {
      try {
        const res = await apiFetch<{ items: PlatformTenantRow[] }>("/v1/super-admin/tenants", {}, tk);
        setTenants(res.items || []);
      } catch { /* ignore */ }
      if (session.role === "SUPER_ADMIN" || session.role === "PLATFORM_SUPPORT") {
        try {
          const sr = await apiFetch<{ items: any[] }>("/v1/support/requests", {}, tk);
          setSupportReqs(sr.items || []);
        } catch { /* ignore */ }
      }
      if (session.role === "SUPER_ADMIN" || session.role === "PLATFORM_ADMIN") {
        try {
          const pt = await apiFetch<{ items: any[] }>("/v1/platform/team", {}, tk);
          setPlatformTeam(pt.items || []);
        } catch { /* ignore */ }
      }
      try {
        const lr = await apiFetch<{ items: any[] }>("/v1/platform/license-requests", {}, tk);
        setLicenseReqs(lr.items || []);
      } catch { /* ignore */ }
      try {
        const dl = await apiFetch<{ items: any[] }>("/v1/super-admin/demo-requests", {}, tk);
        setDemoLeads(dl.items || []);
      } catch { /* ignore */ }
    } else {
      try {
        const res = await apiFetch<{ items: any[]; tally_sync_license?: TallySyncLicenseState }>("/v1/admin/companies", {}, tk);
        setCompanies(res.items || []);
        if (res.tally_sync_license) setTallySyncLic(res.tally_sync_license);
      } catch { /* ignore */ }
    }
  }, [session]);

  const loadSuper = useCallback(async () => {
    if (!session || (session.role !== "SUPER_ADMIN" && session.role !== "PLATFORM_ADMIN")) return;
    const tk = session.access_token;
    if (session.role === "PLATFORM_ADMIN") {
      try {
        const fl = await apiFetch<{ definitions: FlagDef[]; items: TenantFlagsRow[] }>("/v1/super-admin/feature-flags", {}, tk);
        setFlagDefs(fl.definitions || []);
        setFlagRows(fl.items || []);
      } catch { /* ignore */ }
      return;
    }
    const [us, pr, pa, fl, tb, ig] = await Promise.allSettled([
      apiFetch<UsageState>(`/v1/super-admin/usage?days=${usageDays}`, {}, tk),
      apiFetch<PricingState>("/v1/super-admin/pricing", {}, tk),
      apiFetch<{ items: PaymentRow[] }>("/v1/super-admin/payments", {}, tk),
      apiFetch<{ definitions: FlagDef[]; items: TenantFlagsRow[] }>("/v1/super-admin/feature-flags", {}, tk),
      apiFetch<{ items: TCPBuild[]; tenant_channels: Record<string, number> }>("/v1/super-admin/tcp-builds", {}, tk),
      apiFetch<typeof integrations>("/v1/super-admin/integrations", {}, tk),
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
    if (ig.status === "fulfilled") setIntegrations(ig.value);
  }, [session, usageDays]);

  useEffect(() => {
    if (!loading && session) {
      void loadRoleData();
      void loadSuper();
    }
  }, [loading, session, tab, loadRoleData, loadSuper]);

  // Auto-refresh queues when window regains focus or every 10s while visible
  useEffect(() => {
    if (loading || !session) return;
    const refresh = () => {
      if (document.visibilityState === "visible") {
        void loadRoleData();
      }
    };
    window.addEventListener("focus", refresh);
    const id = window.setInterval(refresh, 10000);
    return () => {
      window.removeEventListener("focus", refresh);
      window.clearInterval(id);
    };
  }, [loading, session, loadRoleData]);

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
  const [loadError, setLoadError] = useState("");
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
    voucher_mappings: DEFAULT_VOUCHER_MAPPINGS,
    included_groups: DEFAULT_INCLUDED_GROUPS,
  });
  const [voucherMappings, setVoucherMappings] = useState<VoucherMappingRow[]>(DEFAULT_VOUCHER_MAPPINGS);
  const [includedGroups, setIncludedGroups] = useState<IncludedGroupsState>(DEFAULT_INCLUDED_GROUPS);
  const [selSalesVch, setSelSalesVch] = useState("GST Sales - B2B");
  const [selReceiptVch, setSelReceiptVch] = useState("Receipt");
  const [selLedgerGrp, setSelLedgerGrp] = useState("Sundry Debtors");
  const [selStockGrp, setSelStockGrp] = useState("Finished Goods");
  const [selGodown, setSelGodown] = useState("Main Godown");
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
    const [u, dv, ak, p, l, al, ai, bl, pm, ff, tdl, asr] = await Promise.allSettled([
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
      apiFetch<{ ota_channel: string; build: TCPBuild | null; download_url?: string }>("/v1/admin/tdl/latest", {}, tk),
      apiFetch<{ items: any[] }>("/v1/admin/support-requests", {}, tk),
    ]);
    setLoadError(firstLoadError([u, dv, ak, p, l, al, ai, bl, pm, ff, tdl, asr]));
    if (u.status === "fulfilled") setUsers(u.value.items || []);
    if (dv.status === "fulfilled") setDevices(dv.value.items || []);
    if (ak.status === "fulfilled") setAgentKeys(ak.value.items || []);
    if (p.status === "fulfilled") {
      const nextVM = Array.isArray(p.value.voucher_mappings) && p.value.voucher_mappings.length > 0
        ? p.value.voucher_mappings
        : DEFAULT_VOUCHER_MAPPINGS;
      const nextIG: IncludedGroupsState = {
        ...DEFAULT_INCLUDED_GROUPS,
        ...(p.value.included_groups || {}),
      };
      setVoucherMappings(nextVM);
      setIncludedGroups(nextIG);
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
        voucher_mappings: nextVM,
        included_groups: nextIG,
      });
    }
    if (l.status === "fulfilled") setLicense(l.value);
    if (al.status === "fulfilled") setAliases(al.value.items || []);
    if (ai.status === "fulfilled") setAiUsage(ai.value);
    if (bl.status === "fulfilled") setBilling(bl.value);
    if (pm.status === "fulfilled") setPayments(pm.value.items || []);
    if (ff.status === "fulfilled") setTenantFlags(ff.value.flags || {});
    if (tdl.status === "fulfilled") setTenantTDL(tdl.value);
    if (asr.status === "fulfilled") setAdminSupportReqs(asr.value.items || []);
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
      showToast(`Applied ${nextPreset === "TALLY_FIRST" ? "Tally-First" : "Hybrid Field-Led"} conflict precedence preset.`);
    } else {
      setPolicies((prev) => ({ ...prev, conflict_preset: nextPreset }));
    }
  }

  function updateRule(key: keyof ConflictPriorityRules, val: ConflictOutcome) {
    setPolicies((prev) => {
      const nextRules: ConflictPriorityRules = {
        ...prev.conflict_priority_rules,
        [key]: val,
      };
      if (key === "gstin_tax") nextRules.ledger_master = val;
      if (key === "price_level") nextRules.stock_rate = val;
      return {
        ...prev,
        conflict_preset: "CUSTOM",
        conflict_priority_rules: nextRules,
      };
    });
  }

  async function savePolicies(e?: React.FormEvent) {
    e?.preventDefault();
    if (!session) return;
    try {
      await apiFetch(
        "/v1/admin/policies",
        {
          method: "PUT",
          body: JSON.stringify({
            ...policies,
            voucher_mappings: voucherMappings,
            included_groups: includedGroups,
          }),
        },
        session.access_token
      );
      showToast("Saved Voucher/Receipt mappings, Ledger accounts, Conflict Winner precedence rules & multi-select scope.");
      window.dispatchEvent(new Event("orderbeat:branding-updated"));
      void loadAdmin();
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Failed to save policies");
    }
  }

  function addGroupChip(kind: keyof IncludedGroupsState, val: string) {
    setIncludedGroups((prev) =>
      prev[kind].includes(val) ? prev : { ...prev, [kind]: [...prev[kind], val] }
    );
  }

  function removeGroupChip(kind: keyof IncludedGroupsState, idx: number) {
    setIncludedGroups((prev) => ({
      ...prev,
      [kind]: prev[kind].filter((_, i) => i !== idx),
    }));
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

  // Sales managers (and admins) can lead a team; reps and delivery staff report to them.
  const managerOptions = users.filter((u) => u.status === "ACTIVE" && (u.role === "SALES_MGR" || u.role === "ADMIN"));
  const [bulkManagerId, setBulkManagerId] = useState("");

  async function assignAllToManager() {
    if (!session || !bulkManagerId) return;
    const mgr = users.find((u) => u.id === bulkManagerId);
    if (!window.confirm(`Make ${mgr?.full_name ?? "this manager"} the manager of every active field rep and delivery executive?`)) return;
    try {
      const res = await apiFetch<{ updated: number }>(
        "/v1/admin/users/assign-manager",
        { method: "POST", body: JSON.stringify({ manager_user_id: bulkManagerId, all: true }) },
        session.access_token
      );
      showToast(`${res.updated} users now report to ${mgr?.full_name ?? "the manager"}.`);
      void loadAdmin();
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Could not assign manager");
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
    `TALLY_COMPANY_NAME="${envCompany?.legal_name || policies.legal_name || session?.legal_name || "<your Tally company name>"}"`,
    `TALLY_COMPANY_GUID="${envCompany?.tally_company_guid || policies.tally_company_guid || "<set the Tally $CompanyGUID above>"}"`,
    `TALLY_HTTP_URL=http://127.0.0.1:9000`,
    `AGENT_LAN_TOKEN=${mintedSecret || "<paste_generated_qsa_token>"}`,
  ].join("\n");

  const tallySyncEnabled = tenantFlags.tally_sync !== false;

  const visibleTabs: [AdminTab, string][] = isSuper
    ? SUPER_TABS
    : isPlatformAdmin
    ? PLATFORM_ADMIN_TABS
    : isSupport
    ? SUPPORT_TABS
    : isSales
    ? SALES_TABS
    : canSyncDelegated
    ? tallySyncEnabled
      ? [["sync", "2. Tally Mapping & Conflict Rules"]]
      : []
    : TENANT_TABS.filter(([k]) => k !== "sync" || tallySyncEnabled);

  return (
    <AppShell
      title={
        isSuper
          ? "Platform admin"
          : isSupport
          ? "OrderBeat Platform Support"
          : canSyncDelegated
          ? "Tally settings"
          : "Settings"
      }
      subtitle={
        isSuper
          ? "Tenants, fleet health, usage & margins, renewals, feature flags, .tcp OTA & providers"
          : isSupport
          ? "Partial platform view — tenant health & consent-gated support access requests"
          : canSyncDelegated
          ? "Delegated Tally Sync configuration — voucher mappings, conflict priority, ledgers & scope"
          : "Companies & FY, Tally mapping, users & AI caps, field policies, analytics and plan entitlements"
      }
    >
      <LoadErrorBanner message={loadError} onRetry={() => void loadAdmin()} />
      <div className="space-y-6">
        <div className="flex flex-wrap gap-2 border-b border-slate-200 pb-2 text-xs font-semibold">
          {visibleTabs.map(([k, lbl]) => (
            <button
              key={k}
              onClick={() => changeTab(k)}
              className={`rounded-lg px-3.5 py-2 ${
                tab === k ? "bg-brand-navy text-white" : "bg-white text-slate-600 hover:bg-slate-100"
              }`}
            >
              {lbl}
            </button>
          ))}
        </div>

        {tab === "companies" && (
          <div className="grid gap-6 lg:grid-cols-3">
            <div className="rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs lg:col-span-2">
              <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
                <div className="flex items-center gap-2 text-sm font-bold text-brand-navy">
                  <Users className="h-4 w-4 text-teal-700" /> Tally companies ({companies.length})
                </div>
                {tallySyncLic && (
                  <span className={`rounded-full px-2.5 py-0.5 font-mono text-xs font-semibold ${
                    !tallySyncLic.enabled || tallySyncLic.expired
                      ? "bg-rose-50 text-rose-700"
                      : "bg-teal-50 text-teal-800"
                  }`}>
                    Tally sync: {!tallySyncLic.enabled ? "not included in your plan" : tallySyncLic.expired ? `expired on ${tallySyncLic.expires_at}` : `${tallySyncLic.used_companies} of ${tallySyncLic.max_companies} companies connected · valid until ${tallySyncLic.expires_at}`}
                  </span>
                )}
              </div>
              {companies.length === 0 ? (
                <p className="text-slate-500">No companies found.</p>
              ) : (
                <table className="w-full text-left text-xs">
                  <thead>
                    <tr className="border-b border-slate-200 text-slate-500">
                      <th className="pb-2 pr-3">Legal Name</th>
                      <th className="pb-2 pr-3">Tally company ID</th>
                      <th className="pb-2 pr-3">GSTIN</th>
                      <th className="pb-2 pr-3">FY</th>
                      <th className="pb-2 pr-3">Transport</th>
                      <th className="pb-2 pr-3">Tally Sync</th>
                      <th className="pb-2 text-right">Actions</th>
                    </tr>
                  </thead>
                  <tbody>
                    {companies.map((c: any) => (
                      <tr key={c.id} className="border-b border-slate-100">
                        <td className="py-2 pr-3 font-medium">
                          {c.legal_name}
                          {c.is_primary && (
                            <span className="ml-1.5 rounded bg-teal-50 px-1.5 py-0.5 text-[12px] font-semibold text-teal-800">
                              PRIMARY
                            </span>
                          )}
                        </td>
                        <td className="py-2 pr-3 font-mono text-slate-600">{c.tally_company_guid || "—"}</td>
                        <td className="py-2 pr-3 font-mono">{c.company_gstin || "—"}</td>
                        <td className="py-2 pr-3 font-mono">{c.fy_label || "—"}</td>
                        <td className="py-2 pr-3 font-mono text-xs">{c.transport_mode || "AGENT_LAN"}</td>
                        <td className="py-2 pr-3">
                          {c.tally_sync_locked ? (
                            <span className="rounded-full bg-emerald-50 px-2 py-0.5 font-mono text-[12px] font-bold text-emerald-700">
                              LOCKED ✓
                            </span>
                          ) : !tallySyncLic?.enabled ? (
                            <span className="rounded bg-slate-100 px-2 py-0.5 font-mono text-[12px] text-slate-500">
                              DISABLED
                            </span>
                          ) : tallySyncLic.expired ? (
                            <span className="rounded bg-rose-50 px-2 py-0.5 font-mono text-[12px] text-rose-700">
                              EXPIRED
                            </span>
                          ) : tallySyncLic.used_companies >= tallySyncLic.max_companies ? (
                            <span className="rounded bg-amber-50 px-2 py-0.5 font-mono text-[12px] font-semibold text-amber-800">
                              Quota Full ({tallySyncLic.used_companies}/{tallySyncLic.max_companies})
                            </span>
                          ) : (
                            <button
                              type="button"
                              onClick={async () => {
                                if (!session) return;
                                if (!window.confirm(`Enable & permanently lock Tally Sync for "${c.legal_name}"? This uses 1 of ${tallySyncLic.max_companies} license slot(s) and cannot be swapped later.`)) {
                                  return;
                                }
                                try {
                                  await apiFetch(`/v1/admin/companies/${c.id}/enable-tally-sync`, { method: "POST" }, session.access_token);
                                  showToast(`Tally Sync enabled & locked for ${c.legal_name}.`);
                                  void loadRoleData();
                                } catch (err) {
                                  showToast(err instanceof Error ? err.message : "Could not enable Tally Sync");
                                }
                              }}
                              className="rounded-lg bg-brand-navy px-2.5 py-1 text-[12px] font-semibold text-white hover:bg-teal-700"
                            >
                              Turn on Tally sync
                            </button>
                          )}
                        </td>
                        <td className="py-2 text-right space-x-1.5">
                          <button
                            type="button"
                            onClick={() => {
                              setEnvCompany({
                                legal_name: c.legal_name,
                                tally_company_guid: c.tally_company_guid || "",
                              });
                              showToast(`Connector settings now show ${c.legal_name}`);
                            }}
                            className="rounded border border-slate-300 px-2 py-0.5 text-[12px] font-semibold hover:bg-slate-50"
                          >
                            Show its connector settings
                          </button>
                          {!c.is_primary && (
                            <button
                              type="button"
                              onClick={async () => {
                                if (!session) return;
                                try {
                                  await apiFetch(`/v1/admin/companies/${c.id}`, { method: "DELETE" }, session.access_token);
                                  showToast(`Unlinked ${c.legal_name}`);
                                  void loadRoleData();
                                } catch (err) {
                                  showToast(err instanceof Error ? err.message : "Failed to unlink company");
                                }
                              }}
                              className="rounded border border-rose-200 px-2 py-0.5 text-[12px] font-semibold text-rose-700 hover:bg-rose-50"
                            >
                              Unlink
                            </button>
                          )}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              )}

              <form
                onSubmit={async (e) => {
                  e.preventDefault();
                  if (!session) return;
                  try {
                    await apiFetch(
                      "/v1/admin/companies",
                      {
                        method: "POST",
                        body: JSON.stringify({
                          legal_name: sisterName,
                          tally_company_guid: sisterGuid,
                          company_gstin: sisterGstin,
                          fy_label: sisterFy,
                          transport_mode: sisterTransport,
                        }),
                      },
                      session.access_token
                    );
                    setSisterName("");
                    setSisterGuid("");
                    setSisterGstin("");
                    showToast("Linked sister Tally company.");
                    void loadRoleData();
                  } catch (err) {
                    showToast(err instanceof Error ? err.message : "Failed to link sister company");
                  }
                }}
                className="mt-4 space-y-2.5 border-t border-slate-100 pt-4"
              >
                <div className="text-xs font-bold text-brand-navy">
                  + Add another Tally company
                </div>
                <div className="grid gap-2 sm:grid-cols-5">
                  <input
                    value={sisterName}
                    onChange={(e) => setSisterName(e.target.value)}
                    placeholder="Sister Company Name"
                    required
                    className="rounded-lg border border-slate-300 px-2.5 py-1.5 sm:col-span-2"
                  />
                  <input
                    value={sisterGuid}
                    onChange={(e) => setSisterGuid(e.target.value)}
                    placeholder="Tally company ID"
                    required
                    className="rounded-lg border border-slate-300 px-2.5 py-1.5 font-mono"
                  />
                  <input
                    value={sisterGstin}
                    onChange={(e) => setSisterGstin(e.target.value.toUpperCase())}
                    placeholder="GSTIN (optional)"
                    className="rounded-lg border border-slate-300 px-2.5 py-1.5 font-mono uppercase"
                  />
                  <select
                    value={sisterTransport}
                    onChange={(e) => setSisterTransport(e.target.value)}
                    className="rounded-lg border border-slate-300 bg-white px-2 py-1.5"
                  >
                    <option value="AGENT_LAN">AGENT_LAN</option>
                    <option value="TDL_HTTPS">TDL_HTTPS</option>
                  </select>
                </div>
                <div className="flex items-center gap-2">
                  <input
                    value={sisterFy}
                    onChange={(e) => setSisterFy(e.target.value)}
                    placeholder="FY 2026-27"
                    className="w-28 rounded-lg border border-slate-300 px-2.5 py-1.5 font-mono"
                  />
                  <button
                    type="submit"
                    className="rounded-lg bg-brand-navy px-3.5 py-1.5 font-semibold text-white hover:bg-slate-800"
                  >
                    + Link Sister Company
                  </button>
                </div>
              </form>

              <form
                onSubmit={async (e) => {
                  await savePolicies(e);
                  void loadRoleData();
                }}
                className="mt-5 space-y-3 border-t border-slate-100 pt-4"
              >
                <div className="text-xs font-bold text-brand-navy">
                  Company details and Tally connection (used on invoices and by the Tally connector)
                </div>
                <div className="grid gap-3 sm:grid-cols-2">
                  <label className="block font-semibold">
                    Tally Company Name
                    <input
                      value={policies.legal_name ?? session?.legal_name ?? ""}
                      onChange={(e) => setPolicies({ ...policies, legal_name: e.target.value })}
                      placeholder="Acme Distribution Pvt Ltd"
                      className="mt-1 w-full rounded-lg border border-slate-300 px-3 py-1.5 font-normal"
                    />
                  </label>
                  <label className="block font-semibold">
                    Tally company ID
                    <input
                      value={policies.tally_company_guid || ""}
                      onChange={(e) => setPolicies({ ...policies, tally_company_guid: e.target.value })}
                      placeholder="Shown in Tally: Company > Company GUID"
                      className="mt-1 w-full rounded-lg border border-slate-300 px-3 py-1.5 font-mono font-normal"
                    />
                  </label>
                  <label className="block font-semibold">
                    Company GSTIN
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

                <div className="grid gap-3 border-t border-slate-100 pt-3 sm:grid-cols-3">
                  <label className="block font-semibold sm:col-span-2">
                    Company Logo (Upload image or paste URL)
                    <div className="mt-1 flex flex-wrap items-center gap-2">
                      {policies.logo_url && (
                        // eslint-disable-next-line @next/next/no-img-element
                        <img
                          src={policies.logo_url}
                          alt="Tenant logo"
                          className="h-9 w-9 rounded-lg border border-slate-200 bg-white object-contain p-0.5"
                        />
                      )}
                      <input
                        value={policies.logo_url || ""}
                        onChange={(e) => setPolicies({ ...policies, logo_url: e.target.value })}
                        placeholder="https://... or upload PNG/SVG"
                        className="flex-1 rounded-lg border border-slate-300 px-2.5 py-1.5 font-normal"
                      />
                      <label className="cursor-pointer rounded-lg border border-slate-300 bg-slate-50 px-2.5 py-1.5 text-xs font-semibold hover:bg-slate-100">
                        Upload
                        <input
                          type="file"
                          accept="image/*"
                          className="hidden"
                          onChange={(e) => {
                            const f = e.target.files?.[0];
                            if (!f) return;
                            if (f.size > 250 * 1024) {
                              showToast("Please choose a logo under 250 KB.");
                              return;
                            }
                            const reader = new FileReader();
                            reader.onload = () => {
                              if (typeof reader.result === "string") {
                                setPolicies((prev) => ({ ...prev, logo_url: reader.result as string }));
                              }
                            };
                            reader.readAsDataURL(f);
                          }}
                        />
                      </label>
                      {policies.logo_url && (
                        <button
                          type="button"
                          onClick={() => setPolicies({ ...policies, logo_url: "" })}
                          className="rounded-lg border border-slate-200 px-2 py-1.5 text-xs text-slate-600 hover:bg-slate-50"
                        >
                          Clear
                        </button>
                      )}
                    </div>
                  </label>

                  <label className="block font-semibold">
                    Brand Accent &amp; Tagline
                    <div className="mt-1 flex gap-1.5">
                      <input
                        type="color"
                        value={policies.brand_color || "#0b6f53"}
                        onChange={(e) => setPolicies({ ...policies, brand_color: e.target.value })}
                        className="h-8 w-10 cursor-pointer rounded border border-slate-300 bg-white p-0.5"
                      />
                      <input
                        value={policies.brand_tagline || ""}
                        onChange={(e) => setPolicies({ ...policies, brand_tagline: e.target.value })}
                        placeholder="e.g. FMCG Distributor"
                        className="flex-1 rounded-lg border border-slate-300 px-2.5 py-1.5 font-normal"
                      />
                    </div>
                  </label>
                </div>

                <button
                  type="submit"
                  className="rounded-lg bg-teal-700 px-3.5 py-1.5 font-semibold text-white hover:bg-teal-800"
                >
                  Save Company, Branding &amp; Tally Binding
                </button>
              </form>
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
              <div className="flex items-center gap-2 text-sm font-bold text-brand-navy">
                <CalendarClock className="h-4 w-4 text-teal-700" /> Start a new financial year
              </div>
              <p className="text-xs text-slate-500">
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
                className="inline-flex items-center gap-1 rounded-lg bg-brand-navy px-4 py-2 font-semibold text-white"
              >
                <CalendarClock className="h-3.5 w-3.5" /> Start new financial year
              </button>
            </form>
          </div>
        )}

        {tab === "companies" && (
          <div className="grid gap-6 lg:grid-cols-2 text-xs">
            <div className="space-y-4 rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
              <div className="text-sm font-bold text-brand-navy">
                Tally connector keys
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
                    showToast("New connector key created. Copy it now; it is shown only once.");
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
                  className="rounded-lg bg-brand-navy px-4 py-1.5 font-semibold text-white"
                >
                  + Generate Agent Key
                </button>
              </form>
              {mintedSecret && (
                <div className="break-all rounded-xl border border-amber-300 bg-amber-50 p-3 font-mono text-xs text-amber-900">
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
                      <div className="font-mono text-xs text-slate-500">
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
                            showToast("Connector key revoked.");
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
                <div className="flex items-center gap-2 text-sm font-bold text-brand-navy">
                  <Terminal className="h-4 w-4 text-teal-700" /> Tally connector (LAN agent) settings
                </div>
                <button
                  onClick={() => {
                    void navigator.clipboard?.writeText(agentEnvSnippet);
                    setCopiedEnv(true);
                    setTimeout(() => setCopiedEnv(false), 2000);
                  }}
                  className="inline-flex items-center gap-1 rounded-lg border border-slate-300 px-2.5 py-1 text-xs font-semibold hover:bg-slate-50"
                >
                  {copiedEnv ? <Check className="h-3 w-3 text-emerald-600" /> : <Copy className="h-3 w-3" />}
                  {copiedEnv ? "Copied" : "Copy settings"}
                </button>
              </div>
              <p className="text-xs text-slate-600">
                Run this connector on the LAN PC where TallyPrime Gateway HTTP server runs (`port 9000`). Company Name &amp; GUID are enforced to prevent cross-company posting.
              </p>
              <pre className="overflow-x-auto rounded-xl bg-slate-900 p-4 font-mono text-xs text-teal-200">
                {agentEnvSnippet}
              </pre>
            </div>

            <div className="space-y-3 rounded-2xl border border-slate-200 bg-white p-5 shadow-xs lg:col-span-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex items-center gap-2 text-sm font-bold text-brand-navy">
                  <ShieldCheck className="h-4 w-4 text-teal-700" /> TallyPrime .tcp Connector (TDL_HTTPS / Tally on Cloud)
                </div>
                <span className="rounded-full bg-slate-100 px-2.5 py-0.5 font-mono text-xs text-slate-700">
                  OTA Channel: {tenantTDL?.ota_channel || "STABLE"}
                </span>
              </div>
              {tenantTDL?.build ? (
                <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-teal-200 bg-teal-50/50 p-4">
                  <div className="space-y-1">
                    <div className="font-bold text-brand-navy">
                      orderbeat-current.tcp · v{tenantTDL.build.version} ({(tenantTDL.build.size_bytes / 1024).toFixed(1)} KB)
                    </div>
                    <div className="font-mono text-xs text-slate-600">
                      SHA-256: {tenantTDL.build.sha256_hex.slice(0, 16)}… · Channel: {tenantTDL.build.channel}
                    </div>
                    {tenantTDL.build.release_notes && (
                      <div className="text-xs text-slate-600">{tenantTDL.build.release_notes}</div>
                    )}
                  </div>
                  <button
                    type="button"
                    onClick={async () => {
                      if (!session || !tenantTDL.download_url) return;
                      try {
                        const resp = await fetch(`${API_BASE_URL}${tenantTDL.download_url}`, {
                          headers: { Authorization: `Bearer ${session.access_token}` },
                        });
                        if (!resp.ok) throw new Error(`Download failed (${resp.status})`);
                        const blob = await resp.blob();
                        const href = URL.createObjectURL(blob);
                        const a = document.createElement("a");
                        a.href = href;
                        a.download = `orderbeat-${tenantTDL.build?.version || "current"}.tcp`;
                        document.body.appendChild(a);
                        a.click();
                        a.remove();
                        URL.revokeObjectURL(href);
                        showToast(`Downloaded orderbeat-${tenantTDL.build?.version}.tcp`);
                      } catch (err) {
                        showToast(err instanceof Error ? err.message : "Failed to download .tcp");
                      }
                    }}
                    className="rounded-lg bg-teal-700 px-4 py-2 font-semibold text-white hover:bg-teal-800"
                  >
                    Download .tcp Build
                  </button>
                </div>
              ) : (
                <p className="text-xs text-slate-500">
                  No signed .tcp build has been promoted to your tenant&apos;s OTA channel yet. Upload and promote a build in Platform Super-Admin &rarr; .tcp Signing &amp; OTA.
                </p>
              )}

            </div>

            {adminSupportReqs.length > 0 && (
              <div className="space-y-3 rounded-2xl border border-amber-300 bg-amber-50/50 p-5 text-xs shadow-xs lg:col-span-3">
                <div className="flex items-center justify-between">
                  <div className="flex items-center gap-2 text-sm font-bold text-amber-950">
                    <ShieldCheck className="h-4 w-4 text-amber-700" /> Platform Support Access Requests ({adminSupportReqs.length})
                  </div>
                  <span className="text-xs text-amber-800">Approve or deny support access to your tenant portal</span>
                </div>
                <table className="w-full text-left">
                  <thead>
                    <tr className="border-b border-amber-200 text-amber-900">
                      <th className="pb-2 pr-3">Support User</th>
                      <th className="pb-2 pr-3">Reason</th>
                      <th className="pb-2 pr-3">Scope &amp; Duration</th>
                      <th className="pb-2 pr-3">Status</th>
                      <th className="pb-2 text-right">Decision</th>
                    </tr>
                  </thead>
                  <tbody>
                    {adminSupportReqs.map((sr: any) => (
                      <tr key={sr.id} className="border-b border-amber-100">
                        <td className="py-2 pr-3 font-semibold text-brand-navy">{sr.support_user_name}</td>
                        <td className="py-2 pr-3 text-slate-700">{sr.reason}</td>
                        <td className="py-2 pr-3 font-mono text-xs">
                          {sr.access_scope} · {sr.duration_hours}h
                          {sr.expires_at && <div className="text-[12px] text-slate-500">Expires: {sr.expires_at.slice(0, 16)}</div>}
                        </td>
                        <td className="py-2 pr-3">
                          <span className={`rounded px-2 py-0.5 font-mono text-[12px] font-bold ${
                            sr.status === "APPROVED" ? "bg-emerald-100 text-emerald-800" : sr.status === "PENDING" ? "bg-amber-200 text-amber-900" : "bg-slate-200 text-slate-600"
                          }`}>
                            {sr.status}
                          </span>
                        </td>
                        <td className="py-2 text-right space-x-1.5">
                          {sr.status === "PENDING" && (
                            <>
                              <button
                                type="button"
                                onClick={async () => {
                                  if (!session) return;
                                  await apiFetch(`/v1/admin/support-requests/${sr.id}/decide`, { method: "POST", body: JSON.stringify({ action: "APPROVE", access_scope: "VIEW_AND_SYNC" }) }, session.access_token);
                                  showToast("Approved View & Sync support access.");
                                  void loadAdmin();
                                }}
                                className="rounded-lg bg-teal-700 px-2.5 py-1 text-[12px] font-semibold text-white hover:bg-teal-800"
                              >
                                Approve (View &amp; Sync)
                              </button>
                              <button
                                type="button"
                                onClick={async () => {
                                  if (!session) return;
                                  await apiFetch(`/v1/admin/support-requests/${sr.id}/decide`, { method: "POST", body: JSON.stringify({ action: "APPROVE", access_scope: "FULL_ADMIN" }) }, session.access_token);
                                  showToast("Approved Full Admin support access.");
                                  void loadAdmin();
                                }}
                                className="rounded-lg border border-teal-300 bg-teal-50 px-2.5 py-1 text-[12px] font-semibold text-teal-800"
                              >
                                Approve (Full Admin)
                              </button>
                              <button
                                type="button"
                                onClick={async () => {
                                  if (!session) return;
                                  await apiFetch(`/v1/admin/support-requests/${sr.id}/decide`, { method: "POST", body: JSON.stringify({ action: "DENY" }) }, session.access_token);
                                  showToast("Denied support request.");
                                  void loadAdmin();
                                }}
                                className="rounded-lg border border-rose-300 bg-rose-50 px-2.5 py-1 text-[12px] font-semibold text-rose-700"
                              >
                                Deny
                              </button>
                            </>
                          )}
                          {sr.status === "APPROVED" && (
                            <button
                              type="button"
                              onClick={async () => {
                                if (!session) return;
                                await apiFetch(`/v1/admin/support-requests/${sr.id}/decide`, { method: "POST", body: JSON.stringify({ action: "REVOKE" }) }, session.access_token);
                                showToast("Revoked support access immediately.");
                                void loadAdmin();
                              }}
                              className="rounded-lg border border-rose-300 bg-rose-50 px-2.5 py-1 text-[12px] font-semibold text-rose-700"
                            >
                              Revoke Now
                            </button>
                          )}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </div>
        )}

        {tab === "sync" && !tallySyncEnabled && (
          <div className="rounded-2xl border border-amber-200 bg-amber-50 p-6 text-xs text-amber-900">
            <div className="text-sm font-bold">Tally Sync is disabled for this workspace</div>
            <p className="mt-1">
              The <span className="font-mono">tally_sync</span> feature flag is turned off for your organization. Contact your Platform Super Admin to enable TallyPrime sync and mapping rules.
            </p>
          </div>
        )}

        {tab === "sync" && tallySyncEnabled && (
          <div className="space-y-4">
            <div className="rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs">
              <div className="flex flex-wrap items-start justify-between gap-3">
                <div>
                  <div className="text-base font-bold text-brand-navy">
                    Tally Sync Mapping, Multi-Select Scope &amp; Conflict Priority Rules (App 02B)
                  </div>
                  <p className="mt-0.5 text-xs text-slate-500">
                    Accessible to Company Admin AND users granted <strong>Can Manage Tally Sync</strong> delegation. Configure Voucher/Receipt mappings, Ledger accounts, multi-select groups, and Tally vs. App conflict precedence.
                  </p>
                </div>
                <div className="flex flex-wrap gap-2">
                  <button
                    type="button"
                    onClick={() => {
                      void loadAdmin();
                      showToast("Refreshed Voucher Types, Groups, Ledgers & Godowns from TallyPrime.");
                    }}
                    className="rounded-lg border border-slate-300 bg-white px-3 py-2 font-semibold text-slate-700 hover:bg-slate-50"
                  >
                    Refresh Tally Catalog
                  </button>
                  <button
                    type="button"
                    onClick={() => void savePolicies()}
                    className="rounded-lg bg-teal-700 px-3.5 py-2 font-semibold text-white hover:bg-teal-800"
                  >
                    Save &amp; Apply Policy
                  </button>
                </div>
              </div>

              {/* 1. DEFAULT OUTBOUND VOUCHER & RECEIPT MAPPING */}
              <div className="mt-5 rounded-xl border border-slate-200 bg-slate-50/70 p-4">
                <div className="mb-3 font-bold text-brand-navy">
                  1. Default Outbound Voucher Type, Sync Direction &amp; Numbering Dropdowns
                </div>
                <div className="overflow-x-auto rounded-xl border border-slate-200 bg-white">
                  <table className="w-full text-left text-xs">
                    <thead className="bg-slate-50 text-slate-500">
                      <tr className="border-b border-slate-200">
                        <th className="px-3 py-2.5">App Transaction</th>
                        <th className="px-3 py-2.5">Default Tally Voucher Type</th>
                        <th className="px-3 py-2.5">Sync Direction</th>
                        <th className="px-3 py-2.5">Voucher Numbering Rule</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-slate-100">
                      {voucherMappings.map((row, idx) => (
                        <tr key={row.cat}>
                          <td className="px-3 py-2.5 font-semibold text-brand-navy">{row.cat}</td>
                          <td className="px-3 py-2.5">
                            <select
                              value={row.selectedTally}
                              onChange={(e) => {
                                const val = e.target.value;
                                setVoucherMappings((prev) =>
                                  prev.map((m, i) => (i === idx ? { ...m, selectedTally: val } : m))
                                );
                              }}
                              className="rounded-lg border border-slate-300 bg-white px-2.5 py-1.5"
                            >
                              {row.tallyOpts.map((opt) => (
                                <option key={opt} value={opt}>
                                  {opt}
                                </option>
                              ))}
                            </select>
                          </td>
                          <td className="px-3 py-2.5">
                            <select
                              value={row.dir}
                              onChange={(e) => {
                                const val = e.target.value;
                                setVoucherMappings((prev) =>
                                  prev.map((m, i) => (i === idx ? { ...m, dir: val } : m))
                                );
                              }}
                              className="rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 font-semibold"
                            >
                              <option value="Two-Way Sync">Two-Way Sync</option>
                              <option value="Tally -> App (F8)">Tally -&gt; App (F8)</option>
                              <option value="App -> Tally Only">App -&gt; Tally Only</option>
                            </select>
                          </td>
                          <td className="px-3 py-2.5">
                            <select
                              value={row.num}
                              onChange={(e) => {
                                const val = e.target.value;
                                setVoucherMappings((prev) =>
                                  prev.map((m, i) => (i === idx ? { ...m, num: val } : m))
                                );
                              }}
                              className="rounded-lg border border-slate-300 bg-white px-2.5 py-1.5"
                            >
                              <option value="Automatic (Ref Mapped)">Automatic (Ref Mapped)</option>
                              <option value="Automatic (Tally Series)">Automatic (Tally Series)</option>
                              <option value="Manual (Pre-Checked)">Manual (Pre-Checked)</option>
                            </select>
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </div>

              {/* 2. TWO-WAY SYNC CONFLICT PRIORITY CONFIGURATOR */}
              <div className="mt-4 rounded-xl border border-teal-600 bg-teal-50/40 p-4">
                <div className="flex flex-wrap items-start justify-between gap-2">
                  <div>
                    <div className="font-bold text-teal-900">
                      2. Two-Way Sync Conflict Priority (When Both Tally &amp; Server Edit Concurrently)
                    </div>
                    <p className="mt-0.5 text-xs text-slate-600">
                      Choose which system wins automatically on master fields. Financial collisions (Qty, Rate, Discount, Amount) ALWAYS quarantine into <strong>Web Ops &rarr; Sync Center</strong> for human sign-off.
                    </p>
                  </div>
                  <div className="flex flex-wrap gap-1.5">
                    <button
                      type="button"
                      onClick={() => applyPreset("HYBRID")}
                      className={`rounded-lg border px-2.5 py-1 text-xs font-semibold ${
                        policies.conflict_preset === "HYBRID"
                          ? "border-teal-700 bg-white text-teal-800"
                          : "border-slate-300 bg-white text-slate-700 hover:bg-slate-50"
                      }`}
                    >
                      Preset: Hybrid (Recommended)
                    </button>
                    <button
                      type="button"
                      onClick={() => applyPreset("TALLY_FIRST")}
                      className={`rounded-lg border px-2.5 py-1 text-xs font-semibold ${
                        policies.conflict_preset === "TALLY_FIRST"
                          ? "border-teal-700 bg-white text-teal-800"
                          : "border-slate-300 bg-white text-slate-700 hover:bg-slate-50"
                      }`}
                    >
                      Preset: Tally-First (CA Controls All)
                    </button>
                  </div>
                </div>

                <div className="mt-3 grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
                  {CONFLICT_SPEC_CARDS.map((card) => {
                    if (card.locked) {
                      return (
                        <div
                          key={card.key}
                          className="rounded-xl border border-amber-400 bg-amber-50 p-3"
                        >
                          <div className="font-bold text-amber-950">{card.label}</div>
                          <div className="mt-1 text-xs text-amber-800">{card.hint}</div>
                          <span className="mt-2 inline-block rounded-full bg-amber-200/70 px-2.5 py-0.5 text-xs font-bold text-amber-900">
                            Hold for review in Sync Center
                          </span>
                        </div>
                      );
                    }
                    const currentVal = policies.conflict_priority_rules?.[card.key] || "TALLY_WINS";
                    return (
                      <div
                        key={card.key}
                        className="rounded-xl border border-slate-200 bg-white p-3"
                      >
                        <div className="font-bold text-brand-navy">{card.label}</div>
                        <div className="mt-0.5 mb-2.5 text-xs text-slate-500">{card.hint}</div>
                        <div className="flex gap-1.5">
                          <button
                            type="button"
                            onClick={() => {
                              updateRule(card.key, "TALLY_WINS");
                              showToast(`Set "${card.label}" conflict winner to Tally Wins.`);
                            }}
                            className={`flex-1 rounded-lg border px-2 py-1.5 text-xs font-bold transition ${
                              currentVal === "TALLY_WINS"
                                ? "border-brand-navy bg-brand-navy text-white"
                                : "border-slate-200 bg-white text-slate-700 hover:bg-slate-50"
                            }`}
                          >
                            Tally Wins
                          </button>
                          <button
                            type="button"
                            onClick={() => {
                              updateRule(card.key, "APP_WINS");
                              showToast(`Set "${card.label}" conflict winner to App Wins.`);
                            }}
                            className={`flex-1 rounded-lg border px-2 py-1.5 text-xs font-bold transition ${
                              currentVal === "APP_WINS"
                                ? "border-teal-700 bg-teal-700 text-white"
                                : "border-slate-200 bg-white text-slate-700 hover:bg-slate-50"
                            }`}
                          >
                            App Wins
                          </button>
                        </div>
                      </div>
                    );
                  })}
                </div>
              </div>

              {/* 3. MULTI-SELECT INCLUDED VOUCHER & RECEIPT TYPES / GROUPS */}
              <div className="mt-4 rounded-xl border border-teal-400 bg-teal-50/40 p-4">
                <div className="mb-3 font-bold text-teal-900">
                  3. Included Tally Voucher &amp; Receipt Types / Groups (Multi-Select Tray)
                </div>
                <div className="grid gap-4 md:grid-cols-2">
                  <div>
                    <label className="block text-xs font-bold text-slate-700">
                      Include Tally Sales / Order Voucher Types
                    </label>
                    <div className="mt-1 flex gap-1.5">
                      <select
                        value={selSalesVch}
                        onChange={(e) => setSelSalesVch(e.target.value)}
                        className="flex-1 rounded-lg border border-slate-300 bg-white px-2.5 py-1.5"
                      >
                        <option value="GST Sales - B2B">GST Sales - B2B (Parent: Sales)</option>
                        <option value="Van Sales">Van Sales (Parent: Sales)</option>
                        <option value="B2C Retail Sales">B2C Retail Sales (Parent: Sales)</option>
                        <option value="Sales Order">Sales Order (Parent: Sales Orders)</option>
                        <option value="Credit Note">Credit Note (Parent: Credit Notes)</option>
                      </select>
                      <button
                        type="button"
                        onClick={() => addGroupChip("salesVch", selSalesVch)}
                        className="rounded-lg border border-slate-300 bg-white px-3 py-1.5 font-semibold hover:bg-slate-50"
                      >
                        + Add
                      </button>
                    </div>
                    <div className="mt-2 flex flex-wrap gap-1.5">
                      {includedGroups.salesVch.map((g, i) => (
                        <span
                          key={g}
                          className="inline-flex items-center gap-1.5 rounded-full border border-teal-600 bg-teal-100/70 px-2.5 py-1 text-xs font-bold text-teal-900"
                        >
                          {g}
                          <button
                            type="button"
                            onClick={() => removeGroupChip("salesVch", i)}
                            className="font-extrabold hover:text-teal-700"
                          >
                            &times;
                          </button>
                        </span>
                      ))}
                    </div>
                  </div>

                  <div>
                    <label className="block text-xs font-bold text-slate-700">
                      Include Tally Receipt / Payment Voucher Types
                    </label>
                    <div className="mt-1 flex gap-1.5">
                      <select
                        value={selReceiptVch}
                        onChange={(e) => setSelReceiptVch(e.target.value)}
                        className="flex-1 rounded-lg border border-slate-300 bg-white px-2.5 py-1.5"
                      >
                        <option value="Receipt">Receipt (Parent: Receipts)</option>
                        <option value="Bank Receipt">Bank Receipt (Parent: Receipts)</option>
                        <option value="UPI / NEFT Receipt">UPI / NEFT Receipt (Parent: Receipts)</option>
                        <option value="PDC Cheque Receipt">PDC Cheque Receipt (Parent: Receipts)</option>
                        <option value="Stock Journal">Stock Journal (Parent: Stock Journals)</option>
                      </select>
                      <button
                        type="button"
                        onClick={() => addGroupChip("receiptVch", selReceiptVch)}
                        className="rounded-lg border border-slate-300 bg-white px-3 py-1.5 font-semibold hover:bg-slate-50"
                      >
                        + Add
                      </button>
                    </div>
                    <div className="mt-2 flex flex-wrap gap-1.5">
                      {includedGroups.receiptVch.map((g, i) => (
                        <span
                          key={g}
                          className="inline-flex items-center gap-1.5 rounded-full border border-teal-600 bg-teal-100/70 px-2.5 py-1 text-xs font-bold text-teal-900"
                        >
                          {g}
                          <button
                            type="button"
                            onClick={() => removeGroupChip("receiptVch", i)}
                            className="font-extrabold hover:text-teal-700"
                          >
                            &times;
                          </button>
                        </span>
                      ))}
                    </div>
                  </div>
                </div>
              </div>

              {/* 4. RECEIPT, BANK, CASH & GST LEDGER DROPDOWNS */}
              <div className="mt-4 rounded-xl border border-slate-200 bg-slate-50/70 p-4">
                <div className="mb-3 font-bold text-brand-navy">
                  4. Receipt &amp; Accounting Ledger Mapping Dropdowns (Tally Ledgers)
                </div>
                <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-6">
                  <label className="block text-xs font-bold text-slate-700">
                    Cash Receipt Ledger (Tally)
                    <select
                      value={policies.ledger_mappings?.cash_ledger || "Cash"}
                      onChange={(e) =>
                        setPolicies({
                          ...policies,
                          ledger_mappings: { ...policies.ledger_mappings, cash_ledger: e.target.value },
                        })
                      }
                      className="mt-1 w-full rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 font-normal"
                    >
                      <option value="Cash">Cash</option>
                      <option value="Cash-in-Hand">Cash-in-Hand</option>
                      <option value="Petty Cash - Main">Petty Cash - Main</option>
                      <option value="Route Cash Clearing A/c">Route Cash Clearing A/c</option>
                    </select>
                  </label>

                  <label className="block text-xs font-bold text-slate-700">
                    UPI / NEFT / RTGS Bank Ledger
                    <select
                      value={policies.ledger_mappings?.bank_ledger || "HDFC Bank Current A/c - 4412"}
                      onChange={(e) =>
                        setPolicies({
                          ...policies,
                          ledger_mappings: { ...policies.ledger_mappings, bank_ledger: e.target.value },
                        })
                      }
                      className="mt-1 w-full rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 font-normal"
                    >
                      <option value="HDFC Bank Current A/c - 4412">HDFC Bank Current A/c - 4412</option>
                      <option value="HDFC Bank Current A/c">HDFC Bank Current A/c</option>
                      <option value="ICICI Bank OD A/c - 8890">ICICI Bank OD A/c - 8890</option>
                      <option value="SBI Current A/c - 1102">SBI Current A/c - 1102</option>
                    </select>
                  </label>

                  <label className="block text-xs font-bold text-slate-700">
                    Cheque / PDC Bank Ledger
                    <select
                      value={policies.ledger_mappings?.cheque_bank_ledger || "HDFC Bank Current A/c - 4412"}
                      onChange={(e) =>
                        setPolicies({
                          ...policies,
                          ledger_mappings: { ...policies.ledger_mappings, cheque_bank_ledger: e.target.value },
                        })
                      }
                      className="mt-1 w-full rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 font-normal"
                    >
                      <option value="HDFC Bank Current A/c - 4412">HDFC Bank Current A/c - 4412</option>
                      <option value="Cheques in Hand">Cheques in Hand</option>
                    </select>
                  </label>

                  <label className="block text-xs font-bold text-slate-700">
                    Receipt Bill Knock-Off Rule
                    <select
                      value={policies.ledger_mappings?.receipt_alloc_rule || "Agst Ref (Exact Invoice Match) -> New Ref fallback"}
                      onChange={(e) =>
                        setPolicies({
                          ...policies,
                          ledger_mappings: { ...policies.ledger_mappings, receipt_alloc_rule: e.target.value },
                        })
                      }
                      className="mt-1 w-full rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 font-normal"
                    >
                      <option value="Agst Ref (Exact Invoice Match) -> New Ref fallback">
                        Agst Ref (Exact Invoice Match) -&gt; New Ref fallback
                      </option>
                      <option value="FIFO Auto-Knockoff Oldest Open Bills">
                        FIFO Auto-Knockoff Oldest Open Bills
                      </option>
                    </select>
                  </label>

                  <label className="block text-xs font-bold text-slate-700">
                    Output CGST / SGST / IGST Ledgers
                    <select
                      value={`${policies.ledger_mappings?.cgst_ledger || "Output CGST"} / ${policies.ledger_mappings?.sgst_ledger || "Output SGST"} / ${policies.ledger_mappings?.igst_ledger || "Output IGST"}`}
                      onChange={(e) => {
                        const [cgst, sgst, igst] = e.target.value.split(" / ");
                        setPolicies({
                          ...policies,
                          ledger_mappings: {
                            ...policies.ledger_mappings,
                            cgst_ledger: cgst || "Output CGST",
                            sgst_ledger: sgst || "Output SGST",
                            igst_ledger: igst || "Output IGST",
                          },
                        });
                      }}
                      className="mt-1 w-full rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 font-normal"
                    >
                      <option value="Output CGST / Output SGST / Output IGST">
                        Output CGST / Output SGST / Output IGST
                      </option>
                    </select>
                  </label>

                  <label className="block text-xs font-bold text-slate-700">
                    Paise Round-Off Ledger
                    <select
                      value={policies.ledger_mappings?.round_off_ledger || "Round Off (Indirect Expenses/Income)"}
                      onChange={(e) =>
                        setPolicies({
                          ...policies,
                          ledger_mappings: { ...policies.ledger_mappings, round_off_ledger: e.target.value },
                        })
                      }
                      className="mt-1 w-full rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 font-normal"
                    >
                      <option value="Round Off (Indirect Expenses/Income)">
                        Round Off (Indirect Expenses/Income)
                      </option>
                    </select>
                  </label>
                </div>
              </div>

              {/* 5. SEARCHABLE MASTER GROUP & GODOWN SCOPE PICKER */}
              <div className="mt-4 rounded-xl border border-slate-200 bg-slate-50/70 p-4">
                <div className="mb-3 font-bold text-brand-navy">
                  5. Included Ledger Groups, Stock Groups &amp; Godowns / Vans (Selected Tray)
                </div>
                <div className="grid gap-4 md:grid-cols-3">
                  <div>
                    <label className="block text-xs font-bold text-slate-700">
                      Add Tally Ledger Group
                    </label>
                    <div className="mt-1 flex gap-1.5">
                      <select
                        value={selLedgerGrp}
                        onChange={(e) => setSelLedgerGrp(e.target.value)}
                        className="flex-1 rounded-lg border border-slate-300 bg-white px-2.5 py-1.5"
                      >
                        <option value="Sundry Debtors">Sundry Debtors (Primary)</option>
                        <option value="Outstation Dealers">Outstation Dealers</option>
                        <option value="Modern Trade Chains">Modern Trade Chains</option>
                      </select>
                      <button
                        type="button"
                        onClick={() => addGroupChip("ledger", selLedgerGrp)}
                        className="rounded-lg border border-slate-300 bg-white px-3 py-1.5 font-semibold hover:bg-slate-50"
                      >
                        + Add
                      </button>
                    </div>
                    <div className="mt-2 flex flex-wrap gap-1.5">
                      {includedGroups.ledger.map((g, i) => (
                        <span
                          key={g}
                          className="inline-flex items-center gap-1.5 rounded-full border border-teal-700 bg-teal-50 px-2.5 py-1 text-xs font-bold text-teal-900"
                        >
                          {g}
                          <button
                            type="button"
                            onClick={() => removeGroupChip("ledger", i)}
                            className="font-extrabold hover:text-teal-700"
                          >
                            &times;
                          </button>
                        </span>
                      ))}
                    </div>
                  </div>

                  <div>
                    <label className="block text-xs font-bold text-slate-700">
                      Add Tally Stock Group
                    </label>
                    <div className="mt-1 flex gap-1.5">
                      <select
                        value={selStockGrp}
                        onChange={(e) => setSelStockGrp(e.target.value)}
                        className="flex-1 rounded-lg border border-slate-300 bg-white px-2.5 py-1.5"
                      >
                        <option value="Finished Goods">Finished Goods</option>
                        <option value="Beverages">Beverages</option>
                        <option value="Edible Oils">Edible Oils</option>
                      </select>
                      <button
                        type="button"
                        onClick={() => addGroupChip("stock", selStockGrp)}
                        className="rounded-lg border border-slate-300 bg-white px-3 py-1.5 font-semibold hover:bg-slate-50"
                      >
                        + Add
                      </button>
                    </div>
                    <div className="mt-2 flex flex-wrap gap-1.5">
                      {includedGroups.stock.map((g, i) => (
                        <span
                          key={g}
                          className="inline-flex items-center gap-1.5 rounded-full border border-teal-700 bg-teal-50 px-2.5 py-1 text-xs font-bold text-teal-900"
                        >
                          {g}
                          <button
                            type="button"
                            onClick={() => removeGroupChip("stock", i)}
                            className="font-extrabold hover:text-teal-700"
                          >
                            &times;
                          </button>
                        </span>
                      ))}
                    </div>
                  </div>

                  <div>
                    <label className="block text-xs font-bold text-slate-700">
                      Add Godown / Van
                    </label>
                    <div className="mt-1 flex gap-1.5">
                      <select
                        value={selGodown}
                        onChange={(e) => setSelGodown(e.target.value)}
                        className="flex-1 rounded-lg border border-slate-300 bg-white px-2.5 py-1.5"
                      >
                        <option value="Main Godown">Main Godown (Warehouse)</option>
                        <option value="Delivery Van 01">Delivery Van 01 (Van)</option>
                        <option value="North Depot">North Depot (Warehouse)</option>
                      </select>
                      <button
                        type="button"
                        onClick={() => addGroupChip("godown", selGodown)}
                        className="rounded-lg border border-slate-300 bg-white px-3 py-1.5 font-semibold hover:bg-slate-50"
                      >
                        + Add
                      </button>
                    </div>
                    <div className="mt-2 flex flex-wrap gap-1.5">
                      {includedGroups.godown.map((g, i) => (
                        <span
                          key={g}
                          className="inline-flex items-center gap-1.5 rounded-full border border-teal-700 bg-teal-50 px-2.5 py-1 text-xs font-bold text-teal-900"
                        >
                          {g}
                          <button
                            type="button"
                            onClick={() => removeGroupChip("godown", i)}
                            className="font-extrabold hover:text-teal-700"
                          >
                            &times;
                          </button>
                        </span>
                      ))}
                    </div>
                  </div>
                </div>
              </div>
            </div>

            <div className="space-y-3 rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs">
              <div className="text-sm font-bold text-brand-navy">
                Canonical Master Aliases ({aliases.length})
              </div>
              <p className="text-xs text-slate-500">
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
                className="grid gap-2 sm:grid-cols-4"
              >
                <select
                  value={aliasType}
                  onChange={(e) => setAliasType(e.target.value)}
                  className="rounded-lg border border-slate-300 px-2.5 py-1.5"
                >
                  <option value="STOCK_ITEM">STOCK_ITEM</option>
                  <option value="LEDGER_PARTY">LEDGER_PARTY</option>
                  <option value="ROUTE_AREA">ROUTE_AREA</option>
                </select>
                <input
                  value={aliasCanonical}
                  onChange={(e) => setAliasCanonical(e.target.value)}
                  placeholder="Code (e.g. SKU-TEA-500)"
                  required
                  className="rounded-lg border border-slate-300 px-2.5 py-1.5 font-mono"
                />
                <input
                  value={aliasName}
                  onChange={(e) => setAliasName(e.target.value)}
                  placeholder="Tally / Colloquial Alias"
                  required
                  className="rounded-lg border border-slate-300 px-2.5 py-1.5"
                />
                <button
                  type="submit"
                  className="rounded-lg bg-brand-navy px-3 py-1.5 font-semibold text-white"
                >
                  + Map Master Alias
                </button>
              </form>
              <div className="max-h-56 space-y-1.5 overflow-y-auto font-mono text-xs">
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
                <div className="flex items-center gap-2 text-sm font-bold text-brand-navy">
                  <Users className="h-4 w-4 text-teal-700" /> Users, Sync Delegation, Seat Cap &amp; AI Caps
                </div>
                <div className="flex items-center gap-2">
                  <span className="rounded-full bg-teal-50 px-2.5 py-1 font-mono text-xs font-bold text-teal-800">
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

              {managerOptions.length > 0 && (
                <div className="flex flex-wrap items-center gap-2 rounded-xl border border-slate-200 bg-slate-50 p-3">
                  <span className="font-semibold text-slate-700">Sales teams:</span>
                  <span className="text-slate-600">assign every field rep and delivery executive to</span>
                  <label className="sr-only" htmlFor="bulk-manager">Manager</label>
                  <select
                    id="bulk-manager"
                    value={bulkManagerId}
                    onChange={(e) => setBulkManagerId(e.target.value)}
                    className="rounded border border-slate-300 bg-white px-2 py-1 text-xs"
                  >
                    <option value="">Choose a manager…</option>
                    {managerOptions.map((m) => (
                      <option key={m.id} value={m.id}>
                        {m.full_name}
                      </option>
                    ))}
                  </select>
                  <button
                    onClick={() => void assignAllToManager()}
                    disabled={!bulkManagerId}
                    className="rounded bg-brand-navy px-3 py-1 text-xs font-semibold text-white disabled:opacity-40"
                  >
                    Assign all
                  </button>
                  <span className="text-xs text-slate-500">Managers see only their team&apos;s orders and reports.</span>
                </div>
              )}

              <div className="overflow-x-auto rounded-xl border border-slate-200">
                <table className="w-full text-left">
                  <thead className="bg-slate-50 text-slate-500">
                    <tr>
                      <th className="px-3 py-2">User</th>
                      <th className="px-3 py-2">Phone &amp; Email</th>
                      <th className="px-3 py-2">Role</th>
                      <th className="px-3 py-2">Reports to</th>
                      <th className="px-3 py-2">Sync Access</th>
                      <th className="px-3 py-2">AI Cap</th>
                      <th className="px-3 py-2">Status</th>
                      <th className="px-3 py-2 text-right">Actions</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-slate-100">
                    {filteredUsers.map((u) => (
                      <tr key={u.id}>
                        <td className="px-3 py-2 font-semibold text-brand-navy">
                          {u.full_name}
                          {u.id === session?.user_id && (
                            <span className="ml-1.5 rounded bg-teal-50 px-1.5 py-0.5 text-[12px] text-teal-700">
                              YOU
                            </span>
                          )}
                        </td>
                        <td className="px-3 py-2">
                          <div className="font-mono">{u.phone_e164}</div>
                          {u.email && <div className="text-xs text-slate-500">{u.email}</div>}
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
                            className="rounded border border-slate-300 bg-white px-2 py-1 font-mono text-xs disabled:opacity-60"
                          >
                            {TENANT_ROLES.map((r) => (
                              <option key={r} value={r}>
                                {r}
                              </option>
                            ))}
                          </select>
                        </td>
                        <td className="px-3 py-2">
                          {u.role === "ADMIN" || u.role === "ACCOUNTANT" ? (
                            <span className="text-xs text-slate-400">Sees whole company</span>
                          ) : (
                            <select
                              aria-label={`Manager for ${u.full_name}`}
                              value={u.manager_user_id || ""}
                              onChange={(e) =>
                                void patchUser(
                                  u.id,
                                  { manager_user_id: e.target.value },
                                  e.target.value
                                    ? `${u.full_name} now reports to ${users.find((m) => m.id === e.target.value)?.full_name ?? "the manager"}.`
                                    : `Removed ${u.full_name}'s manager.`
                                )
                              }
                              className="max-w-[10rem] rounded border border-slate-300 bg-white px-2 py-1 text-xs"
                            >
                              <option value="">No manager</option>
                              {managerOptions
                                .filter((m) => m.id !== u.id)
                                .map((m) => (
                                  <option key={m.id} value={m.id}>
                                    {m.full_name}
                                  </option>
                                ))}
                            </select>
                          )}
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
                            className={`rounded px-2 py-0.5 font-mono text-xs ${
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
                              className="w-16 rounded border border-slate-300 px-1.5 py-0.5 font-mono text-xs"
                            />
                            <span className="font-mono text-[12px] text-slate-500">used {u.ai_credits_used_today ?? 0} today</span>
                          </div>
                        </td>
                        <td className="px-3 py-2">
                          <span
                            className={`rounded-full px-2 py-0.5 font-mono text-[12px] font-bold ${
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
                              className="inline-flex items-center gap-1 rounded border border-slate-300 px-2 py-0.5 text-xs font-semibold hover:bg-slate-50"
                            >
                              <Pencil className="h-3 w-3" /> Edit
                            </button>
                            <button
                              onClick={() =>
                                window.confirm(`Sign ${u.full_name} out of every device? Unsynced work on their phone stays on the phone.`) &&
                                void patchUser(
                                  u.id,
                                  { force_logout: true },
                                  `Signed out & revoked devices for ${u.full_name}.`
                                )
                              }
                              className="inline-flex items-center gap-1 rounded border border-amber-300 bg-amber-50 px-2 py-0.5 text-xs font-semibold text-amber-800"
                            >
                              <LogOut className="h-3 w-3" /> Force Sign-Out
                            </button>
                            {u.id !== session?.user_id && (
                              <button
                                onClick={() =>
                                  (u.status !== "ACTIVE" ||
                                    window.confirm(`Disable ${u.full_name}? They will be signed out and their seat freed.`)) &&
                                  void patchUser(
                                    u.id,
                                    { status: u.status === "ACTIVE" ? "SUSPENDED" : "ACTIVE" },
                                    `${u.status === "ACTIVE" ? "Disabled" : "Re-enabled"} ${u.full_name}.`
                                  )
                                }
                                className="rounded border border-slate-300 px-2.5 py-0.5 text-xs font-semibold hover:bg-slate-50"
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
                  <div className="text-sm font-bold text-brand-navy">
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
                      className="rounded-lg bg-brand-navy px-4 py-1.5 font-semibold text-white"
                    >
                      Save User
                    </button>
                  </div>
                </form>
              </div>
            )}

            <div className="space-y-3 rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
              <div className="flex items-center gap-2 text-sm font-bold text-brand-navy">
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
                      <div className="font-mono text-xs text-slate-500">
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
              <div className="flex items-center gap-2 text-sm font-bold text-brand-navy">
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
                  <label className="flex items-center gap-2 font-medium">
                    <input
                      type="checkbox"
                      checked={!!policies.require_customer_approval}
                      onChange={(e) =>
                        setPolicies({ ...policies, require_customer_approval: e.target.checked })
                      }
                    />
                    Approve customers added by reps before they go to Tally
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
              <div className="flex items-center gap-2 text-sm font-bold text-brand-navy">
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
                        <span className="shrink-0 font-mono text-xs text-slate-500">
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
                  <div className="text-xs text-slate-500">{lbl}</div>
                  <div className="mt-1 font-mono text-lg font-bold text-brand-navy">{val}</div>
                </div>
              ))}
            </div>
            <div className="grid gap-6 lg:grid-cols-2">
              <div className="rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs space-y-3">
                <div className="flex items-center gap-2 text-sm font-bold text-brand-navy">
                  <BarChart3 className="h-4 w-4 text-teal-700" /> Users by Role
                </div>
                {TENANT_ROLES.map((r) => {
                  const n = users.filter((u) => u.role === r).length;
                  const pct = users.length ? Math.round((n / users.length) * 100) : 0;
                  return (
                    <div key={r}>
                      <div className="flex justify-between font-mono text-xs">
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
                <div className="flex items-center gap-2 text-sm font-bold text-brand-navy">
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
                    <tbody className="font-mono text-xs">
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
                <div className="flex items-center gap-1.5 text-xs text-slate-500">
                  <Package className="h-3.5 w-3.5" /> Plan
                </div>
                <div className="mt-1 font-mono text-lg font-bold text-brand-navy">{license?.plan_tier || "DEV"}</div>
                <div className="text-xs text-slate-500">
                  {license?.deployment_mode || "DEV"} · {license?.status || "UNCONFIGURED"}
                  {billing?.trial_ends_at ? ` · Trial until ${billing.trial_ends_at.slice(0, 10)}` : ""}
                </div>
              </div>
              <div className="rounded-2xl border border-slate-200 bg-white p-4 shadow-xs">
                <div className="flex items-center gap-1.5 text-xs text-slate-500">
                  <Users className="h-3.5 w-3.5" /> Seats
                </div>
                <div className="mt-1 font-mono text-lg font-bold text-brand-navy">
                  {license?.active_users_count ?? activeUsersCount} / {license?.max_active_users ?? "∞"}
                </div>
              </div>
              <div className="rounded-2xl border border-teal-200 bg-teal-50 p-4 shadow-xs">
                <div className="flex items-center gap-1.5 text-xs text-teal-800">
                  <Wallet className="h-3.5 w-3.5" /> AI Credits
                </div>
                <div className="mt-1 font-mono text-lg font-bold text-teal-900">{billing?.ai_credit_balance ?? aiUsage?.ai_credit_balance ?? "—"}</div>
                <div className="text-xs text-teal-800">{billing?.ai_credits_used_30d ?? 0} used in last 30 days</div>
              </div>
              <div className="rounded-2xl border border-emerald-200 bg-emerald-50 p-4 shadow-xs">
                <div className="flex items-center gap-1.5 text-xs text-emerald-800">
                  <MessageSquare className="h-3.5 w-3.5" /> WhatsApp Credits
                </div>
                <div className="mt-1 font-mono text-lg font-bold text-emerald-900">{billing?.wa_credit_balance ?? "—"}</div>
                <div className="text-xs text-emerald-800">{billing?.wa_messages_used_30d ?? 0} messages in last 30 days</div>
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
                <div className="flex items-center gap-2 text-sm font-bold text-brand-navy">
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
                <button type="submit" className="rounded-lg bg-brand-navy px-4 py-2 font-semibold text-white">
                  Submit for Approval
                </button>
              </form>

              <div className="rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs space-y-3 lg:col-span-2">
                <div className="text-sm font-bold text-brand-navy">Payments &amp; Pack History</div>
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
                    <tbody className="font-mono text-xs">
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
                  <div className="space-y-1 font-mono text-xs text-slate-600">
                    {billing!.pack_history.slice(0, 8).map((h, i) => (
                      <div key={i}>
                        {h.created_at.slice(0, 10)} · +{h.credits} {h.credit_type} · {h.source}
                        {h.amount_inr ? ` · ${inr(h.amount_inr)}` : ""}
                      </div>
                    ))}
                  </div>
                )}
                <div className="border-t border-slate-100 pt-3">
                  <div className="mb-1 font-semibold text-brand-navy">Module Feature Toggles (Click to Enable / Disable)</div>
                  <p className="mb-2 text-xs text-slate-500">
                    Controls which modules are active for your company portal and field team.
                  </p>
                  <div className="flex flex-wrap gap-1.5">
                    {Object.entries(tenantFlags).map(([k, v]) => (
                      <button
                        key={k}
                        type="button"
                        onClick={async () => {
                          if (!session) return;
                          try {
                            await apiFetch(
                              "/v1/admin/feature-flags",
                              { method: "PUT", body: JSON.stringify({ flag_key: k, enabled: !v }) },
                              session.access_token
                            );
                            setTenantFlags((prev) => ({ ...prev, [k]: !v }));
                            window.dispatchEvent(new Event("orderbeat:flags-updated"));
                            showToast(`Module ${k} ${!v ? "enabled" : "disabled"}`);
                          } catch (err) {
                            showToast(err instanceof Error ? err.message : "Failed to toggle module");
                          }
                        }}
                        className={`rounded px-2.5 py-1 font-mono text-[12px] font-semibold transition ${
                          v
                            ? "bg-teal-50 text-teal-700 ring-1 ring-teal-200 hover:bg-teal-100"
                            : "bg-slate-100 text-slate-400 line-through hover:bg-slate-200"
                        }`}
                      >
                        {k}: {v ? "ON" : "OFF"}
                      </button>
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
                <div className="flex items-center gap-2 text-sm font-bold text-brand-navy">
                  <Key className="h-4 w-4 text-teal-700" /> SaaS / On-Prem Ed25519 License
                </div>
                <span className="rounded-full bg-teal-50 px-2.5 py-0.5 font-mono font-semibold text-teal-700">
                  {license?.status || "UNCONFIGURED"}
                </span>
              </div>
              {license && (
                <div className="grid grid-cols-3 gap-2 rounded-xl bg-slate-50 p-3 font-mono text-xs">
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
                className="w-full rounded-lg border border-slate-300 p-2.5 font-mono text-xs"
              />
              <button
                type="submit"
                className="rounded-lg bg-brand-navy px-4 py-2 font-semibold text-white"
              >
                Verify &amp; Activate License
              </button>
            </form>

            <div className="space-y-3 rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs">
              <div className="flex items-center gap-2 text-sm font-bold text-brand-navy">
                <Crown className="h-4 w-4 text-teal-700" /> Tenant Scope &amp; Platform Governance
              </div>
              <p className="text-slate-600">
                Multi-tenant provisioning, AI credit top-ups, retailer portal activation, and Ed25519 license signing are isolated to the OrderBeat Platform Operator console (
                <span className="font-mono font-semibold">QS-PLATFORM</span>).
              </p>
              <div className="rounded-xl bg-slate-50 p-3 text-xs text-slate-600">
                Current Tenant: <strong className="text-brand-navy">{session?.legal_name}</strong> (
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
              <div className="flex items-center gap-2 text-sm font-bold text-brand-navy">
                <Crown className="h-4 w-4 text-teal-700" /> Tenant Directory, Active Seats &amp; Tally Fleet Health ({tenants.filter((t) => !t.is_platform_hq).length} customers)
              </div>
              {isSuper && (
                <Link href="/super-admin" className="rounded-lg bg-teal-700 px-3 py-1.5 font-semibold text-white hover:bg-teal-800">
                  Onboard / Manage Tenants
                </Link>
              )}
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
                    <th className="pb-2 pr-4">Tally connection</th>
                    <th className="pb-2 pr-4 text-right">AI / WA Credits</th>
                    <th className="pb-2 pr-4">Status</th>
                    <th className="pb-2">Break-Glass</th>
                  </tr>
                </thead>
                <tbody>
                  {tenants.map((t) => {
                    // Any agent-token call counts: the LAN connector and the Tally add-on both use one.
                    const seenH = t.agent_last_seen_at ? (Date.now() - Date.parse(t.agent_last_seen_at.replace(" ", "T"))) / 3600000 : null;
                    const viaAddon = Boolean(t.tdl_last_seen_at);
                    return (
                      <tr key={t.id} className="border-b border-slate-100">
                        <td className="py-2 pr-4 font-medium">
                          {t.legal_name}
                          {t.is_platform_hq && <span className="ml-1.5 rounded bg-teal-50 px-1.5 py-0.5 text-[12px] text-teal-700">HQ</span>}
                          <div className="font-mono text-[12px] text-slate-500">{t.workspace_code}</div>
                        </td>
                        <td className="py-2 pr-4 font-mono">{t.plan_tier || "—"}</td>
                        <td className="py-2 pr-4 font-mono">{t.active_users_count} / {t.max_active_users || "∞"}</td>
                        <td className="py-2 pr-4">{transportLabel(t.deployment_mode)}</td>
                        <td className="py-2 pr-4">
                          <span className={`rounded px-1.5 py-0.5 text-[12px] font-semibold ${seenH === null ? "bg-slate-100 text-slate-500" : seenH < 1 ? "bg-green-100 text-green-700" : seenH < 24 ? "bg-amber-100 text-amber-700" : "bg-rose-100 text-rose-700"}`}>
                            {seenH === null ? "Not connected" : seenH < 1 ? "Online" : `${Math.round(seenH)}h ago`}
                          </span>
                          {seenH !== null && (
                            <div className="mt-0.5 text-[12px] text-slate-500">
                              {viaAddon ? `Tally add-on${t.tdl_version ? ` v${t.tdl_version}` : ""}` : "LAN connector"}
                            </div>
                          )}
                          {t.sync_halted && <span className="ml-1 rounded bg-rose-100 px-1.5 py-0.5 text-[12px] font-semibold text-rose-700">Sync paused</span>}
                        </td>
                        <td className="py-2 pr-4 text-right font-mono">{t.ai_credit_balance} / {t.wa_credit_balance ?? 0}</td>
                        <td className="py-2 pr-4">
                          <span className={`rounded px-1.5 py-0.5 text-[12px] font-semibold ${t.is_read_only ? "bg-rose-100 text-rose-700" : t.license_status === "ACTIVE" ? "bg-green-100 text-green-700" : "bg-amber-100 text-amber-700"}`}>
                            {t.is_read_only ? "READ-ONLY" : t.license_status || "UNLICENSED"}
                          </span>
                        </td>
                        <td className="py-2">
                          {!t.is_platform_hq && isSuper && (
                            <button
                              onClick={() => void superCall("/v1/super-admin/tenants", "PATCH", { company_id: t.id, is_read_only: !t.is_read_only }, `${t.is_read_only ? "Unfroze" : "Froze"} ${t.legal_name}.`)}
                              className="rounded border border-rose-300 px-2 py-0.5 text-xs font-semibold text-rose-700"
                            >
                              {t.is_read_only ? "Unfreeze" : "Freeze"}
                            </button>
                          )}
                          {!t.is_platform_hq && isSupport && (
                            <button
                              type="button"
                              onClick={() => {
                                setSupTargetCo(t.id);
                                changeTab("support");
                              }}
                              className="rounded border border-teal-300 bg-teal-50 px-2 py-0.5 text-xs font-semibold text-teal-800"
                            >
                              Request Access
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
                <div className="flex items-center gap-2 text-sm font-bold text-brand-navy">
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
                  // No AI, WhatsApp or storage use recorded means no cost yet, not a 100% margin.
                  ["Margin %", (usage?.totals.variable_cost_inr ?? 0) === 0 ? "No usage recorded" : `${(usage?.totals.gross_margin_pct ?? 0).toFixed(1)}%`],
                ].map(([lbl, val]) => (
                  <div key={lbl} className="rounded-xl bg-slate-50 p-3">
                    <div className="text-xs text-slate-500">{lbl}</div>
                    <div className="mt-1 font-mono text-lg font-bold text-brand-navy">{val}</div>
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
                <div className="text-sm font-bold text-brand-navy">Unit Costs, Seat Prices &amp; Packs</div>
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
                <button type="submit" className="rounded-lg bg-brand-navy px-4 py-2 font-semibold text-white">Save Pricing</button>
              </form>
            )}
          </div>
        )}

        {tab === "renewals" && (
          <div className="space-y-6 text-xs">
            <div className="rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs space-y-3">
              <div className="flex items-center gap-2 text-sm font-bold text-brand-navy">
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
                            <span className={`rounded px-1.5 py-0.5 text-[12px] font-semibold ${alert === "OK" ? "bg-green-100 text-green-700" : alert === "RENEW SOON" ? "bg-amber-100 text-amber-700" : "bg-rose-100 text-rose-700"}`}>{alert}</span>
                          </td>
                          <td className="py-2 pr-4 font-mono">{trialD !== null && trialD > 0 ? `${trialD}d left` : "—"}</td>
                          <td className="py-2">
                            <div className="flex gap-1.5">
                              <button onClick={() => void superCall(`/v1/super-admin/tenants/${t.id}/trial`, "POST", { days: 14 }, `Started 14-day trial for ${t.legal_name}.`)} className="rounded border border-slate-300 px-2 py-0.5 text-xs font-semibold">14d Trial</button>
                              {trialD !== null && trialD > 0 && (
                                <button onClick={() => void superCall(`/v1/super-admin/tenants/${t.id}/trial`, "POST", { days: 0 }, `Ended trial for ${t.legal_name}.`)} className="rounded border border-slate-300 px-2 py-0.5 text-xs font-semibold">End Trial</button>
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
              <div className="flex items-center gap-2 text-sm font-bold text-brand-navy">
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
                  <tbody className="font-mono text-xs">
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
              <div className="flex items-center gap-2 text-sm font-bold text-brand-navy">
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
                  <tr className="border-b-2 border-slate-200 bg-slate-50/80">
                    <td className="py-2 pr-3 font-bold text-brand-navy">Platform Default (All Tenants)</td>
                    <td className="py-2 pr-3 text-xs text-slate-400">—</td>
                    {flagDefs.map((f) => (
                      <td key={f.flag_key} className="py-2 pr-3">
                        <button
                          onClick={() =>
                            void superCall(
                              "/v1/super-admin/feature-flags",
                              "POST",
                              { flag_key: f.flag_key, description: f.description, default_enabled: !f.default_enabled },
                              `Global default for ${f.flag_key} set to ${!f.default_enabled ? "ON" : "OFF"}.`
                            )
                          }
                          title="Toggle global default for all companies without an override"
                          className={`rounded px-2 py-0.5 font-mono text-xs font-semibold ${
                            f.default_enabled ? "bg-teal-100 text-teal-800" : "bg-slate-200 text-slate-600"
                          }`}
                        >
                          {f.default_enabled ? "DEFAULT ON" : "DEFAULT OFF"}
                        </button>
                      </td>
                    ))}
                  </tr>
                  {flagRows.map((row) => {
                    const t = tenants.find((x) => x.id === row.company_id);
                    return (
                      <tr key={row.company_id} className="border-b border-slate-100">
                        <td className="py-2 pr-3 font-medium">{row.legal_name}</td>
                        <td className="py-2 pr-3">
                          {t && (
                            <button onClick={() => void superCall("/v1/super-admin/tenants", "PATCH", { company_id: t.id, retailer_portal_enabled: !t.retailer_portal_enabled }, `Retailer portal ${t.retailer_portal_enabled ? "off" : "on"} for ${t.legal_name}.`)} className={`rounded px-2 py-0.5 font-mono text-xs ${t.retailer_portal_enabled ? "bg-teal-50 text-teal-700" : "bg-slate-100 text-slate-500"}`}>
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
                                <button onClick={() => void superCall("/v1/super-admin/feature-flags", "PUT", { company_id: row.company_id, flag_key: f.flag_key, enabled: !on }, `${f.flag_key} ${on ? "off" : "on"} for ${row.legal_name}.`)} className={`rounded px-2 py-0.5 font-mono text-xs ${on ? "bg-teal-50 text-teal-700" : "bg-slate-100 text-slate-500"} ${overridden ? "ring-1 ring-teal-300" : ""}`}>
                                  {on ? "ON" : "OFF"}
                                </button>
                                {overridden && (
                                  <button title="Reset to platform default" onClick={() => void superCall("/v1/super-admin/feature-flags", "PUT", { company_id: row.company_id, flag_key: f.flag_key }, `${f.flag_key} reset to default for ${row.legal_name}.`)} className="text-[12px] text-teal-600">↺</button>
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
              <p className="text-xs text-slate-500">Outlined values override the platform default; ↺ resets them.</p>
            </div>
            <div className="rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs space-y-3 overflow-x-auto">
              <div className="flex items-center gap-2 text-sm font-bold text-brand-navy">
                <Sliders className="h-4 w-4 text-teal-700" /> Tally Sync Company Licenses &amp; Validity Period
              </div>
              <p className="text-xs text-slate-500">
                Control how many OrderBeat companies each tenant can lock to Tally Sync and extend license validity when they purchase additional licenses.
              </p>
              <table className="w-full text-left">
                <thead>
                  <tr className="border-b border-slate-200 text-slate-500">
                    <th className="pb-2 pr-3">Tenant</th>
                    <th className="pb-2 pr-3">Status</th>
                    <th className="pb-2 pr-3">Companies connected / allowed</th>
                    <th className="pb-2 pr-3">Valid Until</th>
                    <th className="pb-2">Actions</th>
                  </tr>
                </thead>
                <tbody>
                  {flagRows.map((row) => {
                    const lic = row.tally_sync_license;
                    const draft = saSyncEdits[row.company_id] || {
                      max_companies: lic?.max_companies ?? 1,
                      expires_at: lic?.expires_at ?? "",
                    };
                    return (
                      <tr key={row.company_id} className="border-b border-slate-100">
                        <td className="py-2 pr-3 font-medium">{row.legal_name}</td>
                        <td className="py-2 pr-3">
                          <span className={`rounded px-2 py-0.5 font-mono text-[12px] font-semibold ${
                            !row.flags["tally_sync"] ? "bg-slate-100 text-slate-500" : lic?.expired ? "bg-rose-100 text-rose-700" : "bg-teal-50 text-teal-700"
                          }`}>
                            {!row.flags["tally_sync"] ? "DISABLED" : lic?.expired ? "EXPIRED" : "ACTIVE"}
                          </span>
                        </td>
                        <td className="py-2 pr-3">
                          <div className="flex items-center gap-2 font-mono">
                            <span>{lic?.used_companies ?? 0} locked /</span>
                            <input
                              type="number"
                              min={1}
                              max={100}
                              value={draft.max_companies}
                              onChange={(e) =>
                                setSaSyncEdits((prev) => ({
                                  ...prev,
                                  [row.company_id]: { ...draft, max_companies: Number(e.target.value) },
                                }))
                              }
                              className="w-16 rounded border border-slate-300 px-2 py-1 text-xs"
                            />
                          </div>
                        </td>
                        <td className="py-2 pr-3">
                          <input
                            type="date"
                            value={draft.expires_at}
                            onChange={(e) =>
                              setSaSyncEdits((prev) => ({
                                ...prev,
                                [row.company_id]: { ...draft, expires_at: e.target.value },
                              }))
                            }
                            className="rounded border border-slate-300 px-2 py-1 font-mono text-xs"
                          />
                        </td>
                        <td className="py-2 space-x-1.5">
                          <button
                            type="button"
                            onClick={() =>
                              void superCall(
                                `/v1/super-admin/tenants/${row.company_id}/tally-sync-license`,
                                "POST",
                                { max_companies: draft.max_companies, expires_at: draft.expires_at },
                                `Updated Tally Sync license for ${row.legal_name}.`
                              )
                            }
                            className="rounded-lg bg-brand-navy px-2.5 py-1 text-xs font-semibold text-white"
                          >
                            Save
                          </button>
                          <button
                            type="button"
                            onClick={() =>
                              void superCall(
                                `/v1/super-admin/tenants/${row.company_id}/tally-sync-license`,
                                "POST",
                                { extend_days: 365 },
                                `Extended Tally Sync validity +1 year for ${row.legal_name}.`
                              )
                            }
                            className="rounded-lg border border-teal-300 bg-teal-50 px-2.5 py-1 text-xs font-semibold text-teal-800"
                          >
                            +1 Year
                          </button>
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>

            <form
              onSubmit={(e) => {
                e.preventDefault();
                void superCall(
                  "/v1/super-admin/feature-flags",
                  "POST",
                  { flag_key: newFlagKey, description: newFlagDesc, default_enabled: newFlagDefault },
                  `Created flag ${newFlagKey} (default ${newFlagDefault ? "ON" : "OFF"}).`
                );
                setNewFlagKey("");
                setNewFlagDesc("");
                setNewFlagDefault(false);
              }}
              className="rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs flex flex-wrap items-end gap-3"
            >
              <label className="block font-semibold">
                New flag key
                <input value={newFlagKey} onChange={(e) => setNewFlagKey(e.target.value)} placeholder="snake_case_key" required className="mt-1 rounded-lg border border-slate-300 px-2 py-1.5 font-mono font-normal" />
              </label>
              <label className="block flex-1 font-semibold">
                Description
                <input value={newFlagDesc} onChange={(e) => setNewFlagDesc(e.target.value)} className="mt-1 w-full rounded-lg border border-slate-300 px-2 py-1.5 font-normal" />
              </label>
              <label className="flex items-center gap-1.5 py-2 font-semibold text-slate-700">
                <input type="checkbox" checked={newFlagDefault} onChange={(e) => setNewFlagDefault(e.target.checked)} className="h-3.5 w-3.5 rounded border-slate-300" />
                Default ON for all tenants
              </label>
              <button type="submit" className="rounded-lg bg-brand-navy px-4 py-2 font-semibold text-white">Add Flag</button>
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
                <div className="flex items-center gap-2 text-sm font-bold text-brand-navy">
                  <ShieldCheck className="h-4 w-4 text-teal-700" /> Sign Compiled .tcp Build
                </div>
                <label className="block font-semibold">
                  Version
                  <input required value={tcpVersion} onChange={(e) => setTcpVersion(e.target.value)} placeholder="13.18.2" className="mt-1 w-full rounded-lg border border-slate-300 px-2 py-1.5 font-mono font-normal" />
                </label>
                <label className="block font-semibold">
                  Release notes
                  <textarea rows={2} value={tcpNotes} onChange={(e) => setTcpNotes(e.target.value)} className="mt-1 w-full rounded-lg border border-slate-300 px-2 py-1.5 font-normal" />
                </label>
                <input type="file" accept=".tcp" onChange={(e) => setTcpFile(e.target.files?.[0] || null)} className="block w-full text-xs" />
                <button type="submit" className="rounded-lg bg-brand-navy px-4 py-2 font-semibold text-white">Upload &amp; Ed25519 Sign</button>
              </form>
              <div className="rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs space-y-3 lg:col-span-2">
                <div className="flex items-center gap-2 text-sm font-bold text-brand-navy">
                  <RefreshCw className="h-4 w-4 text-teal-700" /> Canary OTA Rollout
                </div>
                <div className="flex gap-2 font-mono text-xs">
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
                        <th className="pb-2 pr-3">Rollout %</th>
                        <th className="pb-2">Actions</th>
                      </tr>
                    </thead>
                    <tbody className="font-mono text-xs">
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
                          <td className="py-1.5 pr-3">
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
                          <td className="py-1.5">
                            {b.channel !== "REVOKED" && (
                              <button
                                type="button"
                                onClick={() => void superCall(`/v1/super-admin/tcp-builds/${b.id}/rollout`, "POST", { channel: "REVOKED", rollout_percent: 0 }, `Revoked .tcp build ${b.version}.`)}
                                className="rounded border border-rose-200 bg-rose-50 px-2 py-0.5 font-sans text-[12px] font-semibold text-rose-700 hover:bg-rose-100"
                              >
                                Revoke
                              </button>
                            )}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                )}
              </div>
            </div>
            <div className="rounded-2xl border border-slate-200 bg-white p-5 text-xs shadow-xs space-y-3">
              <div className="text-sm font-bold text-brand-navy">Tenant OTA Channels</div>
              <div className="grid gap-2 sm:grid-cols-2 lg:grid-cols-3">
                {tenants.filter((t) => !t.is_platform_hq).map((t) => (
                  <div key={t.id} className="flex items-center justify-between gap-2 rounded-xl bg-slate-50 px-3 py-2">
                    <span className="truncate font-medium">{t.legal_name}</span>
                    <select value={t.ota_channel || "STABLE"} onChange={(e) => void superCall(`/v1/super-admin/tenants/${t.id}/ota-channel`, "POST", { channel: e.target.value }, `${t.legal_name} OTA channel: ${e.target.value}.`)} className="rounded border border-slate-300 px-1 py-0.5 font-mono text-xs">
                      {["STABLE", "BETA", "LOCKED"].map((c) => (
                        <option key={c} value={c}>{c}</option>
                      ))}
                    </select>
                  </div>
                ))}
              </div>
              <p className="text-xs text-slate-500">
                AGENT_LAN polls <span className="font-mono">GET /v1/agent/tdl/latest</span>, downloads the artifact and verifies the Ed25519 signature over <span className="font-mono">orderbeat-tcp:v1:&lt;version&gt;:&lt;sha256&gt;</span> before loading it into Tally.
              </p>
            </div>
          </div>
        )}

        {tab === "integrations" && (
          <form
            onSubmit={async (e) => {
              e.preventDefault();
              await superCall(
                "/v1/super-admin/integrations",
                "PUT",
                integrations,
                "Saved & hot-swapped AI, SMS & WhatsApp provider settings."
              );
            }}
            className="space-y-6 text-xs"
          >
            <div className="flex flex-wrap items-center justify-between gap-2 rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
              <div>
                <div className="text-sm font-bold text-brand-navy">
                  Platform service providers (AI, SMS codes & WhatsApp)
                </div>
                <p className="mt-0.5 text-xs text-slate-500">
                  Switch providers or rotate API keys without redeploying. Saved secrets are masked on reload (<span className="font-mono">••••</span>).
                </p>
              </div>
              <button
                type="submit"
                className="rounded-lg bg-teal-700 px-4 py-2 font-semibold text-white hover:bg-teal-800"
              >
                Save &amp; Apply Providers
              </button>
            </div>

            <div className="grid gap-6 lg:grid-cols-3">
              {/* 1. AI Co-Pilot */}
              <div className="space-y-3 rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
                <div className="text-sm font-bold text-brand-navy">1. AI provider</div>
                <label className="block font-semibold">
                  Active AI Provider
                  <select
                    value={integrations.ai_provider}
                    onChange={(e) => setIntegrations({ ...integrations, ai_provider: e.target.value })}
                    className="mt-1 w-full rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 font-mono font-normal"
                  >
                    <option value="auto">auto (first configured key)</option>
                    <option value="gemini">gemini (Google Gemini)</option>
                    <option value="openai">openai (OpenAI / Compatible)</option>
                    <option value="anthropic">anthropic (Claude)</option>
                    <option value="fallback">fallback (Deterministic Offline)</option>
                  </select>
                </label>
                <label className="block font-semibold">
                  Gemini API Key &amp; Model
                  <input
                    type="password"
                    value={integrations.gemini_api_key}
                    onChange={(e) => setIntegrations({ ...integrations, gemini_api_key: e.target.value })}
                    placeholder="AIza..."
                    className="mt-1 w-full rounded-lg border border-slate-300 px-2.5 py-1.5 font-mono font-normal"
                  />
                  <input
                    value={integrations.gemini_model}
                    onChange={(e) => setIntegrations({ ...integrations, gemini_model: e.target.value })}
                    placeholder="gemini-2.0-flash"
                    className="mt-1.5 w-full rounded-lg border border-slate-300 px-2.5 py-1.5 font-mono font-normal"
                  />
                </label>
                <label className="block font-semibold">
                  OpenAI API Key, Base URL &amp; Model
                  <input
                    type="password"
                    value={integrations.openai_api_key}
                    onChange={(e) => setIntegrations({ ...integrations, openai_api_key: e.target.value })}
                    placeholder="sk-..."
                    className="mt-1 w-full rounded-lg border border-slate-300 px-2.5 py-1.5 font-mono font-normal"
                  />
                  <input
                    value={integrations.openai_base_url}
                    onChange={(e) => setIntegrations({ ...integrations, openai_base_url: e.target.value })}
                    placeholder="https://api.openai.com/v1"
                    className="mt-1.5 w-full rounded-lg border border-slate-300 px-2.5 py-1.5 font-mono font-normal"
                  />
                  <input
                    value={integrations.openai_model}
                    onChange={(e) => setIntegrations({ ...integrations, openai_model: e.target.value })}
                    placeholder="gpt-4o-mini"
                    className="mt-1.5 w-full rounded-lg border border-slate-300 px-2.5 py-1.5 font-mono font-normal"
                  />
                </label>
                <label className="block font-semibold">
                  Anthropic API Key &amp; Model
                  <input
                    type="password"
                    value={integrations.anthropic_api_key}
                    onChange={(e) => setIntegrations({ ...integrations, anthropic_api_key: e.target.value })}
                    placeholder="sk-ant-..."
                    className="mt-1 w-full rounded-lg border border-slate-300 px-2.5 py-1.5 font-mono font-normal"
                  />
                  <input
                    value={integrations.anthropic_model}
                    onChange={(e) => setIntegrations({ ...integrations, anthropic_model: e.target.value })}
                    placeholder="claude-3-5-sonnet-latest"
                    className="mt-1.5 w-full rounded-lg border border-slate-300 px-2.5 py-1.5 font-mono font-normal"
                  />
                </label>
              </div>

              {/* 2. SMS OTP */}
              <div className="space-y-3 rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
                <div className="text-sm font-bold text-brand-navy">2. SMS OTP Provider</div>
                <label className="block font-semibold">
                  Active SMS Gateway
                  <select
                    value={integrations.sms_provider}
                    onChange={(e) => setIntegrations({ ...integrations, sms_provider: e.target.value })}
                    className="mt-1 w-full rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 font-mono font-normal"
                  >
                    <option value="dev_console">dev_console (local dev only — no SMS sent)</option>
                    <option value="webhook">webhook (Custom HTTP Adapter)</option>
                    <option value="msg91">msg91 (MSG91 Gateway)</option>
                    <option value="fast2sms">fast2sms (Fast2SMS India)</option>
                    <option value="twilio">twilio (Twilio SMS — SID:Token)</option>
                  </select>
                </label>
                <label className="block font-semibold">
                  SMS Webhook / Gateway URL
                  <input
                    value={integrations.sms_webhook_url}
                    onChange={(e) => setIntegrations({ ...integrations, sms_webhook_url: e.target.value })}
                    placeholder="https://sms-adapter.yourdomain.com/otp"
                    className="mt-1 w-full rounded-lg border border-slate-300 px-2.5 py-1.5 font-mono font-normal"
                  />
                </label>
                <label className="block font-semibold">
                  Sender ID / DLT Header
                  <input
                    value={integrations.sms_sender_id}
                    onChange={(e) => setIntegrations({ ...integrations, sms_sender_id: e.target.value })}
                    placeholder="ORDBET"
                    className="mt-1 w-full rounded-lg border border-slate-300 px-2.5 py-1.5 font-mono font-normal"
                  />
                </label>
                <label className="block font-semibold">
                  Gateway API Key / Auth Token
                  <input
                    type="password"
                    value={integrations.sms_api_key}
                    onChange={(e) => setIntegrations({ ...integrations, sms_api_key: e.target.value })}
                    placeholder="API Key"
                    className="mt-1 w-full rounded-lg border border-slate-300 px-2.5 py-1.5 font-mono font-normal"
                  />
                </label>
              </div>

              {/* 3. WhatsApp */}
              <div className="space-y-3 rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
                <div className="text-sm font-bold text-brand-navy">3. WhatsApp Business Provider</div>
                <label className="block font-semibold">
                  Active WhatsApp Provider
                  <select
                    value={integrations.wa_provider}
                    onChange={(e) => setIntegrations({ ...integrations, wa_provider: e.target.value })}
                    className="mt-1 w-full rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 font-mono font-normal"
                  >
                    <option value="disabled">disabled (Credit Tracking Only)</option>
                    <option value="meta_cloud">meta_cloud (Meta Cloud API)</option>
                    <option value="gupshup">gupshup (Gupshup BSP)</option>
                    <option value="interakt">interakt (Interakt BSP)</option>
                    <option value="webhook">webhook (Custom WA Adapter)</option>
                  </select>
                </label>
                <label className="block font-semibold">
                  Phone Number ID / WABA Sender
                  <input
                    value={integrations.wa_phone_number_id}
                    onChange={(e) => setIntegrations({ ...integrations, wa_phone_number_id: e.target.value })}
                    placeholder="102938475610293"
                    className="mt-1 w-full rounded-lg border border-slate-300 px-2.5 py-1.5 font-mono font-normal"
                  />
                </label>
                <label className="block font-semibold">
                  API Endpoint / Webhook URL
                  <input
                    value={integrations.wa_endpoint_url}
                    onChange={(e) => setIntegrations({ ...integrations, wa_endpoint_url: e.target.value })}
                    placeholder="https://graph.facebook.com/v20.0/..."
                    className="mt-1 w-full rounded-lg border border-slate-300 px-2.5 py-1.5 font-mono font-normal"
                  />
                </label>
                <label className="block font-semibold">
                  Permanent Access Token / API Key
                  <input
                    type="password"
                    value={integrations.wa_access_token}
                    onChange={(e) => setIntegrations({ ...integrations, wa_access_token: e.target.value })}
                    placeholder="EAAG..."
                    className="mt-1 w-full rounded-lg border border-slate-300 px-2.5 py-1.5 font-mono font-normal"
                  />
                </label>
              </div>

              {/* 4. Email OTP Provider */}
              <div className="space-y-3 rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
                <div className="text-sm font-bold text-brand-navy">4. Email OTP Provider (Low-Cost Login)</div>
                <label className="block font-semibold">
                  Active Email Provider
                  <select
                    value={integrations.email_provider}
                    onChange={(e) => setIntegrations({ ...integrations, email_provider: e.target.value })}
                    className="mt-1 w-full rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 font-mono font-normal"
                  >
                    <option value="disabled">disabled</option>
                    <option value="resend">resend (Resend API — 3k/mo free)</option>
                    <option value="smtp">smtp (AWS SES / Gmail / Zoho SMTP)</option>
                  </select>
                </label>
                <label className="block font-semibold">
                  From Email Address
                  <input
                    value={integrations.email_from}
                    onChange={(e) => setIntegrations({ ...integrations, email_from: e.target.value })}
                    placeholder="noreply@orderbeat.in"
                    className="mt-1 w-full rounded-lg border border-slate-300 px-2.5 py-1.5 font-mono font-normal"
                  />
                </label>
                <div className="grid grid-cols-2 gap-2">
                  <label className="block font-semibold">
                    SMTP Host (if SMTP)
                    <input
                      value={integrations.email_smtp_host}
                      onChange={(e) => setIntegrations({ ...integrations, email_smtp_host: e.target.value })}
                      placeholder="email-smtp.ap-southeast-2.amazonaws.com"
                      className="mt-1 w-full rounded-lg border border-slate-300 px-2.5 py-1.5 font-mono font-normal"
                    />
                  </label>
                  <label className="block font-semibold">
                    SMTP Port
                    <input
                      value={integrations.email_smtp_port}
                      onChange={(e) => setIntegrations({ ...integrations, email_smtp_port: e.target.value })}
                      placeholder="587"
                      className="mt-1 w-full rounded-lg border border-slate-300 px-2.5 py-1.5 font-mono font-normal"
                    />
                  </label>
                </div>
                <label className="block font-semibold">
                  API Key / SMTP Password (or user:pass)
                  <input
                    type="password"
                    value={integrations.email_api_key}
                    onChange={(e) => setIntegrations({ ...integrations, email_api_key: e.target.value })}
                    placeholder="re_... or smtp_user:smtp_pass"
                    className="mt-1 w-full rounded-lg border border-slate-300 px-2.5 py-1.5 font-mono font-normal"
                  />
                </label>
              </div>
            </div>
          </form>
        )}

        {tab === "support" && (
          <div className="space-y-6 text-xs">
            <form
              onSubmit={async (e) => {
                e.preventDefault();
                if (!session || !supTargetCo) {
                  showToast("Select a tenant first.");
                  return;
                }
                try {
                  await apiFetch(
                    "/v1/support/requests",
                    {
                      method: "POST",
                      body: JSON.stringify({
                        company_id: supTargetCo,
                        reason: supReason,
                        duration_hours: supHours,
                        access_scope: supScope,
                      }),
                    },
                    session.access_token
                  );
                  setSupReason("");
                  showToast("Support access request sent to Tenant Admin for approval.");
                  void loadRoleData();
                } catch (err) {
                  showToast(err instanceof Error ? err.message : "Failed to submit request");
                }
              }}
              className="space-y-3 rounded-2xl border border-slate-200 bg-white p-5 shadow-xs"
            >
              <div className="flex items-center gap-2 text-sm font-bold text-brand-navy">
                <ShieldCheck className="h-4 w-4 text-teal-700" /> Request Consent-Gated Tenant Access
              </div>
              <div className="grid gap-3 sm:grid-cols-4">
                <label className="block font-semibold">
                  Tenant Organization
                  <select
                    value={supTargetCo}
                    onChange={(e) => setSupTargetCo(e.target.value)}
                    required
                    className="mt-1 w-full rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 font-normal"
                  >
                    <option value="">Select tenant…</option>
                    {tenants.filter((t) => !t.is_platform_hq).map((t) => (
                      <option key={t.id} value={t.id}>
                        {t.legal_name} ({t.workspace_code})
                      </option>
                    ))}
                  </select>
                </label>
                <label className="block font-semibold sm:col-span-2">
                  Support Ticket / Reason
                  <input
                    value={supReason}
                    onChange={(e) => setSupReason(e.target.value)}
                    placeholder="e.g. Checking why a sales order failed to reach Tally"
                    required
                    className="mt-1 w-full rounded-lg border border-slate-300 px-2.5 py-1.5 font-normal"
                  />
                </label>
                <label className="block font-semibold">
                  Scope &amp; Duration
                  <div className="mt-1 flex gap-1.5">
                    <select
                      value={supScope}
                      onChange={(e) => setSupScope(e.target.value as "VIEW_AND_SYNC" | "FULL_ADMIN")}
                      className="flex-1 rounded-lg border border-slate-300 bg-white px-2 py-1.5 font-normal"
                    >
                      <option value="VIEW_AND_SYNC">View &amp; Sync</option>
                      <option value="FULL_ADMIN">Full Admin</option>
                    </select>
                    <select
                      value={supHours}
                      onChange={(e) => setSupHours(Number(e.target.value))}
                      className="w-20 rounded-lg border border-slate-300 bg-white px-2 py-1.5 font-mono font-normal"
                    >
                      <option value={2}>2h</option>
                      <option value={4}>4h</option>
                      <option value={8}>8h</option>
                    </select>
                  </div>
                </label>
              </div>
              <button
                type="submit"
                className="rounded-lg bg-brand-navy px-4 py-2 font-semibold text-white hover:bg-teal-700"
              >
                Send Access Request to Tenant Admin
              </button>
            </form>

            <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
              <div className="mb-3 text-sm font-bold text-brand-navy">
                Support Access Requests ({supportReqs.length})
              </div>
              {supportReqs.length === 0 ? (
                <p className="text-slate-500">No support access requests yet.</p>
              ) : (
                <table className="w-full text-left">
                  <thead>
                    <tr className="border-b border-slate-200 text-slate-500">
                      <th className="pb-2 pr-3">Tenant</th>
                      <th className="pb-2 pr-3">Requested By</th>
                      <th className="pb-2 pr-3">Reason</th>
                      <th className="pb-2 pr-3">Scope / Expiry</th>
                      <th className="pb-2 pr-3">Status</th>
                      <th className="pb-2 text-right">Action</th>
                    </tr>
                  </thead>
                  <tbody>
                    {supportReqs.map((sr: any) => (
                      <tr key={sr.id} className="border-b border-slate-100">
                        <td className="py-2 pr-3 font-medium">
                          {sr.legal_name} <span className="font-mono text-[12px] text-slate-500">({sr.workspace_code})</span>
                        </td>
                        <td className="py-2 pr-3">{sr.support_user_name}</td>
                        <td className="py-2 pr-3 text-slate-600">{sr.reason}</td>
                        <td className="py-2 pr-3 font-mono text-xs">
                          {sr.access_scope} · {sr.duration_hours}h
                          {sr.expires_at && <div className="text-[12px] text-slate-500">Until {sr.expires_at.slice(0, 16)}</div>}
                        </td>
                        <td className="py-2 pr-3">
                          <span className={`rounded px-2 py-0.5 font-mono text-[12px] font-bold ${
                            sr.status === "APPROVED" ? "bg-emerald-100 text-emerald-800" : sr.status === "PENDING" ? "bg-amber-100 text-amber-800" : "bg-slate-100 text-slate-600"
                          }`}>
                            {sr.status}
                          </span>
                        </td>
                        <td className="py-2 text-right">
                          {sr.status === "APPROVED" && (
                            <button
                              type="button"
                              onClick={async () => {
                                if (!session) return;
                                try {
                                  const scoped = await apiFetch<any>(`/v1/support/requests/${sr.id}/enter`, { method: "POST" }, session.access_token);
                                  const curRaw = localStorage.getItem("orderbeat_web_session_v2");
                                  if (curRaw) localStorage.setItem("orderbeat_platform_return_session", curRaw);
                                  localStorage.setItem("orderbeat_web_session_v2", JSON.stringify(scoped));
                                  window.location.href = "/ops";
                                } catch (err) {
                                  showToast(err instanceof Error ? err.message : "Failed to enter tenant portal");
                                }
                              }}
                              className="rounded-lg bg-teal-700 px-3 py-1 text-xs font-semibold text-white hover:bg-teal-800"
                            >
                              Open Tenant Portal
                            </button>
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

        {tab === "leads" && (isSuper || isPlatformAdmin || isSupport || isSales) && (
          <div className="space-y-6">
            {/* Add Outbound Lead Card */}
            <form
              onSubmit={async (e) => {
                e.preventDefault();
                if (!session || !newLeadName.trim() || !newLeadCompany.trim() || !newLeadPhone.trim()) return;
                try {
                  await apiFetch(
                    "/v1/super-admin/demo-requests",
                    {
                      method: "POST",
                      body: JSON.stringify({
                        name: newLeadName.trim(),
                        company_name: newLeadCompany.trim(),
                        phone: newLeadPhone.trim(),
                        tally_setup: newLeadSetup,
                        next_follow_up: newLeadFollowUp.trim(),
                        notes: newLeadNotes.trim(),
                        source: "OUTBOUND",
                      }),
                    },
                    session.access_token
                  );
                  setNewLeadName("");
                  setNewLeadCompany("");
                  setNewLeadPhone("");
                  setNewLeadFollowUp("");
                  setNewLeadNotes("");
                  showToast("Outbound lead added to pipeline");
                  void loadRoleData();
                } catch (err) {
                  showToast(err instanceof Error ? err.message : "Failed to add lead");
                }
              }}
              className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs"
            >
              <h2 className="text-sm font-bold text-brand-navy">Add Outbound / Referral Lead</h2>
              <p className="mt-0.5 text-xs text-slate-500">
                Log distributors you are prospecting directly alongside inbound website demo requests.
              </p>
              <div className="mt-3 grid gap-3 sm:grid-cols-3">
                <input
                  value={newLeadName}
                  onChange={(e) => setNewLeadName(e.target.value)}
                  placeholder="Contact Name *"
                  required
                  className="rounded-lg border border-slate-300 px-3 py-2 text-xs"
                />
                <input
                  value={newLeadCompany}
                  onChange={(e) => setNewLeadCompany(e.target.value)}
                  placeholder="Distributor / Company *"
                  required
                  className="rounded-lg border border-slate-300 px-3 py-2 text-xs"
                />
                <input
                  value={newLeadPhone}
                  onChange={(e) => setNewLeadPhone(e.target.value)}
                  placeholder="Phone / WhatsApp *"
                  required
                  className="rounded-lg border border-slate-300 px-3 py-2 text-xs"
                />
                <select
                  value={newLeadSetup}
                  onChange={(e) => setNewLeadSetup(e.target.value)}
                  className="rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs"
                >
                  <option>Single Tally Company</option>
                  <option>Multi-Branch / Sister Companies</option>
                  <option>TallyPrime on Cloud / RDP Server</option>
                </select>
                <input
                  type="date"
                  value={newLeadFollowUp}
                  onChange={(e) => setNewLeadFollowUp(e.target.value)}
                  title="Next Follow-Up Date"
                  className="rounded-lg border border-slate-300 px-3 py-2 text-xs"
                />
                <input
                  value={newLeadNotes}
                  onChange={(e) => setNewLeadNotes(e.target.value)}
                  placeholder="Notes (team size, city, etc.)"
                  className="rounded-lg border border-slate-300 px-3 py-2 text-xs"
                />
              </div>
              <div className="mt-3 flex justify-end">
                <button
                  type="submit"
                  className="rounded-xl bg-brand-navy px-4 py-2 text-xs font-semibold text-white hover:bg-slate-800"
                >
                  + Add Lead to Pipeline
                </button>
              </div>
            </form>

            {/* Pipeline Table + Stage Filter */}
            <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
              <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
                <div>
                  <h2 className="text-sm font-bold text-brand-navy">Sales Pipeline &amp; Demo Leads</h2>
                  <p className="text-xs text-slate-500">
                    Track stages from initial inquiry to Pilot Trial &amp; Won, with full activity history.
                  </p>
                </div>
                <span className="rounded-full bg-slate-100 px-3 py-1 text-xs font-semibold text-slate-700">
                  {demoLeads.length} total lead{demoLeads.length === 1 ? "" : "s"}
                </span>
              </div>

              <div className="mb-4 flex flex-wrap gap-1.5">
                {(["ALL", ...LEAD_STAGES] as const).map((st) => {
                  const count =
                    st === "ALL" ? demoLeads.length : demoLeads.filter((l) => l.status === st).length;
                  return (
                    <button
                      key={st}
                      type="button"
                      onClick={() => {
                        setLeadFilter(st);
                        setActiveLeadId("");
                        setLeadTimeline([]);
                        setPendingStageMove(null);
                      }}
                      className={`rounded-full px-3 py-1 text-xs font-semibold transition ${
                        leadFilter === st
                          ? "bg-brand-navy text-white"
                          : "bg-slate-100 text-slate-700 hover:bg-slate-200"
                      }`}
                    >
                      {st.replace("_", " ")} ({count})
                    </button>
                  );
                })}
              </div>

              {pendingStageMove && (
                <form
                  onSubmit={async (e) => {
                    e.preventDefault();
                    if (!session) return;
                    try {
                      await apiFetch(
                        `/v1/super-admin/demo-requests/${pendingStageMove.leadId}`,
                        {
                          method: "PATCH",
                          body: JSON.stringify({
                            status: pendingStageMove.toStage,
                            note: pendingStageMove.note.trim(),
                            next_follow_up: pendingStageMove.nextFollowUp.trim(),
                          }),
                        },
                        session.access_token
                      );
                      setDemoLeads((prev) =>
                        prev.map((x) =>
                          x.id === pendingStageMove.leadId
                            ? {
                                ...x,
                                status: pendingStageMove.toStage,
                                next_follow_up: pendingStageMove.nextFollowUp.trim() || x.next_follow_up,
                              }
                            : x
                        )
                      );
                      if (activeLeadId === pendingStageMove.leadId) {
                        const tl = await apiFetch<{ items: any[] }>(
                          `/v1/super-admin/demo-requests/${pendingStageMove.leadId}/timeline`,
                          {},
                          session.access_token
                        );
                        setLeadTimeline(tl.items || []);
                      }
                      showToast(`Moved ${pendingStageMove.companyName} to ${pendingStageMove.toStage}`);
                      setPendingStageMove(null);
                    } catch (err) {
                      showToast(err instanceof Error ? err.message : "Failed to update stage");
                    }
                  }}
                  className="mb-4 rounded-xl border border-amber-300 bg-amber-50/70 p-4"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="text-xs font-bold text-brand-navy">
                      Move {pendingStageMove.companyName}:{" "}
                      <span className="font-mono text-slate-600">{pendingStageMove.fromStage}</span> →{" "}
                      <span className="font-mono text-teal-700">{pendingStageMove.toStage}</span>
                    </div>
                    <button
                      type="button"
                      onClick={() => setPendingStageMove(null)}
                      className="text-xs font-semibold text-slate-500 hover:text-slate-800"
                    >
                      Cancel
                    </button>
                  </div>
                  <div className="mt-2.5 flex flex-wrap gap-2">
                    <input
                      value={pendingStageMove.note}
                      onChange={(e) =>
                        setPendingStageMove((prev) => (prev ? { ...prev, note: e.target.value } : prev))
                      }
                      placeholder="Reason / update note (e.g., Demo completed, pilot starts Monday, lost on price) *"
                      required
                      className="min-w-[260px] flex-1 rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs"
                    />
                    <input
                      type="date"
                      value={pendingStageMove.nextFollowUp}
                      onChange={(e) =>
                        setPendingStageMove((prev) => (prev ? { ...prev, nextFollowUp: e.target.value } : prev))
                      }
                      title="Next follow-up date (optional)"
                      className="rounded-lg border border-slate-300 bg-white px-2.5 py-2 text-xs"
                    />
                    <button
                      type="submit"
                      className="rounded-lg bg-brand-navy px-4 py-2 text-xs font-semibold text-white hover:bg-slate-800"
                    >
                      Confirm Stage Move
                    </button>
                  </div>
                </form>
              )}

              {demoLeads.filter((l) => leadFilter === "ALL" || l.status === leadFilter).length === 0 ? (
                <div className="rounded-xl border border-dashed border-slate-200 bg-slate-50 p-6 text-center text-xs text-slate-500">
                  No leads in this stage.
                </div>
              ) : (
                <div className="overflow-x-auto">
                  <table className="w-full text-left text-xs">
                    <thead>
                      <tr className="border-b border-slate-200 text-xs uppercase text-slate-500">
                        <th className="py-2 pr-3">Contact</th>
                        <th className="py-2 pr-3">Company &amp; Source</th>
                        <th className="py-2 pr-3">Owner &amp; Follow-up</th>
                        <th className="py-2 pr-3">Stage</th>
                        <th className="py-2 text-right">Actions</th>
                      </tr>
                    </thead>
                    <tbody>
                      {demoLeads
                        .filter((l) => leadFilter === "ALL" || l.status === leadFilter)
                        .map((lead) => (
                          <tr key={lead.id} className="border-b border-slate-100">
                            <td className="py-2.5 pr-3">
                              <div className="font-semibold text-brand-navy">{lead.name}</div>
                              <div className="font-mono text-xs text-slate-500">{lead.phone}</div>
                            </td>
                            <td className="py-2.5 pr-3">
                              <div className="font-medium text-slate-800">{lead.company_name}</div>
                              <div className="text-xs text-slate-500">
                                {lead.source || "WEBSITE"} · {lead.tally_setup}
                              </div>
                            </td>
                            <td className="py-2.5 pr-3 text-xs text-slate-600">
                              <div>{lead.assigned_to || "Unassigned"}</div>
                              {lead.next_follow_up && (
                                <div className="font-mono text-slate-500">Follow-up: {lead.next_follow_up}</div>
                              )}
                            </td>
                            <td className="py-2.5 pr-3">
                              <select
                                value={
                                  pendingStageMove?.leadId === lead.id
                                    ? pendingStageMove?.toStage
                                    : lead.status
                                }
                                onChange={(e) => {
                                  const nextStatus = e.target.value;
                                  if (nextStatus === lead.status) {
                                    setPendingStageMove(null);
                                    return;
                                  }
                                  setPendingStageMove({
                                    leadId: lead.id,
                                    companyName: lead.company_name,
                                    fromStage: lead.status,
                                    toStage: nextStatus,
                                    note: "",
                                    nextFollowUp: lead.next_follow_up || "",
                                  });
                                }}
                                className="rounded-lg border border-slate-300 bg-white px-2 py-1 text-xs font-semibold text-slate-800"
                              >
                                {LEAD_STAGES.map((st) => (
                                  <option key={st} value={st}>
                                    {st}
                                  </option>
                                ))}
                              </select>
                            </td>
                            <td className="py-2.5 text-right">
                              <button
                                type="button"
                                onClick={async () => {
                                  if (!session) return;
                                  setActiveLeadId(lead.id);
                                  try {
                                    const tl = await apiFetch<{ items: any[] }>(
                                      `/v1/super-admin/demo-requests/${lead.id}/timeline`,
                                      {},
                                      session.access_token
                                    );
                                    setLeadTimeline(tl.items || []);
                                  } catch {
                                    setLeadTimeline([]);
                                  }
                                }}
                                className={`rounded-lg px-2.5 py-1 text-xs font-semibold ${
                                  activeLeadId === lead.id
                                    ? "bg-brand-navy text-white"
                                    : "border border-slate-300 text-slate-700 hover:bg-slate-50"
                                }`}
                              >
                                Timeline
                              </button>
                            </td>
                          </tr>
                        ))}
                    </tbody>
                  </table>
                </div>
              )}
            </div>

            {/* Lead Activity Timeline Panel */}
            {activeLeadId && (
              <div className="rounded-2xl border border-teal-200 bg-white p-5 shadow-xs">
                <div className="mb-3 flex items-center justify-between">
                  <div>
                    <h3 className="text-sm font-bold text-brand-navy">
                      Lead Activity Timeline —{" "}
                      {demoLeads.find((l) => l.id === activeLeadId)?.company_name || "Lead"}
                    </h3>
                    <p className="text-xs text-slate-500">
                      Stage transitions, calls, WhatsApp follow-ups, and notes.
                    </p>
                  </div>
                  <button
                    type="button"
                    onClick={() => setActiveLeadId("")}
                    className="rounded-lg border border-slate-200 px-2.5 py-1 text-xs text-slate-600 hover:bg-slate-50"
                  >
                    Close
                  </button>
                </div>

                <form
                  onSubmit={async (e) => {
                    e.preventDefault();
                    if (!session || !timelineNote.trim()) return;
                    try {
                      await apiFetch(
                        `/v1/super-admin/demo-requests/${activeLeadId}/timeline`,
                        {
                          method: "POST",
                          body: JSON.stringify({ activity_type: timelineType, note: timelineNote.trim() }),
                        },
                        session.access_token
                      );
                      setTimelineNote("");
                      const tl = await apiFetch<{ items: any[] }>(
                        `/v1/super-admin/demo-requests/${activeLeadId}/timeline`,
                        {},
                        session.access_token
                      );
                      setLeadTimeline(tl.items || []);
                      showToast("Activity logged to timeline");
                    } catch (err) {
                      showToast(err instanceof Error ? err.message : "Failed to add timeline note");
                    }
                  }}
                  className="mb-4 flex flex-wrap gap-2"
                >
                  <select
                    value={timelineType}
                    onChange={(e) => setTimelineType(e.target.value)}
                    className="rounded-lg border border-slate-300 bg-white px-2.5 py-2 text-xs"
                  >
                    <option value="CALL">Call</option>
                    <option value="WHATSAPP">WhatsApp</option>
                    <option value="DEMO">Demo</option>
                    <option value="NOTE">Note</option>
                  </select>
                  <input
                    value={timelineNote}
                    onChange={(e) => setTimelineNote(e.target.value)}
                    placeholder="Log call summary, next action, or objection..."
                    className="min-w-[240px] flex-1 rounded-lg border border-slate-300 px-3 py-2 text-xs"
                  />
                  <button
                    type="submit"
                    className="rounded-lg bg-teal-700 px-4 py-2 text-xs font-semibold text-white hover:bg-teal-800"
                  >
                    Log Activity
                  </button>
                </form>

                {leadTimeline.length === 0 ? (
                  <div className="text-xs text-slate-500">No timeline entries yet.</div>
                ) : (
                  <div className="space-y-2.5">
                    {leadTimeline.map((act) => (
                      <div key={act.id} className="rounded-xl border border-slate-200 bg-slate-50 px-3.5 py-2.5 text-xs">
                        <div className="flex flex-wrap items-center justify-between gap-2">
                          <div className="flex items-center gap-2">
                            <span className="rounded bg-brand-navy px-1.5 py-0.5 text-[12px] font-bold text-white">
                              {act.activity_type}
                            </span>
                            <span className="font-semibold text-slate-800">{act.actor_name || "System"}</span>
                            {act.stage_from && act.stage_to && (
                              <span className="font-mono text-xs text-teal-700">
                                {act.stage_from} → {act.stage_to}
                              </span>
                            )}
                          </div>
                          <span className="font-mono text-[12px] text-slate-400">
                            {String(act.created_at).slice(0, 19).replace("T", " ")}
                          </span>
                        </div>
                        {act.note && <div className="mt-1 text-slate-700">{act.note}</div>}
                      </div>
                    ))}
                  </div>
                )}
              </div>
            )}
          </div>
        )}

        {tab === "licenses" && (isSuper || isPlatformAdmin || isSupport || isSales) && (
          <div className="space-y-6">
            <form
              onSubmit={async (e) => {
                e.preventDefault();
                if (!session || !lrCompanyId || !lrReason.trim()) return;
                try {
                  const res = await apiFetch<{ status: string }>(
                    "/v1/platform/license-requests",
                    {
                      method: "POST",
                      body: JSON.stringify({
                        company_id: lrCompanyId,
                        request_type: lrType,
                        days: Number(lrDays),
                        reason: lrReason.trim(),
                      }),
                    },
                    session.access_token
                  );
                  setLrReason("");
                  showToast(
                    res.status === "APPLIED"
                      ? "License extended & applied immediately"
                      : "License extension submitted for Admin / Super-Admin approval"
                  );
                  void loadRoleData();
                } catch (err) {
                  showToast(err instanceof Error ? err.message : "Failed to submit license request");
                }
              }}
              className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs"
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div>
                  <h2 className="text-sm font-bold text-brand-navy">
                    {isSuper || isPlatformAdmin
                      ? "Extend / Renew Tenant License (Applies Immediately)"
                      : "Request Tenant License Extension / Renewal"}
                  </h2>
                  <p className="text-xs text-slate-500">
                    {isSuper || isPlatformAdmin
                      ? "Super Admin & Platform Admin updates apply immediately without approval."
                      : "Sales & Support extension requests enter the approval queue for Platform Admin / Super Admin."}
                  </p>
                </div>
                <span
                  className={`rounded-full px-3 py-1 text-xs font-bold ${
                    isSuper || isPlatformAdmin
                      ? "bg-emerald-100 text-emerald-800"
                      : "bg-amber-100 text-amber-800"
                  }`}
                >
                  {isSuper || isPlatformAdmin ? "Direct Apply" : "Requires Approval"}
                </span>
              </div>

              <div className="mt-4 grid gap-3 sm:grid-cols-4">
                <select
                  value={lrCompanyId}
                  onChange={(e) => setLrCompanyId(e.target.value)}
                  required
                  className="rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs"
                >
                  <option value="">Select Tenant...</option>
                  {tenants.map((t) => (
                    <option key={t.id} value={t.id}>
                      {t.legal_name} ({t.workspace_code})
                    </option>
                  ))}
                </select>
                <select
                  value={lrType}
                  onChange={(e) => setLrType(e.target.value)}
                  className="rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs"
                >
                  <option value="RENEWAL">License Renewal</option>
                  <option value="TRIAL_EXTENSION">Trial Extension</option>
                </select>
                <input
                  type="number"
                  min={1}
                  max={1095}
                  value={lrDays}
                  onChange={(e) => setLrDays(Number(e.target.value))}
                  placeholder="Days"
                  required
                  className="rounded-lg border border-slate-300 px-3 py-2 text-xs"
                />
                <input
                  value={lrReason}
                  onChange={(e) => setLrReason(e.target.value)}
                  placeholder="Reason / NEFT or deal reference *"
                  required
                  className="rounded-lg border border-slate-300 px-3 py-2 text-xs"
                />
              </div>
              <div className="mt-3 flex justify-end">
                <button
                  type="submit"
                  className="rounded-xl bg-brand-navy px-4 py-2 text-xs font-semibold text-white hover:bg-slate-800"
                >
                  {isSuper || isPlatformAdmin ? "Apply Extension Now" : "Submit for Approval"}
                </button>
              </div>
            </form>

            <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
              <div className="mb-3 flex items-center justify-between gap-2">
                <h3 className="text-sm font-bold text-brand-navy">
                  License Extension Queue &amp; History
                </h3>
                <button
                  type="button"
                  onClick={() => void loadRoleData()}
                  className="rounded-lg border border-slate-300 px-2.5 py-1 text-xs font-semibold text-slate-700 hover:bg-slate-50"
                >
                  Refresh
                </button>
              </div>
              {licenseReqs.length === 0 ? (
                <div className="rounded-xl border border-dashed border-slate-200 bg-slate-50 p-6 text-center text-xs text-slate-500">
                  No license extension requests yet.
                </div>
              ) : (
                <div className="overflow-x-auto">
                  <table className="w-full text-left text-xs">
                    <thead>
                      <tr className="border-b border-slate-200 text-xs uppercase text-slate-500">
                        <th className="py-2 pr-3">Tenant</th>
                        <th className="py-2 pr-3">Type &amp; Days</th>
                        <th className="py-2 pr-3">Requested By</th>
                        <th className="py-2 pr-3">Reason</th>
                        <th className="py-2 pr-3">Status</th>
                        <th className="py-2 text-right">Actions</th>
                      </tr>
                    </thead>
                    <tbody>
                      {licenseReqs.map((lr) => (
                        <tr key={lr.id} className="border-b border-slate-100">
                          <td className="py-2.5 pr-3">
                            <div className="font-semibold text-brand-navy">{lr.legal_name}</div>
                            <div className="font-mono text-xs text-slate-500">{lr.workspace_code}</div>
                          </td>
                          <td className="py-2.5 pr-3 font-medium text-slate-800">
                            {lr.request_type} · +{lr.days}d
                          </td>
                          <td className="py-2.5 pr-3 text-xs text-slate-600">
                            <div>{lr.requested_by_name}</div>
                            <div className="font-mono text-slate-400">{lr.requested_by_role}</div>
                          </td>
                          <td className="max-w-xs py-2.5 pr-3 text-slate-600">{lr.reason}</td>
                          <td className="py-2.5 pr-3">
                            <span
                              className={`rounded-full px-2 py-0.5 text-[12px] font-bold ${
                                lr.status === "PENDING"
                                  ? "bg-amber-100 text-amber-800"
                                  : lr.status === "APPROVED" || lr.status === "APPLIED"
                                    ? "bg-emerald-100 text-emerald-800"
                                    : "bg-rose-100 text-rose-800"
                              }`}
                            >
                              {lr.status}
                            </span>
                            {lr.decided_by_name && (
                              <div className="mt-0.5 text-[12px] text-slate-400">by {lr.decided_by_name}</div>
                            )}
                          </td>
                          <td className="py-2.5 text-right">
                            {lr.status === "PENDING" && (isSuper || isPlatformAdmin) ? (
                              <div className="inline-flex gap-1.5">
                                <button
                                  type="button"
                                  onClick={async () => {
                                    if (!session) return;
                                    try {
                                      await apiFetch(
                                        `/v1/platform/license-requests/${lr.id}/decide`,
                                        { method: "POST", body: JSON.stringify({ action: "APPROVE" }) },
                                        session.access_token
                                      );
                                      showToast(`Approved & applied +${lr.days}d for ${lr.legal_name}`);
                                      void loadRoleData();
                                    } catch (err) {
                                      showToast(err instanceof Error ? err.message : "Failed to approve");
                                    }
                                  }}
                                  className="rounded-lg bg-teal-700 px-2.5 py-1 text-xs font-semibold text-white hover:bg-teal-800"
                                >
                                  Approve &amp; Apply
                                </button>
                                <button
                                  type="button"
                                  onClick={async () => {
                                    if (!session) return;
                                    try {
                                      await apiFetch(
                                        `/v1/platform/license-requests/${lr.id}/decide`,
                                        { method: "POST", body: JSON.stringify({ action: "REJECT" }) },
                                        session.access_token
                                      );
                                      showToast(`Rejected request for ${lr.legal_name}`);
                                      void loadRoleData();
                                    } catch (err) {
                                      showToast(err instanceof Error ? err.message : "Failed to reject");
                                    }
                                  }}
                                  className="rounded-lg border border-rose-300 px-2.5 py-1 text-xs font-semibold text-rose-700 hover:bg-rose-50"
                                >
                                  Reject
                                </button>
                              </div>
                            ) : (
                              <span className="text-xs text-slate-400">
                                {lr.applied_expires_at ? `Exp: ${String(lr.applied_expires_at).slice(0, 10)}` : "—"}
                              </span>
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

        {tab === "team" && (isSuper || isPlatformAdmin) && (
          <div className="space-y-6">
            <form
              onSubmit={async (e) => {
                e.preventDefault();
                if (!session || !teamName.trim() || !teamPhone.trim()) return;
                try {
                  await apiFetch(
                    "/v1/platform/team",
                    {
                      method: "POST",
                      body: JSON.stringify({
                        full_name: teamName.trim(),
                        phone_e164: teamPhone.trim(),
                        email: teamEmail.trim() || undefined,
                        role: teamRole,
                      }),
                    },
                    session.access_token
                  );
                  setTeamName("");
                  setTeamPhone("");
                  setTeamEmail("");
                  showToast(`Added ${teamRole} member`);
                  void loadRoleData();
                } catch (err) {
                  showToast(err instanceof Error ? err.message : "Failed to add team member");
                }
              }}
              className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs"
            >
              <h2 className="text-sm font-bold text-brand-navy">Add Platform Team Member (QS-PLATFORM)</h2>
              <p className="mt-0.5 text-xs text-slate-500">
                {isSuper
                  ? "Super Admins can add Platform Admins, Sales, Support, and co-Super Admins."
                  : "Platform Admins can add and manage Sales and Support team members."}
              </p>
              <div className="mt-3 grid gap-3 sm:grid-cols-5">
                <input
                  value={teamName}
                  onChange={(e) => setTeamName(e.target.value)}
                  placeholder="Full Name *"
                  required
                  className="rounded-lg border border-slate-300 px-3 py-2 text-xs"
                />
                <input
                  value={teamPhone}
                  onChange={(e) => setTeamPhone(e.target.value)}
                  placeholder="Phone E.164 (+91-...) *"
                  required
                  className="rounded-lg border border-slate-300 px-3 py-2 text-xs"
                />
                <input
                  type="email"
                  value={teamEmail}
                  onChange={(e) => setTeamEmail(e.target.value)}
                  placeholder="Email (optional)"
                  className="rounded-lg border border-slate-300 px-3 py-2 text-xs"
                />
                <select
                  value={teamRole}
                  onChange={(e) => setTeamRole(e.target.value)}
                  className="rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs"
                >
                  <option value="PLATFORM_SALES">PLATFORM_SALES</option>
                  <option value="PLATFORM_SUPPORT">PLATFORM_SUPPORT</option>
                  {isSuper && <option value="PLATFORM_ADMIN">PLATFORM_ADMIN</option>}
                  {isSuper && <option value="SUPER_ADMIN">SUPER_ADMIN</option>}
                </select>
                <button
                  type="submit"
                  className="rounded-xl bg-brand-navy px-4 py-2 text-xs font-semibold text-white hover:bg-slate-800"
                >
                  + Add Team Member
                </button>
              </div>
            </form>

            <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
              <h3 className="mb-3 text-sm font-bold text-brand-navy">Platform Staff Directory</h3>
              <div className="overflow-x-auto">
                <table className="w-full text-left text-xs">
                  <thead>
                    <tr className="border-b border-slate-200 text-xs uppercase text-slate-500">
                      <th className="py-2 pr-3">Name</th>
                      <th className="py-2 pr-3">Phone</th>
                      <th className="py-2 pr-3">Email</th>
                      <th className="py-2 pr-3">Role</th>
                      <th className="py-2 pr-3">Status</th>
                      <th className="py-2 text-right">Manage</th>
                    </tr>
                  </thead>
                  <tbody>
                    {platformTeam.map((m) => {
                      const canManage =
                        isSuper || (isPlatformAdmin && (m.role === "PLATFORM_SALES" || m.role === "PLATFORM_SUPPORT"));
                      return (
                        <tr key={m.id} className="border-b border-slate-100">
                          <td className="py-2.5 pr-3 font-semibold text-brand-navy">{m.full_name}</td>
                          <td className="py-2.5 pr-3 font-mono text-xs text-slate-600">{m.phone_e164}</td>
                          <td className="py-2.5 pr-3 text-xs text-slate-600">{m.email || "—"}</td>
                          <td className="py-2.5 pr-3">
                            <span className="rounded bg-slate-100 px-2 py-0.5 font-mono text-[12px] font-bold text-slate-700">
                              {m.role}
                            </span>
                          </td>
                          <td className="py-2.5 pr-3">
                            <span
                              className={`rounded-full px-2 py-0.5 text-[12px] font-bold ${
                                m.status === "ACTIVE"
                                  ? "bg-emerald-100 text-emerald-800"
                                  : "bg-rose-100 text-rose-800"
                              }`}
                            >
                              {m.status}
                            </span>
                          </td>
                          <td className="py-2.5 text-right">
                            {canManage && m.id !== session?.user_id ? (
                              <button
                                type="button"
                                onClick={async () => {
                                  if (!session) return;
                                  const nextStatus = m.status === "ACTIVE" ? "SUSPENDED" : "ACTIVE";
                                  try {
                                    await apiFetch(
                                      `/v1/platform/team/${m.id}`,
                                      { method: "PATCH", body: JSON.stringify({ status: nextStatus }) },
                                      session.access_token
                                    );
                                    showToast(`${m.full_name} marked ${nextStatus}`);
                                    void loadRoleData();
                                  } catch (err) {
                                    showToast(err instanceof Error ? err.message : "Failed to update member");
                                  }
                                }}
                                className="rounded-lg border border-slate-300 px-2.5 py-1 text-xs font-semibold text-slate-700 hover:bg-slate-50"
                              >
                                {m.status === "ACTIVE" ? "Suspend" : "Activate"}
                              </button>
                            ) : (
                              <span className="text-xs text-slate-400">
                                {m.id === session?.user_id ? "You" : "Restricted"}
                              </span>
                            )}
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            </div>
          </div>
        )}

      </div>

      {toast && (
        <div className="fixed right-5 bottom-5 z-50 rounded-xl border border-teal-400 bg-brand-navy px-4 py-2.5 text-xs font-semibold text-white shadow-lg">
          {toast}
        </div>
      )}
    </AppShell>
  );
}

export default function AdminConsolePage() {
  return (
    <Suspense fallback={<div className="p-6 text-xs text-slate-500">Loading admin console…</div>}>
      <AdminConsolePageInner />
    </Suspense>
  );
}
