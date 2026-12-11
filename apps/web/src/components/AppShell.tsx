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
  Plus,
  Search,
  MoreHorizontal,
  GitCompare,
  ListChecks,
} from "lucide-react";
import { CommandPalette } from "@/components/CommandPalette";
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
  { group: "Tally", href: "/ops/sync/conflicts", label: "Conflicting edits", icon: GitCompare, roles: ["ADMIN", "ACCOUNTANT"], requireSyncPerm: true, featureFlag: "tally_sync" },
  { group: "Tally", href: "/ops/sync/fields", label: "Tally fields", icon: ListChecks, roles: ["ADMIN", "ACCOUNTANT"], requireSyncPerm: true, featureFlag: "tally_sync" },
  { group: "Tally", href: "/ops/invoicing", label: "Invoice settings", icon: Receipt, roles: ["ADMIN"] },
  { group: "Tally", href: "/admin?tab=sync", label: "Tally settings", icon: Sliders, roles: [], requireSyncPerm: true, hideForRoles: ["ADMIN"], featureFlag: "tally_sync" },
  { group: "Insights", href: "/ops/ai", label: "AI assistant", icon: Sparkles, roles: ["ADMIN", "SALES_MGR", "ACCOUNTANT", "FIELD_REP"], featureFlag: "ai_copilot" },
  { group: "Settings", href: "/ops/order-fields", label: "Order fields", icon: ListChecks, roles: ["ADMIN"] },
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

  const initials = session.full_name
    .split(/\s+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((w) => w[0]?.toUpperCase())
    .join("");
  const canOrder = ["ADMIN", "SALES_MGR", "ACCOUNTANT", "FIELD_REP"].includes(session.role);
  const isPlatform = ["SUPER_ADMIN", "PLATFORM_ADMIN", "PLATFORM_SUPPORT", "PLATFORM_SALES"].includes(session.role);
  // Field roles on a phone get a bottom tab bar with their first screens; the rest is under More.
  const fieldRole = session.role === "FIELD_REP" || session.role === "DELIVERY_EXEC";
  const tabItems = fieldRole ? navItems.slice(0, 4) : [];
  const isActive = (href: string) => {
    const baseHref = href.split("#")[0].split("?")[0];
    return baseHref === "/ops" || baseHref === "/ops/sync" // each has a menu entry below it
      ? pathname === baseHref
      : href === "/super-admin"
      ? pathname === "/super-admin"
      : !href.includes("#") && pathname.startsWith(baseHref);
  };

  return (
    <div className="flex min-h-screen bg-[#f6f7f9] text-slate-900">
      {sidebarOpen && (
        <div
          className="no-print fixed inset-0 z-30 bg-slate-950/40 lg:hidden"
          onClick={() => setSidebarOpen(false)}
        />
      )}

      <aside
        className={`no-print fixed inset-y-0 left-0 z-40 flex h-screen w-64 shrink-0 flex-col overflow-y-auto border-r border-slate-200 bg-white transition-transform lg:sticky lg:top-0 lg:translate-x-0 ${
          sidebarOpen ? "translate-x-0" : "-translate-x-full"
        }`}
      >
        <div className="flex items-center justify-between px-5 pb-3 pt-5">
          <Link
            href={session.role === "SUPER_ADMIN" ? "/super-admin" : session.role === "PLATFORM_SUPPORT" ? "/admin?tab=tenants" : "/ops"}
            className="flex items-center gap-2.5"
          >
            {/* eslint-disable-next-line @next/next/no-img-element */}
            <img src="/brand-icon.svg" alt="" className="h-8 w-8 rounded-lg object-cover" />
            <span className="text-base font-bold text-brand-navy">OrderBeat</span>
          </Link>
          <button
            onClick={() => setSidebarOpen(false)}
            aria-label="Close navigation menu"
            className="rounded-lg p-1.5 text-slate-500 hover:bg-slate-100 lg:hidden"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="px-3 pb-2">
          <div className="flex items-center gap-2.5 rounded-xl border border-slate-200 bg-slate-50 px-3 py-2.5">
            {branding?.logo_url ? (
              // eslint-disable-next-line @next/next/no-img-element
              <img
                src={branding.logo_url}
                alt=""
                className="h-8 w-8 shrink-0 rounded-lg bg-white object-contain p-0.5"
              />
            ) : (
              <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg bg-white text-slate-500">
                <Building2 className="h-4 w-4" />
              </span>
            )}
            <div className="min-w-0">
              <div className="truncate text-sm font-semibold">{branding?.legal_name || session.legal_name}</div>
              <div className="truncate text-[12px] text-slate-500">
                {branding?.brand_tagline || `${session.workspace_code}`}
              </div>
            </div>
          </div>
        </div>

        <nav className="flex-1 space-y-0.5 px-3 py-2" aria-label="Main">
          {navItems.map((item, idx) => {
            const group = (item as OpsNavItem).group;
            const showGroup = group && group !== (navItems[idx - 1] as OpsNavItem | undefined)?.group;
            const active = isActive(item.href);
            const Icon = item.icon;
            return (
              <div key={item.href + item.label}>
                {showGroup && (
                  <div className="px-3 pb-1 pt-4 text-[11px] font-semibold uppercase tracking-wider text-slate-500">{group}</div>
                )}
                <Link
                  href={item.href}
                  onClick={() => setSidebarOpen(false)}
                  aria-current={active ? "page" : undefined}
                  className={`flex items-center gap-3 rounded-lg px-3 py-2 text-sm transition ${
                    active ? "bg-teal-50 font-semibold text-teal-700" : "text-slate-700 hover:bg-slate-100"
                  }`}
                >
                  <Icon className={`h-4 w-4 shrink-0 ${active ? "text-teal-700" : "text-slate-400"}`} />
                  <span>{item.label}</span>
                </Link>
              </div>
            );
          })}
        </nav>

        <div className="border-t border-slate-200 p-3 pb-5 text-sm">
          <div className="mb-2 flex items-center gap-2.5 px-2 py-1.5">
            <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-full bg-brand-navy text-[12px] font-semibold text-white">
              {initials}
            </span>
            <div className="min-w-0 flex-1">
              <div className="truncate font-semibold">{session.full_name}</div>
              <div className="truncate text-[12px] text-slate-500">{roleLabel(session.role)}</div>
            </div>
            {["FIELD_REP", "DELIVERY_EXEC", "SALES_MGR"].includes(session.role) && (
              <button
                onClick={() => void handleToggleShift()}
                disabled={shiftBusy}
                className={`shrink-0 rounded-full px-2.5 py-1 text-[12px] font-semibold ${
                  shiftActive ? "bg-teal-50 text-teal-700" : "bg-slate-100 text-slate-600"
                }`}
              >
                {shiftActive ? "On shift" : "Start shift"}
              </button>
            )}
          </div>
          {logoutError && <div className="mb-2 rounded-lg bg-amber-50 p-2 text-[12px] text-amber-800">{logoutError}</div>}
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
              className="mb-2 flex w-full items-center justify-center gap-2 rounded-lg bg-amber-500 py-2 text-sm font-semibold text-slate-950 hover:bg-amber-400"
            >
              Exit support session
            </button>
          )}
          <div className="flex gap-2">
            <Link
              href="/account"
              className="flex flex-1 items-center justify-center gap-2 rounded-lg py-2 text-[13px] text-slate-600 hover:bg-slate-100"
            >
              <Key className="h-3.5 w-3.5" aria-hidden /> Account
            </Link>
            <button
              onClick={() => void handleLogout(Boolean(logoutError))}
              className="flex flex-1 items-center justify-center gap-2 rounded-lg py-2 text-[13px] text-slate-600 hover:bg-slate-100"
            >
              <LogOut className="h-3.5 w-3.5" aria-hidden />
              {logoutError ? "Confirm" : "Sign out"}
            </button>
          </div>
        </div>
      </aside>

      <div className="flex min-w-0 flex-1 flex-col">
        <header className="no-print sticky top-0 z-20 flex items-center gap-3 border-b border-slate-200 bg-white/95 px-4 py-2.5 backdrop-blur sm:px-6">
          <button
            onClick={() => setSidebarOpen(true)}
            aria-label="Open navigation menu"
            className="rounded-lg p-2 text-slate-600 hover:bg-slate-100 lg:hidden"
          >
            <Menu className="h-5 w-5" />
          </button>
          {!isPlatform && (
            <button
              onClick={() => window.dispatchEvent(new Event("orderbeat:open-search"))}
              className="flex min-w-0 max-w-md flex-1 items-center gap-2.5 rounded-lg border border-slate-200 bg-slate-50 px-3 py-2 text-left text-sm text-slate-500 hover:border-slate-300"
            >
              <Search className="h-4 w-4 shrink-0" aria-hidden />
              <span className="truncate">Search customers, items, orders…</span>
              <kbd className="ml-auto hidden rounded border border-slate-200 bg-white px-1.5 text-[11px] text-slate-500 sm:inline">⌘K</kbd>
            </button>
          )}
          <div className="ml-auto flex items-center gap-2">
            {canOrder && (
              <Link href="/ops/orders/new" className="btn-primary hidden h-9 items-center gap-1.5 rounded-lg px-3.5 text-sm sm:inline-flex">
                <Plus className="h-4 w-4" aria-hidden /> New order
              </Link>
            )}
            <span
              title={`${session.full_name} · ${roleLabel(session.role)}`}
              className="flex h-9 w-9 items-center justify-center rounded-full bg-brand-navy text-[12px] font-semibold text-white"
            >
              {initials}
            </span>
          </div>
        </header>

        {session.workspace_code === "DEMO" && (
          <div className="no-print flex flex-wrap items-center justify-between gap-2 border-b border-teal-200 bg-teal-50 px-4 py-2 text-sm text-teal-900 sm:px-6">
            <span>
              <strong>Demo workspace.</strong> Sample data, rebuilt every night. Changes here reach no real customer or
              Tally.
            </span>
            <Link href="/sandbox" className="font-semibold underline hover:text-brand-navy">
              Switch person
            </Link>
          </div>
        )}

        <main className={`min-w-0 flex-1 px-3 py-5 sm:px-8 sm:py-7 ${tabItems.length ? "pb-24 lg:pb-7" : ""}`}>
          <div className="mb-5 flex flex-wrap items-end justify-between gap-3">
            <div className="min-w-0">
              <h1 className="text-2xl font-bold tracking-tight text-slate-900">{title}</h1>
              {subtitle && <p className="mt-1 text-sm text-slate-500">{subtitle}</p>}
            </div>
            {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
          </div>
          {children}
        </main>
      </div>

      {tabItems.length > 0 && (
        <nav
          aria-label="Quick"
          className="no-print fixed inset-x-0 bottom-0 z-30 grid border-t border-slate-200 bg-white pb-[max(env(safe-area-inset-bottom),8px)] pt-1.5 lg:hidden"
          style={{ gridTemplateColumns: `repeat(${tabItems.length + 1}, minmax(0, 1fr))` }}
        >
          {tabItems.map((item) => {
            const Icon = item.icon;
            const active = isActive(item.href);
            return (
              <Link
                key={item.href + item.label}
                href={item.href}
                aria-current={active ? "page" : undefined}
                className={`flex flex-col items-center gap-0.5 py-1.5 text-[11px] ${active ? "font-semibold text-teal-700" : "text-slate-500"}`}
              >
                <Icon className="h-5 w-5" aria-hidden />
                <span className="max-w-full truncate px-1">{item.label}</span>
              </Link>
            );
          })}
          <button
            onClick={() => setSidebarOpen(true)}
            className="flex flex-col items-center gap-0.5 py-1.5 text-[11px] text-slate-500"
          >
            <MoreHorizontal className="h-5 w-5" aria-hidden />
            <span>More</span>
          </button>
        </nav>
      )}
      <CommandPalette pages={navItems.map((i) => ({ href: i.href, label: i.label }))} />
    </div>
  );
}

const ROLE_LABELS: Record<string, string> = {
  ADMIN: "Admin",
  SALES_MGR: "Sales manager",
  ACCOUNTANT: "Accountant",
  FIELD_REP: "Field rep",
  DELIVERY_EXEC: "Delivery",
  WAREHOUSE: "Warehouse",
  SUPER_ADMIN: "Super admin",
  PLATFORM_ADMIN: "Platform admin",
  PLATFORM_SUPPORT: "Platform support",
  PLATFORM_SALES: "Platform sales",
};

function roleLabel(role: string) {
  return ROLE_LABELS[role] || role;
}
