"use client";

import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { ArrowRight, Calculator, Crown, Smartphone, Truck, Users } from "lucide-react";
import { apiFetch } from "@/lib/api";
import { useAuth } from "@/lib/auth-context";

interface DemoInfo {
  enabled: boolean;
  company_name?: string;
  workspace_code?: string;
  resets?: string;
  users?: { user_id: string; full_name: string; role: string; description: string }[];
}

const ROLE_LABEL: Record<string, string> = {
  ADMIN: "Owner / Admin",
  SALES_MGR: "Sales manager",
  ACCOUNTANT: "Accountant",
  FIELD_REP: "Field rep",
  DELIVERY_EXEC: "Delivery",
};

const ROLE_ICON: Record<string, typeof Crown> = {
  ADMIN: Crown,
  SALES_MGR: Users,
  ACCOUNTANT: Calculator,
  FIELD_REP: Smartphone,
  DELIVERY_EXEC: Truck,
};

// DemoUsers lists the sample users of the demo workspace; one click signs in.
export function DemoUsers() {
  const router = useRouter();
  const { session, signInDemo } = useAuth();
  const [info, setInfo] = useState<DemoInfo | null>(null);
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");

  useEffect(() => {
    apiFetch<DemoInfo>("/v1/public/demo")
      .then(setInfo)
      .catch(() => setInfo({ enabled: false }));
  }, []);

  async function enter(userId: string) {
    setBusy(userId);
    setError("");
    try {
      await signInDemo(userId);
      router.push("/ops");
    } catch (e) {
      setError(e instanceof Error ? e.message : "Could not open the demo");
      setBusy("");
    }
  }

  if (!info) {
    return <div className="rounded-2xl border border-slate-200 bg-white p-5 text-xs text-slate-500">Loading demo…</div>;
  }
  if (!info.enabled) {
    return (
      <div className="rounded-2xl border border-slate-200 bg-white p-5 text-sm text-slate-600">
        The demo workspace is not open right now. Ask us for a walkthrough and we will set one up for you.
      </div>
    );
  }
  const signedInElsewhere = session && session.workspace_code !== info.workspace_code;

  return (
    <div className="rounded-2xl border border-teal-200 bg-white p-5 shadow-xs">
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <h2 className="text-base font-bold text-brand-navy">{info.company_name}</h2>
        <span className="text-xs text-slate-500">Sample data · {info.resets}</span>
      </div>
      <p className="mt-1 text-sm text-slate-600">
        A distributor with customers, items, a month of orders, invoices and payments. Pick a person to see OrderBeat
        through their eyes. No code is needed, and nothing you do here reaches Tally or a real customer.
      </p>
      {signedInElsewhere && (
        <p className="mt-2 rounded-lg bg-amber-50 px-3 py-2 text-xs text-amber-800">
          Opening the demo signs you out of {session.workspace_code} in this browser.
        </p>
      )}
      <div className="mt-4 grid gap-3 sm:grid-cols-2">
        {(info.users || []).map((u) => {
          const Icon = ROLE_ICON[u.role] || Users;
          return (
            <button
              key={u.user_id}
              onClick={() => void enter(u.user_id)}
              disabled={!!busy}
              className="group flex items-start gap-3 rounded-xl border border-slate-200 bg-slate-50/70 p-4 text-left transition hover:border-teal-300 hover:bg-teal-50 disabled:opacity-60"
            >
              <Icon className="mt-0.5 h-5 w-5 shrink-0 text-teal-700" />
              <span className="min-w-0 flex-1">
                <span className="flex items-center justify-between gap-2">
                  <span className="text-sm font-bold text-brand-navy">{u.full_name}</span>
                  <span className="rounded bg-slate-200 px-2 py-0.5 text-[12px] font-semibold text-slate-700">
                    {ROLE_LABEL[u.role] || u.role}
                  </span>
                </span>
                <span className="mt-1 block text-xs text-slate-600">{u.description}</span>
                <span className="mt-2 inline-flex items-center gap-1 text-xs font-semibold text-teal-700">
                  {busy === u.user_id ? "Opening…" : "Open as " + u.full_name.split(" ")[0]}
                  <ArrowRight className="h-3.5 w-3.5 transition group-hover:translate-x-0.5" />
                </span>
              </span>
            </button>
          );
        })}
      </div>
      {error && <p className="mt-3 text-xs text-rose-700">{error}</p>}
      <p className="mt-4 text-xs text-slate-500">
        Field reps and delivery staff normally use the phone app; in the browser you see the same data on the web
        screens.
      </p>
    </div>
  );
}
