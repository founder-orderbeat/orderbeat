"use client";

import Link from "next/link";
import { ArrowLeft, ArrowRight, Building2, Crown, ShieldCheck, Smartphone, Truck, Users } from "lucide-react";
import { useAuth } from "@/lib/auth-context";

const SUPER_TAB_LINKS = [
  { label: "Tenants & Health", href: "/admin?tab=tenants" },
  { label: "Usage, Cost & Margins", href: "/admin?tab=usage" },
  { label: "Renewals, Trials & NEFT", href: "/admin?tab=renewals" },
  { label: "Feature Flags", href: "/admin?tab=flags_sa" },
  { label: ".tcp Signing & OTA", href: "/admin?tab=tcp" },
  { label: "Integrations", href: "/admin?tab=integrations" },
  { label: "Onboarding & Licenses", href: "/super-admin" },
];

const TENANT_ADMIN_TAB_LINKS = [
  { label: "Companies & FY", href: "/admin?tab=companies" },
  { label: "Tally Mapping", href: "/admin?tab=sync" },
  { label: "Users & AI Caps", href: "/admin?tab=users" },
  { label: "Geofence & Presence", href: "/admin?tab=field_pol" },
  { label: "Analytics", href: "/admin?tab=analytics" },
  { label: "Plan & Packs", href: "/admin?tab=billing" },
];

type SandboxAccount = {
  label: string;
  role: string;
  workspace: string;
  phone: string;
  desc: string;
  icon: typeof Crown;
  links?: { label: string; href: string }[];
};

const SANDBOX_ACCOUNTS: { group: string; items: SandboxAccount[] }[] = [
  {
    group: "Platform Control Plane (SaaS Vendor)",
    items: [
      {
        label: "OrderBeat Platform Owner (Super Admin)",
        role: "SUPER_ADMIN",
        workspace: "QS-PLATFORM",
        phone: "+91-90000-00001",
        desc: "Tenant health, usage & margins, renewals/trials/NEFT approvals, feature flags, .tcp signing & OTA, onboarding & licenses.",
        icon: Crown,
        links: SUPER_TAB_LINKS,
      },
      {
        label: "Neha Verma (Platform Support)",
        role: "PLATFORM_SUPPORT",
        workspace: "QS-PLATFORM",
        phone: "+91-90000-00002",
        desc: "Partial platform view (Tenants & Health only) + consent-gated Tenant Support Access Requests.",
        icon: ShieldCheck,
        links: [
          { label: "Tenants & Health", href: "/admin?tab=tenants" },
          { label: "Support Requests", href: "/admin?tab=support" },
        ],
      },
      {
        label: "Co-Founder (Super Admin 2)",
        role: "SUPER_ADMIN",
        workspace: "QS-PLATFORM",
        phone: "+91-90000-00004",
        desc: "Second Super Admin account with full platform, team, and approval privileges.",
        icon: Crown,
        links: SUPER_TAB_LINKS,
      },
      {
        label: "Vikram Mehta (Platform Admin)",
        role: "PLATFORM_ADMIN",
        workspace: "QS-PLATFORM",
        phone: "+91-90000-00005",
        desc: "Manages Sales & Support teams, applies direct license renewals, and approves Sales/Support extension requests.",
        icon: ShieldCheck,
        links: [
          { label: "Tenants & Health", href: "/admin?tab=tenants" },
          { label: "License Approvals", href: "/admin?tab=licenses" },
          { label: "Platform Team", href: "/admin?tab=team" },
        ],
      },
      {
        label: "Rohan Kapoor (Platform Sales)",
        role: "PLATFORM_SALES",
        workspace: "QS-PLATFORM",
        phone: "+91-90000-00003",
        desc: "Sales pipeline, inbound demo requests, outbound lead creation, stage tracking, and follow-up timeline.",
        icon: Users,
        links: [{ label: "Sales Pipeline & Leads", href: "/admin?tab=leads" }],
      },
    ],
  },
  {
    group: "Tenant 1 — Acme Distribution Pvt Ltd (ACME26)",
    items: [
      {
        label: "Ananya Iyer (Company Admin)",
        role: "ADMIN",
        workspace: "ACME26",
        phone: "+91-98450-44003",
        desc: "Full tenant ERP + Orders/Invoices/Receipts + Print + Sync Center + Admin (companies & FY, Tally mapping, users & AI caps, field policies, analytics, packs).",
        icon: ShieldCheck,
        links: TENANT_ADMIN_TAB_LINKS,
      },
      {
        label: "Vikram Rao (Sales Manager)",
        role: "SALES_MGR",
        workspace: "ACME26",
        phone: "+91-98450-22001",
        desc: "Approve held orders, manage routes/territories, AI Co-Pilot & delegated Tally Sync.",
        icon: Users,
        links: [{ label: "Tally Mapping (Delegated)", href: "/admin?tab=sync" }],
      },
      {
        label: "Ramesh Kumar (Field Sales Rep)",
        role: "FIELD_REP",
        workspace: "ACME26",
        phone: "+91-98450-11204",
        desc: "150m geofenced field order capture, receipts & AI voice/text drafts.",
        icon: Smartphone,
      },
      {
        label: "Suresh Babu (Delivery Exec)",
        role: "DELIVERY_EXEC",
        workspace: "ACME26",
        phone: "+91-98450-33002",
        desc: "Van delivery POD capture, shop-closed photo proof & Van EOD settlement.",
        icon: Truck,
      },
    ],
  },
  {
    group: "Tenant 2 — Acme Sisters Agencies LLP (SISTERS26)",
    items: [
      {
        label: "Kiran Shetty (Tenant 2 Admin)",
        role: "ADMIN",
        workspace: "SISTERS26",
        phone: "+91-98451-99001",
        desc: "Verify PostgreSQL 16 Row-Level Security isolation against ACME26.",
        icon: Building2,
        links: TENANT_ADMIN_TAB_LINKS,
      },
    ],
  },
];

export default function SandboxDirectoryPage() {
  const { session, loading } = useAuth();
  const envEnabled =
    process.env.NODE_ENV !== "production" || process.env.NEXT_PUBLIC_ENABLE_SANDBOX === "true";
  const staffAllowed =
    session?.role === "SUPER_ADMIN" ||
    session?.role === "PLATFORM_ADMIN" ||
    session?.role === "PLATFORM_SUPPORT" ||
    session?.role === "PLATFORM_SALES";

  if (!envEnabled && loading) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-slate-50 text-xs text-slate-500">
        Checking access...
      </div>
    );
  }

  if (!envEnabled && !staffAllowed) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-slate-50 px-6 text-slate-900">
        <div className="max-w-md rounded-2xl border border-slate-200 bg-white p-8 text-center shadow-xs">
          <h1 className="text-lg font-bold text-brand-navy">Platform Staff Sign-In Required</h1>
          <p className="mt-2 text-xs text-slate-500">
            Sandbox &amp; demo shortcuts are restricted in production to signed-in{" "}
            <span className="font-semibold text-slate-700">Platform Support</span> or{" "}
            <span className="font-semibold text-slate-700">Super Admin</span> staff.
          </p>
          <Link
            href="/"
            className="mt-5 inline-flex items-center gap-1.5 rounded-xl bg-brand-navy px-4 py-2 text-xs font-semibold text-white hover:bg-slate-800"
          >
            <ArrowLeft className="h-3.5 w-3.5" /> Sign In as Platform Staff
          </Link>
        </div>
      </div>
    );
  }

  return (
    <div className="min-h-screen bg-slate-50 px-6 py-10 text-slate-900">
      <div className="mx-auto max-w-4xl space-y-6">
        <div className="flex flex-wrap items-center justify-between gap-4">
          <div>
            <div className="flex items-center gap-2 text-xs font-bold uppercase tracking-wider text-teal-700">
              OrderBeat · Demo Environment
            </div>
            <h1 className="mt-1 text-2xl font-bold text-brand-navy">
              Sandbox &amp; Demo Personas
            </h1>
            <p className="mt-1 text-xs text-slate-500">
              Select any pre-seeded role below to pre-fill the workspace sign-in screen. Local dev OTP is{" "}
              <span className="rounded bg-slate-200 px-1.5 py-0.5 font-mono font-bold text-brand-navy">
                849201
              </span>
              .
            </p>
          </div>
          <Link
            href="/"
            className="inline-flex items-center gap-1.5 rounded-xl border border-slate-300 bg-white px-4 py-2 text-xs font-semibold text-brand-navy hover:bg-slate-100"
          >
            <ArrowLeft className="h-3.5 w-3.5" /> Back to Sign In
          </Link>
        </div>

        <div className="space-y-6">
          {SANDBOX_ACCOUNTS.map((section) => (
            <div
              key={section.group}
              className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs"
            >
              <h2 className="mb-3 text-sm font-bold text-brand-navy">{section.group}</h2>
              <div className="grid gap-3 md:grid-cols-2">
                {section.items.map((acc) => {
                  const Icon = acc.icon;
                  return (
                    <div
                      key={acc.phone}
                      className="flex flex-col justify-between gap-3 rounded-xl border border-slate-200 bg-slate-50/70 p-4"
                    >
                      <div>
                        <div className="flex items-center justify-between gap-2">
                          <span className="flex items-center gap-1.5 text-xs font-bold text-brand-navy">
                            <Icon className="h-4 w-4 text-teal-700" />
                            {acc.label}
                          </span>
                          <span className="rounded bg-slate-200 px-2 py-0.5 font-mono text-[12px] font-bold text-slate-700">
                            {acc.role}
                          </span>
                        </div>
                        <p className="mt-1.5 text-xs text-slate-600">{acc.desc}</p>
                        <div className="mt-2 font-mono text-xs text-slate-500">
                          Workspace: <strong className="text-brand-navy">{acc.workspace}</strong> · Phone:{" "}
                          <strong className="text-brand-navy">{acc.phone}</strong>
                        </div>
                      </div>
                      {acc.links && (
                        <div className="flex flex-wrap gap-1.5">
                          {acc.links.map((l) => (
                            <Link
                              key={l.href}
                              href={`/?workspace=${encodeURIComponent(acc.workspace)}&phone=${encodeURIComponent(acc.phone)}&next=${encodeURIComponent(l.href)}`}
                              className="rounded-md border border-teal-200 bg-white px-2 py-1 text-[12px] font-semibold text-teal-800 hover:bg-teal-50"
                            >
                              {l.label}
                            </Link>
                          ))}
                        </div>
                      )}
                      <Link
                        href={`/?workspace=${encodeURIComponent(acc.workspace)}&phone=${encodeURIComponent(acc.phone)}`}
                        className="inline-flex items-center justify-center gap-1.5 rounded-lg bg-brand-navy px-3 py-2 text-xs font-semibold text-white hover:bg-teal-700"
                      >
                        Prefill &amp; Sign In <ArrowRight className="h-3.5 w-3.5" />
                      </Link>
                    </div>
                  );
                })}
              </div>
            </div>
          ))}
        </div>
      </div>
    </div>
  );
}
