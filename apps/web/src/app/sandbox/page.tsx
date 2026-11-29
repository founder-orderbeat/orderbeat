"use client";

import Link from "next/link";
import { ArrowLeft, ArrowRight, Building2, Crown, ShieldCheck, Smartphone, Truck, Users } from "lucide-react";

const SANDBOX_ACCOUNTS = [
  {
    group: "Platform Control Plane (SaaS Vendor)",
    items: [
      {
        label: "Quicksilver Platform Owner (Super Admin)",
        role: "SUPER_ADMIN",
        workspace: "QS-PLATFORM",
        phone: "+91-90000-00001",
        desc: "Multi-tenant onboarding, Ed25519 license signing, tenant freeze/reactivation & AI credit quotas.",
        icon: Crown,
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
        desc: "Full tenant ERP + Orders/Invoices/Receipts + Print + Sync Center + Policy & User Admin.",
        icon: ShieldCheck,
      },
      {
        label: "Vikram Rao (Sales Manager)",
        role: "SALES_MGR",
        workspace: "ACME26",
        phone: "+91-98450-22001",
        desc: "Approve held orders, manage routes/territories, AI Co-Pilot & delegated Tally Sync.",
        icon: Users,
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
      },
    ],
  },
];

export default function SandboxDirectoryPage() {
  return (
    <div className="min-h-screen bg-slate-50 px-6 py-10 text-slate-900">
      <div className="mx-auto max-w-4xl space-y-6">
        <div className="flex flex-wrap items-center justify-between gap-4">
          <div>
            <div className="flex items-center gap-2 text-xs font-bold uppercase tracking-wider text-teal-700">
              Project Quicksilver · Demo Environment
            </div>
            <h1 className="mt-1 text-2xl font-bold text-[#0f2744]">
              Sandbox &amp; Demo Personas
            </h1>
            <p className="mt-1 text-xs text-slate-500">
              Select any pre-seeded role below to pre-fill the workspace sign-in screen. Local dev OTP is{" "}
              <span className="rounded bg-slate-200 px-1.5 py-0.5 font-mono font-bold text-[#0f2744]">
                849201
              </span>
              .
            </p>
          </div>
          <Link
            href="/"
            className="inline-flex items-center gap-1.5 rounded-xl border border-slate-300 bg-white px-4 py-2 text-xs font-semibold text-[#0f2744] hover:bg-slate-100"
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
              <h2 className="mb-3 text-sm font-bold text-[#0f2744]">{section.group}</h2>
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
                          <span className="flex items-center gap-1.5 text-xs font-bold text-[#0f2744]">
                            <Icon className="h-4 w-4 text-teal-700" />
                            {acc.label}
                          </span>
                          <span className="rounded bg-slate-200 px-2 py-0.5 font-mono text-[10px] font-bold text-slate-700">
                            {acc.role}
                          </span>
                        </div>
                        <p className="mt-1.5 text-[11px] text-slate-600">{acc.desc}</p>
                        <div className="mt-2 font-mono text-[11px] text-slate-500">
                          Workspace: <strong className="text-[#0f2744]">{acc.workspace}</strong> · Phone:{" "}
                          <strong className="text-[#0f2744]">{acc.phone}</strong>
                        </div>
                      </div>
                      <Link
                        href={`/?workspace=${encodeURIComponent(acc.workspace)}&phone=${encodeURIComponent(acc.phone)}`}
                        className="inline-flex items-center justify-center gap-1.5 rounded-lg bg-[#0f2744] px-3 py-2 text-xs font-semibold text-white hover:bg-teal-700"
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
