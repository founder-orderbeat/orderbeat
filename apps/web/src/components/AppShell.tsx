"use client";

import React, { useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { usePathname, useRouter } from "next/navigation";
import {
  LayoutDashboard,
  BookOpen,
  MapPin,
  Truck,
  RefreshCw,
  Sparkles,
  Target,
  Users,
  ShieldCheck,
  LogOut,
  Menu,
  X,
  Building2,
  Crown,
  Key,
  Sliders,
  Receipt,
  ClipboardList,
  MessageSquare,
  ShoppingCart,
  Wallet,
  Store,
  Package,
} from "lucide-react";
import { brandFill } from "@/lib/brand";
import { useAuth } from "@/lib/auth-context";
import { apiFetch, ApiError } from "@/lib/api";

const PLATFORM_NAV_ITEMS = [
  { href: "/super-admin", label: "Onboard tenants", icon: Crown },
  { href: "/admin", label: "Platform admin", icon: Key },
];

const PLATFORM_ADMIN_NAV_ITEMS = [
  { href: "/admin?tab=tenants", label: "Tenants & Health", icon: Crown },
  { href: "/admin?tab=licenses", label: "License Approvals", icon: Key },
  { href: "/admin?tab=leads", label: "Sales Pipeline & Leads", icon: Users },
  { href: "/admin?tab=team", label: "Platform Team", icon: ShieldCheck },
];

const SUPPORT_NAV_ITEMS = [
  { href: "/admin?tab=tenants", label: "Tenants & Health", icon: Crown },
  { href: "/admin?tab=support", label: "Support Access Requests", icon: ShieldCheck },
  { href: "/admin?tab=licenses", label: "License Extensions", icon: Key },
  { href: "/admin?tab=leads", label: "Demo Leads", icon: Users },
];

const SALES_NAV_ITEMS = [
  { href: "/admin?tab=leads", label: "Sales Pipeline & Leads", icon: Users },
  { href: "/admin?tab=licenses", label: "License Extensions", icon: Key },
];

interface OpsNavItem {
  href: string;
  label: string;
  icon: typeof LayoutDashboard;
  roles: string[];
  requireSyncPerm?: boolean;
  hideForRoles?: string[];
  featureFlag?: string;
  /** Heading the item sits under in the sidebar. */
  group?: string;
}

// Grouped by job: what people come to do, not how the data is stored.
const OPS_NAV_ITEMS: OpsNavItem[] = [
  { href: "/ops", label: "Overview", icon: LayoutDashboard, roles: ["ADMIN", "SALES_MGR", "ACCOUNTANT", "FIELD_REP", "DELIVERY_EXEC", "WAREHOUSE"] },
  { group: "Sales", href: "/ops/orders", label: "Orders", icon: ShoppingCart, roles: ["ADMIN", "SALES_MGR", "ACCOUNTANT", "FIELD_REP", "DELIVERY_EXEC", "WAREHOUSE"] },
  { group: "Sales", href: "/ops/payments", label: "Payments", icon: Wallet, roles: ["ADMIN", "SALES_MGR", "ACCOUNTANT", "FIELD_REP", "DELIVERY_EXEC"] },
  { group: "Sales", href: "/ops/customers", label: "Customers", icon: Store, roles: ["ADMIN", "SALES_MGR", "ACCOUNTANT", "FIELD_REP", "DELIVERY_EXEC", "WAREHOUSE"] },
  { group: "Sales", href: "/ops/items", label: "Items", icon: Package, roles: ["ADMIN", "SALES_MGR", "ACCOUNTANT", "FIELD_REP", "DELIVERY_EXEC", "WAREHOUSE"] },
  { group: "Field team", href: "/ops/field", label: "Field sales", icon: Target, roles: ["ADMIN", "SALES_MGR", "ACCOUNTANT"] },
  { group: "Field team", href: "/ops/routes", label: "Routes, vans & territories", icon: MapPin, roles: ["ADMIN", "SALES_MGR"] },
  { group: "Field team", href: "/ops/routes", label: "Beat change requests", icon: MapPin, roles: ["FIELD_REP"] },
  { group: "Field team", href: "/ops/van", label: "My van", icon: Truck, roles: ["DELIVERY_EXEC"] },
  { group: "Field team", href: "/ops/presence", label: "Presence & live map", icon: Users, roles: ["ADMIN", "SALES_MGR"] },
  { group: "Field team", href: "/ops/expenses", label: "Expenses", icon: Receipt, roles: ["ADMIN", "SALES_MGR", "ACCOUNTANT", "FIELD_REP", "DELIVERY_EXEC"], featureFlag: "expenses_conveyance" },
  { group: "Field team", href: "/ops/forms", label: "Forms & surveys", icon: ClipboardList, roles: ["ADMIN", "SALES_MGR", "FIELD_REP", "DELIVERY_EXEC"], featureFlag: "custom_forms" },
  { group: "Field team", href: "/ops/chat", label: "Team chat", icon: MessageSquare, roles: ["ADMIN", "SALES_MGR", "ACCOUNTANT", "FIELD_REP", "DELIVERY_EXEC", "WAREHOUSE"], featureFlag: "team_chat" },
  { group: "Tally", href: "/ops/sync", label: "Tally sync", icon: RefreshCw, roles: ["ADMIN", "ACCOUNTANT"], requireSyncPerm: true, featureFlag: "tally_sync" },
  { group: "Tally", href: "/admin?tab=sync", label: "Tally settings", icon: Sliders, roles: [], requireSyncPerm: true, hideForRoles: ["ADMIN"], featureFlag: "tally_sync" },
  { group: "Insights", href: "/ops/ai", label: "AI assistant", icon: Sparkles, roles: ["ADMIN", "SALES_MGR", "ACCOUNTANT", "FIELD_REP"], featureFlag: "ai_copilot" },
  { group: "Settings", href: "/admin", label: "Settings", icon: ShieldCheck, roles: ["ADMIN"] },
];

export function AppShell({
  title,
  subtitle,
  actions,
  children,
}: {
  title: string;
  subtitle?: string;
  actions?: React.ReactNode;
  children: React.ReactNode;
}) {
  const pathname = usePathname();
  const router = useRouter();
  const { session, shiftActive, logout, startShift, endShift } = useAuth();
  const [sidebarOpen, setSidebarOpen] = useState(false);
  const [logoutError, setLogoutError] = useState("");
  const [shiftBusy, setShiftBusy] = useState(false);
  const [branding, setBranding] = useState<{
    legal_name?: string;
    logo_url?: string;
    brand_color?: string;
    brand_tagline?: string;
  } | null>(null);
  const [featureFlags, setFeatureFlags] = useState<Record<string, boolean>>({});

  const loadFlags = useCallback(async () => {
    if (!session) return;
    try {
      const res = await apiFetch<{ flags: Record<string, boolean> }>("/v1/admin/feature-flags", {}, session.access_token);
      setFeatureFlags(res.flags || {});
    } catch {
      // ignore flag fetch errors
    }
  }, [session]);

  const loadBranding = useCallback(async () => {
    if (!session) return;
    try {
      const res = await apiFetch<{
        legal_name?: string;
        logo_url?: string;
        brand_color?: string;
        brand_tagline?: string;
      }>("/v1/tenant/branding", {}, session.access_token);
      setBranding(res);
    } catch {
      // ignore branding fetch errors
    }
  }, [session]);

  useEffect(() => {
    void loadBranding();
    void loadFlags();
    const handler = () => void loadBranding();
    const flagHandler = () => void loadFlags();
    window.addEventListener("orderbeat:branding-updated", handler);
    window.addEventListener("orderbeat:flags-updated", flagHandler);
    return () => {
      window.removeEventListener("orderbeat:branding-updated", handler);
      window.removeEventListener("orderbeat:flags-updated", flagHandler);
    };
  }, [loadBranding, loadFlags]);

  if (!session) {
    return <>{children}</>;
  }

  const navItems =
    session.role === "SUPER_ADMIN"
      ? PLATFORM_NAV_ITEMS
      : session.role === "PLATFORM_ADMIN"
      ? PLATFORM_ADMIN_NAV_ITEMS
      : session.role === "PLATFORM_SUPPORT"
      ? SUPPORT_NAV_ITEMS
      : session.role === "PLATFORM_SALES"
      ? SALES_NAV_ITEMS
      : OPS_NAV_ITEMS.filter(
          (item) =>
            !(item.hideForRoles && item.hideForRoles.includes(session.role)) &&
            (item.roles.includes(session.role) ||
              (item.requireSyncPerm && session.can_manage_sync)) &&
            (!item.featureFlag || featureFlags[item.featureFlag] !== false)
        );

  const hasSupportReturn =
    typeof window !== "undefined" && Boolean(localStorage.getItem("orderbeat_platform_return_session"));

  async function handleLogout(force = false) {
    try {
      await logout(0, force);
      router.push("/");
    } catch (err) {
      if (err instanceof ApiError && err.status === 409) {
        setLogoutError("Unsynced items pending. Confirm Sign Out?");
      } else {
        setLogoutError(err instanceof Error ? err.message : "Sign out failed");
      }
    }
  }

  async function handleToggleShift() {
    setShiftBusy(true);
    try {
      if (shiftActive) {
        await endShift();
      } else {
        await startShift("Bengaluru", "Indiranagar East");
      }
    } catch {
      // Shift state will refresh cleanly on next interaction
    } finally {
      setShiftBusy(false);
    }
  }

  return (
    <div className="flex min-h-screen bg-slate-50 text-slate-900">
      {sidebarOpen && (
        <div
          className="no-print fixed inset-0 z-30 bg-slate-950/50 lg:hidden"
          onClick={() => setSidebarOpen(false)}
        />
      )}

      {/* Sticky Sidebar (100vh pinned on desktop) */}
      <aside
        className={`no-print fixed inset-y-0 left-0 z-40 flex h-screen w-64 shrink-0 flex-col overflow-y-auto bg-brand-navy text-white transition-transform lg:sticky lg:top-0 lg:translate-x-0 ${
          sidebarOpen ? "translate-x-0" : "-translate-x-full"
        }`}
      >
        <div className="flex items-center justify-between border-b border-white/10 px-5 py-4">
          <Link
            href={session.role === "SUPER_ADMIN" ? "/super-admin" : session.role === "PLATFORM_SUPPORT" ? "/admin?tab=tenants" : "/ops"}
            className="flex items-center gap-2.5"
          >
            {/* eslint-disable-next-line @next/next/no-img-element */}
            <img
              src="/brand-icon.svg"
              alt="OrderBeat"
              className="h-8 w-8 rounded-lg border border-white/10 object-cover"
            />
            <div>
              <div className="text-sm font-bold leading-none">OrderBeat</div>
              <div className="mt-0.5 text-xs text-teal-300">AI Distribution for Tally</div>
            </div>
          </Link>
          <button
            onClick={() => setSidebarOpen(false)}
            aria-label="Close navigation menu"
            className="rounded p-1 text-slate-300 hover:bg-white/10 lg:hidden"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="border-b border-white/10 px-4 py-3">
          <div className="flex items-center gap-2.5 rounded-lg bg-white/5 px-3 py-2 text-xs">
            {branding?.logo_url ? (
              // eslint-disable-next-line @next/next/no-img-element
              <img
                src={branding.logo_url}
                alt={branding.legal_name || session.legal_name}
                className="h-8 w-8 shrink-0 rounded-lg bg-white object-contain p-0.5"
              />
            ) : (
              <Building2 className="h-4 w-4 shrink-0 text-teal-300" />
            )}
            <div className="min-w-0">
              <div className="truncate font-semibold">{branding?.legal_name || session.legal_name}</div>
              {branding?.brand_tagline && (
                <div className="truncate text-[12px] text-teal-300">{branding.brand_tagline}</div>
              )}
              <div className="font-mono text-[12px] text-slate-300">
                {session.workspace_code} · {session.role}
              </div>
            </div>
          </div>
        </div>

        <nav className="flex-1 space-y-1 px-3 py-4">
          {navItems.map((item, idx) => {
            const group = (item as OpsNavItem).group;
            const showGroup = group && group !== (navItems[idx - 1] as OpsNavItem | undefined)?.group;
            const baseHref = item.href.split("#")[0].split("?")[0];
            const active =
              baseHref === "/ops"
                ? pathname === "/ops"
                : item.href === "/super-admin"
                ? pathname === "/super-admin"
                : !item.href.includes("#") && pathname.startsWith(baseHref);
            const Icon = item.icon;
            return (
              <div key={item.href}>
              {showGroup && (
                <div className="px-3 pb-1 pt-3 text-[12px] font-semibold uppercase tracking-wide text-slate-400">{group}</div>
              )}
              <Link
                href={item.href}
                onClick={() => setSidebarOpen(false)}
                style={active ? brandFill(branding?.brand_color) : undefined}
                className={`flex items-center gap-3 rounded-xl px-3 py-2.5 text-xs font-semibold transition ${
                  active
                    ? "bg-teal-700 text-white shadow-sm"
                    : "text-slate-300 hover:bg-white/10 hover:text-white"
                }`}
              >
                <Icon className="h-4 w-4 shrink-0" />
                <span>{item.label}</span>
              </Link>
              </div>
            );
          })}
        </nav>

        <div className="border-t border-white/10 p-4 pb-6 text-xs">
          <div className="mb-2 flex items-center justify-between gap-2">
            <span className="truncate font-semibold">{session.full_name}</span>
            {["FIELD_REP", "DELIVERY_EXEC", "SALES_MGR"].includes(session.role) && (
              <button
                onClick={() => void handleToggleShift()}
                disabled={shiftBusy}
                className={`shrink-0 rounded-full px-2 py-0.5 text-[12px] font-bold ${
                  shiftActive
                    ? "bg-emerald-500/20 text-emerald-300"
                    : "bg-slate-700 text-slate-300"
                }`}
              >
                {shiftActive ? "SHIFT ACTIVE" : "START SHIFT"}
              </button>
            )}
          </div>
          {logoutError && (
            <div className="mb-2 rounded bg-amber-500/20 p-2 text-xs text-amber-200">
              {logoutError}
            </div>
          )}
          {hasSupportReturn && (
            <button
              onClick={() => {
                const raw = localStorage.getItem("orderbeat_platform_return_session");
                if (raw) {
                  localStorage.setItem("orderbeat_web_session_v2", raw);
                  localStorage.removeItem("orderbeat_platform_return_session");
                  window.location.href = "/admin?tab=support";
                }
              }}
              className="mb-2 flex w-full items-center justify-center gap-2 rounded-lg bg-amber-500 py-2 text-xs font-bold text-slate-950 hover:bg-amber-400"
            >
              Exit Support Session
            </button>
          )}
          <Link
            href="/account"
            className="mb-2 flex w-full items-center justify-center gap-2 rounded-lg py-2 text-xs font-semibold text-slate-300 hover:bg-white/10"
          >
            <Key className="h-3.5 w-3.5" aria-hidden /> Account &amp; passkeys
          </Link>
          <button
            onClick={() => void handleLogout(Boolean(logoutError))}
            className="flex w-full items-center justify-center gap-2 rounded-lg border border-white/15 py-2 text-xs font-semibold text-slate-200 hover:bg-white/10"
          >
            <LogOut className="h-3.5 w-3.5" />
            {logoutError ? "Confirm Sign Out" : "Sign Out"}
          </button>
        </div>
      </aside>

      {/* Main Content */}
      <div className="flex min-w-0 flex-1 flex-col">
        <header className="no-print sticky top-0 z-20 flex flex-wrap items-center justify-between gap-3 border-b border-slate-200 bg-white px-4 py-3 sm:px-6 sm:py-3.5">
          <div className="flex items-center gap-3">
            <button
              onClick={() => setSidebarOpen(true)}
              aria-label="Open navigation menu"
              className="btn-secondary rounded-lg p-2 lg:hidden"
            >
              <Menu className="h-4 w-4" />
            </button>
            <div>
              <h1 className="text-lg font-bold text-brand-navy">{title}</h1>
              {subtitle && <p className="hidden text-xs text-slate-500 sm:block">{subtitle}</p>}
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            {actions}
            <div className="hidden items-center gap-2 rounded-lg border border-slate-200 bg-slate-50 px-2.5 py-1 text-xs sm:flex">
              <span className="max-w-[140px] truncate font-semibold text-brand-navy">
                {session.full_name}
              </span>
              <span className="rounded bg-slate-200 px-1.5 py-0.5 text-[12px] text-slate-700">
                {session.role}
              </span>
            </div>
          </div>
        </header>

        {session.workspace_code === "DEMO" && (
          <div className="no-print flex flex-wrap items-center justify-between gap-2 border-b border-teal-200 bg-teal-50 px-4 py-2 text-xs text-teal-900 sm:px-6">
            <span>
              <strong>Demo workspace.</strong> Sample data, rebuilt every night. Changes here reach no real customer or
              Tally.
            </span>
            <Link href="/sandbox" className="font-semibold underline hover:text-brand-navy">
              Switch person
            </Link>
          </div>
        )}

        <main className="min-w-0 flex-1 p-3 sm:p-6">{children}</main>
      </div>
    </div>
  );
}
