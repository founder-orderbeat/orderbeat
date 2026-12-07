import React from "react";
import {
  ArrowRight,
  Building2,
  Camera,
  CheckCircle2,
  Database,
  Lock,
  MapPin,
  RefreshCw,
  ShieldCheck,
  Smartphone,
  Sparkles,
  Truck,
  WifiOff,
} from "lucide-react";
import { DemoForm } from "@/components/DemoForm";

const PORTAL_URL =
  process.env.NEXT_PUBLIC_PORTAL_URL ||
  (process.env.NODE_ENV === "production" ? "https://app.orderbeat.in" : "http://localhost:3000");

const FEATURES = [
  {
    icon: RefreshCw,
    title: "Bidirectional TallyPrime Sync",
    description:
      "Sync stock items, ledgers, vouchers, and receipts cleanly with conflict detection, DLQ retry queues, and financial-year split awareness.",
  },
  {
    icon: MapPin,
    title: "150m Geofenced Order Capture",
    description:
      "Verify field rep presence within 150 meters of the retailer outlet before order submission, with mandatory Shop Closed photo proof.",
  },
  {
    icon: WifiOff,
    title: "72-Hour Offline Mobile WAL",
    description:
      "Reps keep capturing orders in zero-network godowns and rural beats. SQLite write-ahead logs auto-flush idempotently on reconnect.",
  },
  {
    icon: Building2,
    title: "Deterministic GST, Schemes & FEFO",
    description:
      "Exact intra/inter-state GST, Buy-10-Get-1 free boxes, credit-limit alerts, and First-Expired-First-Out batch allocation.",
  },
  {
    icon: Truck,
    title: "Van Dispatch & Delivery POD",
    description:
      "Track beat routes, van loading, cash/UPI/cheque collections, and camera proof-of-delivery directly from the driver app.",
  },
  {
    icon: Sparkles,
    title: "AI Co-Pilot & Enterprise Audit",
    description:
      "Natural-language ops insights with human-in-the-loop approval, PostgreSQL Row-Level Security, and full call-level audit trails.",
  },
];

const STEPS = [
  {
    step: "01",
    title: "Connect Your TallyPrime",
    detail:
      "Install the lightweight LAN sync agent beside TallyPrime. Masters, batches, credit limits, and ledgers mirror securely in minutes.",
  },
  {
    step: "02",
    title: "Equip Field Reps & Drivers",
    detail:
      "Your sales and delivery teams log in via OTP on Android or iOS — with offline catalogs, route beats, and 150m perimeter checks.",
  },
  {
    step: "03",
    title: "Control Everything in the Portal",
    detail:
      "Managers monitor live beats, resolve sync conflicts, approve high-value orders, and audit every action from one web command center.",
  },
];

export default function WebsiteHomePage() {
  return (
    <div className="min-h-screen bg-white text-slate-900">
      {/* Top Navigation */}
      <header className="sticky top-0 z-40 border-b border-slate-200/80 bg-white/90 backdrop-blur">
        <div className="mx-auto flex max-w-6xl items-center justify-between px-4 py-3.5 sm:px-6">
          <a href="#" className="flex items-center gap-2.5">
            {/* eslint-disable-next-line @next/next/no-img-element */}
            <img src="/brand-logo.png" alt="OrderBeat" className="h-9 w-auto object-contain" />
          </a>

          <nav className="hidden items-center gap-7 text-sm font-medium text-slate-600 md:flex">
            <a href="#features" className="transition hover:text-slate-950">
              Platform
            </a>
            <a href="#workflow" className="transition hover:text-slate-950">
              How It Works
            </a>
            <a href="#mobile" className="transition hover:text-slate-950">
              Mobile &amp; Portal
            </a>
            <a href="#security" className="transition hover:text-slate-950">
              Security
            </a>
          </nav>

          <div className="flex items-center gap-3">
            <a
              href={PORTAL_URL}
              className="rounded-lg border border-slate-300 px-3.5 py-2 text-xs font-semibold text-slate-800 transition hover:bg-slate-50 sm:text-sm"
            >
              Portal Sign In
            </a>
            <a
              href="#demo"
              className="rounded-lg bg-emerald-600 px-4 py-2 text-xs font-semibold text-white transition hover:bg-emerald-700 sm:text-sm"
            >
              Book a Demo
            </a>
          </div>
        </div>
      </header>

      {/* Hero Section */}
      <section className="relative overflow-hidden bg-[#0f172a] text-white">
        <div className="mx-auto grid max-w-6xl items-center gap-12 px-4 py-16 sm:px-6 lg:grid-cols-12 lg:py-24">
          <div className="space-y-6 lg:col-span-7">
            <div className="inline-flex items-center gap-2 rounded-full border border-emerald-500/30 bg-emerald-500/10 px-3.5 py-1.5 text-xs font-semibold text-emerald-300">
              <Sparkles className="h-3.5 w-3.5" />
              Tally-Native AI-First B2B Distribution
            </div>

            <h1 className="text-3xl font-extrabold tracking-tight sm:text-5xl sm:leading-[1.1]">
              Field Sales, Delivery POD &amp; TallyPrime Sync in One Beat.
            </h1>

            <p className="max-w-xl text-base leading-relaxed text-slate-300 sm:text-lg">
              Built for distributors who run on Tally. Give your reps 72-hour offline order capture, 150m outlet
              geofencing, deterministic GST &amp; scheme math, and conflict-free bidirectional TallyPrime sync.
            </p>

            <div className="flex flex-wrap items-center gap-3 pt-2">
              <a
                href="#demo"
                className="inline-flex items-center gap-2 rounded-xl bg-emerald-500 px-6 py-3.5 text-sm font-semibold text-slate-950 transition hover:bg-emerald-400"
              >
                Book a Live Demo
                <ArrowRight className="h-4 w-4" />
              </a>
              <a
                href={PORTAL_URL}
                className="inline-flex items-center gap-2 rounded-xl border border-white/20 bg-white/5 px-6 py-3.5 text-sm font-semibold text-white transition hover:bg-white/10"
              >
                Sign in to Portal
              </a>
            </div>

            <div className="flex flex-wrap items-center gap-6 pt-4 text-xs text-slate-300">
              <span className="flex items-center gap-1.5">
                <CheckCircle2 className="h-4 w-4 text-emerald-400" /> Android &amp; iOS Ready
              </span>
              <span className="flex items-center gap-1.5">
                <CheckCircle2 className="h-4 w-4 text-emerald-400" /> Cloud SaaS + Tally Connector
              </span>
              <span className="flex items-center gap-1.5">
                <CheckCircle2 className="h-4 w-4 text-emerald-400" /> Multi-Tenant RLS Isolation
              </span>
            </div>
          </div>

          {/* Architecture / Live Capabilities Card */}
          <div className="lg:col-span-5">
            <div className="rounded-2xl border border-white/10 bg-slate-900/90 p-6 shadow-2xl">
              <div className="flex items-center justify-between border-b border-white/10 pb-4">
                <div className="flex items-center gap-2.5">
                  {/* eslint-disable-next-line @next/next/no-img-element */}
                  <img src="/brand-icon.png" alt="OrderBeat Icon" className="h-8 w-8 rounded-lg" />
                  <div>
                    <div className="text-sm font-bold">OrderBeat Engine</div>
                    <div className="text-[11px] text-emerald-400">End-to-End Distribution Loop</div>
                  </div>
                </div>
                <span className="rounded-full bg-emerald-500/15 px-2.5 py-1 text-[11px] font-semibold text-emerald-300">
                  Zero Double-Posting
                </span>
              </div>

              <div className="mt-5 space-y-3">
                {[
                  {
                    icon: Smartphone,
                    title: "Field Rep & Van App",
                    meta: "150m Geofence · 72h Offline SQLite WAL",
                  },
                  {
                    icon: Database,
                    title: "Deterministic Tax & Batch Engine",
                    meta: "Exact GST · B10G1 Schemes · FEFO Batches",
                  },
                  {
                    icon: RefreshCw,
                    title: "TallyPrime LAN Sync Agent",
                    meta: "Idempotent Vouchers · Conflict & DLQ Guard",
                  },
                  {
                    icon: ShieldCheck,
                    title: "Web Command Portal",
                    meta: "Live Routes · Approvals · Full Audit Trail",
                  },
                ].map((row) => (
                  <div
                    key={row.title}
                    className="flex items-start gap-3 rounded-xl border border-white/10 bg-white/5 p-3.5"
                  >
                    <row.icon className="mt-0.5 h-5 w-5 shrink-0 text-emerald-400" />
                    <div>
                      <div className="text-sm font-semibold text-white">{row.title}</div>
                      <div className="text-xs text-slate-400">{row.meta}</div>
                    </div>
                  </div>
                ))}
              </div>
            </div>
          </div>
        </div>
      </section>

      {/* Features Grid */}
      <section id="features" className="mx-auto max-w-6xl px-4 py-16 sm:px-6 lg:py-24">
        <div className="max-w-2xl">
          <div className="text-xs font-bold uppercase tracking-wider text-emerald-600">Platform Capabilities</div>
          <h2 className="mt-2 text-2xl font-bold tracking-tight text-slate-900 sm:text-4xl">
            Everything your distribution team needs — without leaving TallyPrime behind.
          </h2>
          <p className="mt-3 text-base text-slate-600">
            Stop reconciling WhatsApp orders, Excel sheets, and broken sync scripts. OrderBeat unifies field capture,
            warehouse dispatch, and accounting.
          </p>
        </div>

        <div className="mt-12 grid gap-6 sm:grid-cols-2 lg:grid-cols-3">
          {FEATURES.map((f) => (
            <div
              key={f.title}
              className="rounded-2xl border border-slate-200 bg-white p-6 transition hover:border-emerald-300 hover:shadow-md"
            >
              <div className="flex h-11 w-11 items-center justify-center rounded-xl bg-emerald-50 text-emerald-600">
                <f.icon className="h-5 w-5" />
              </div>
              <h3 className="mt-4 text-lg font-bold text-slate-900">{f.title}</h3>
              <p className="mt-2 text-sm leading-relaxed text-slate-600">{f.description}</p>
            </div>
          ))}
        </div>
      </section>

      {/* 3-Step Workflow */}
      <section id="workflow" className="border-y border-slate-200 bg-slate-50 py-16 lg:py-24">
        <div className="mx-auto max-w-6xl px-4 sm:px-6">
          <div className="text-center">
            <div className="text-xs font-bold uppercase tracking-wider text-emerald-600">How It Works</div>
            <h2 className="mt-2 text-2xl font-bold text-slate-900 sm:text-4xl">
              Go live in days, not months
            </h2>
          </div>

          <div className="mt-12 grid gap-6 md:grid-cols-3">
            {STEPS.map((s) => (
              <div key={s.step} className="rounded-2xl border border-slate-200 bg-white p-7">
                <div className="text-xs font-extrabold tracking-widest text-emerald-600">STEP {s.step}</div>
                <h3 className="mt-2 text-lg font-bold text-slate-900">{s.title}</h3>
                <p className="mt-2 text-sm leading-relaxed text-slate-600">{s.detail}</p>
              </div>
            ))}
          </div>
        </div>
      </section>

      {/* Mobile + Portal Split */}
      <section id="mobile" className="mx-auto max-w-6xl px-4 py-16 sm:px-6 lg:py-24">
        <div className="grid gap-8 lg:grid-cols-2">
          <div className="rounded-2xl border border-slate-200 bg-slate-900 p-8 text-white">
            <div className="inline-flex items-center gap-2 rounded-full bg-white/10 px-3 py-1 text-xs font-semibold text-emerald-300">
              <Smartphone className="h-3.5 w-3.5" /> Field Mobile App (Android &amp; iOS)
            </div>
            <h3 className="mt-4 text-2xl font-bold">Built for Reps &amp; Delivery Drivers</h3>
            <ul className="mt-5 space-y-3 text-sm text-slate-300">
              <li className="flex items-start gap-2.5">
                <MapPin className="mt-0.5 h-4 w-4 shrink-0 text-emerald-400" />
                150m GPS perimeter lock ensures genuine outlet visits
              </li>
              <li className="flex items-start gap-2.5">
                <WifiOff className="mt-0.5 h-4 w-4 shrink-0 text-emerald-400" />
                72-hour offline SQLite queue with automatic background sync
              </li>
              <li className="flex items-start gap-2.5">
                <Camera className="mt-0.5 h-4 w-4 shrink-0 text-emerald-400" />
                Shop Closed proof &amp; Delivery POD camera capture
              </li>
              <li className="flex items-start gap-2.5">
                <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-emerald-400" />
                Instant GST, B10G1 free scheme &amp; credit-limit preview
              </li>
            </ul>
          </div>

          <div className="rounded-2xl border border-slate-200 bg-white p-8">
            <div className="inline-flex items-center gap-2 rounded-full bg-emerald-50 px-3 py-1 text-xs font-semibold text-emerald-700">
              <Building2 className="h-3.5 w-3.5" /> Web Command Portal
            </div>
            <h3 className="mt-4 text-2xl font-bold text-slate-900">Built for Owners, Ops &amp; Accountants</h3>
            <ul className="mt-5 space-y-3 text-sm text-slate-600">
              <li className="flex items-start gap-2.5">
                <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-emerald-600" />
                Live route mind-maps, van dispatch, and order approvals
              </li>
              <li className="flex items-start gap-2.5">
                <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-emerald-600" />
                TallyPrime sync monitor with side-by-side conflict resolution
              </li>
              <li className="flex items-start gap-2.5">
                <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-emerald-600" />
                AI Co-Pilot proposals with explicit accountant/admin sign-off
              </li>
              <li className="flex items-start gap-2.5">
                <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-emerald-600" />
                Role-based access, device revocation &amp; consent-gated support
              </li>
            </ul>
            <div className="mt-6">
              <a
                href={PORTAL_URL}
                className="inline-flex items-center gap-2 text-sm font-semibold text-emerald-700 hover:text-emerald-800"
              >
                Open Web Portal <ArrowRight className="h-4 w-4" />
              </a>
            </div>
          </div>
        </div>
      </section>

      {/* Security Bar */}
      <section id="security" className="border-y border-slate-200 bg-slate-50 py-14">
        <div className="mx-auto flex max-w-6xl flex-col items-start justify-between gap-6 px-4 sm:px-6 md:flex-row md:items-center">
          <div className="flex items-start gap-4">
            <div className="flex h-12 w-12 shrink-0 items-center justify-center rounded-xl bg-slate-900 text-emerald-400">
              <Lock className="h-6 w-6" />
            </div>
            <div>
              <h3 className="text-lg font-bold text-slate-900">Enterprise-Grade Isolation &amp; Auditability</h3>
              <p className="mt-1 max-w-2xl text-sm text-slate-600">
                PostgreSQL Row-Level Security keeps every tenant&apos;s data strictly isolated, Ed25519 signed licenses
                enforce tenant entitlements, the TallyPrime LAN connector uses outbound-only HTTPS with zero open
                firewall ports, and every support session requires explicit tenant admin approval.
              </p>
            </div>
          </div>
        </div>
      </section>

      {/* Book a Demo */}
      <section id="demo" className="mx-auto max-w-6xl px-4 py-16 sm:px-6 lg:py-24">
        <div className="grid items-start gap-10 lg:grid-cols-12">
          <div className="space-y-4 lg:col-span-5">
            <div className="text-xs font-bold uppercase tracking-wider text-emerald-600">Get Started</div>
            <h2 className="text-2xl font-bold text-slate-900 sm:text-4xl">
              See OrderBeat running with TallyPrime
            </h2>
            <p className="text-sm leading-relaxed text-slate-600 sm:text-base">
              Tell us about your distribution workflow and Tally setup. We&apos;ll schedule a live walkthrough of the
              field app, web portal, and sync agent.
            </p>
            <div className="rounded-xl border border-slate-200 bg-slate-50 p-4 text-xs text-slate-600 space-y-1.5">
              <div className="font-semibold text-slate-800">Already an OrderBeat customer?</div>
              <div>
                Sign in directly to your workspace on the{" "}
                <a href={PORTAL_URL} className="font-semibold text-emerald-700 underline">
                  OrderBeat Web Portal
                </a>
                .
              </div>
            </div>
          </div>

          <div className="lg:col-span-7">
            <DemoForm />
          </div>
        </div>
      </section>

      {/* Footer */}
      <footer className="border-t border-slate-200 bg-white py-8">
        <div className="mx-auto flex max-w-6xl flex-col items-center justify-between gap-4 px-4 sm:flex-row sm:px-6">
          <div className="flex items-center gap-3">
            {/* eslint-disable-next-line @next/next/no-img-element */}
            <img src="/brand-logo.png" alt="OrderBeat" className="h-7 w-auto object-contain" />
            <span className="text-xs text-slate-500">Tally-Native B2B Distribution Platform</span>
          </div>
          <div className="flex items-center gap-6 text-xs text-slate-500">
            <a href="#features" className="hover:text-slate-900">
              Platform
            </a>
            <a href="#demo" className="hover:text-slate-900">
              Book Demo
            </a>
            <a href={PORTAL_URL} className="font-semibold text-slate-800 hover:text-emerald-700">
              Portal Sign In
            </a>
            <span>&copy; {new Date().getFullYear()} OrderBeat</span>
          </div>
        </div>
      </footer>
    </div>
  );
}
