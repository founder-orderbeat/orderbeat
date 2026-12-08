"use client";

import { useCallback, useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { AppShell } from "@/components/AppShell";
import { useAuth } from "@/lib/auth-context";
import { KPISection, PlanViewer, SubstituteSection, SuggestionReport } from "@/components/field/V1Sections";
import { DaySummarySection } from "@/components/field/V2Sections";
import {
  CoachingSection,
  DevicesAtRiskSection,
  LaunchSection,
  NoOrderSection,
  VisitChecksSection,
} from "@/components/field/V3Sections";

// Field team work only; customer, item and Tally tools live on those pages.
const TABS = [
  { key: "plans", label: "Plans & KPIs", roles: ["ADMIN", "SALES_MGR"] },
  { key: "day", label: "Day summary", roles: ["ADMIN", "SALES_MGR"] },
  { key: "coaching", label: "Coaching & visit checks", roles: ["ADMIN", "SALES_MGR"] },
  { key: "launches", label: "Launches", roles: ["ADMIN", "SALES_MGR"] },
  { key: "team", label: "Stand-ins", roles: ["ADMIN", "SALES_MGR"] },
  { key: "measure", label: "Suggestions report", roles: ["ADMIN", "SALES_MGR", "ACCOUNTANT"] },
] as const;

type TabKey = (typeof TABS)[number]["key"];

export default function FieldSalesPage() {
  const router = useRouter();
  const { session, loading } = useAuth();
  const [tab, setTab] = useState<TabKey>("plans");
  const [toast, setToast] = useState("");
  const showToast = useCallback((m: string) => {
    setToast(m);
    setTimeout(() => setToast((cur) => (cur === m ? "" : cur)), 3600);
  }, []);
  useEffect(() => {
    if (!loading && !session) router.replace("/");
  }, [loading, session, router]);
  if (!session) return null;
  const tabs = TABS.filter((t) => (t.roles as readonly string[]).includes(session.role));
  const props = { token: session.access_token, role: session.role, toast: showToast };
  return (
    <AppShell title="Field sales" subtitle="Reps' plans, KPIs, coaching, launches and stand-ins">
      <div className="space-y-4">
        <div className="flex flex-wrap gap-2">
          {tabs.map((t) => (
            <button
              key={t.key}
              onClick={() => setTab(t.key)}
              className={`rounded-full px-3 py-1.5 text-xs font-semibold ${tab === t.key ? "bg-brand-navy text-white" : "bg-slate-100 text-slate-700"}`}
            >
              {t.label}
            </button>
          ))}
        </div>
        {tab === "plans" && (
          <>
            <KPISection {...props} />
            <PlanViewer {...props} />
          </>
        )}
        {tab === "day" && <DaySummarySection {...props} />}
        {tab === "coaching" && (
          <>
            <CoachingSection {...props} />
            <VisitChecksSection {...props} />
            <NoOrderSection {...props} />
            <DevicesAtRiskSection {...props} />
          </>
        )}
        {tab === "launches" && <LaunchSection {...props} />}
        {tab === "team" && <SubstituteSection {...props} />}
        {tab === "measure" && <SuggestionReport {...props} />}
        {toast && <div className="fixed bottom-4 right-4 rounded-lg bg-brand-navy px-4 py-2 text-xs text-white shadow-lg">{toast}</div>}
      </div>
    </AppShell>
  );
}
