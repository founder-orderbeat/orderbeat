"use client";

import { useCallback, useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { AppShell } from "@/components/AppShell";
import { AiCopilotTab } from "@/components/ops/SyncAndAiTabs";
import { useAuth } from "@/lib/auth-context";
import { apiFetch } from "@/lib/api";

export default function OpsAiPage() {
  const router = useRouter();
  const { session, loading } = useAuth();
  const [credits, setCredits] = useState(0);
  const [proposals, setProposals] = useState<
    { id: string; proposal_type: string; workflow_state: string; source_prompt: string; confidence_score: number }[]
  >([]);
  const [toast, setToast] = useState("");

  const showToast = useCallback((m: string) => {
    setToast(m);
    setTimeout(() => setToast((cur) => (cur === m ? "" : cur)), 3600);
  }, []);

  const load = useCallback(async () => {
    if (!session) return;
    const tk = session.access_token;
    // Credit balance: admins and sales managers. Draft proposals to approve: the office
    // or people with Tally sync access. Others just use the assistant.
    const seesCredits = session.role === "ADMIN" || session.role === "SALES_MGR";
    const seesProposals = ["ADMIN", "SALES_MGR", "ACCOUNTANT"].includes(session.role) || session.can_manage_sync;
    const [ai, pp] = await Promise.allSettled([
      seesCredits ? apiFetch<{ ai_credit_balance: number }>("/v1/ai/usage", {}, tk) : Promise.reject(new Error("skip")),
      seesProposals ? apiFetch<{ items: typeof proposals }>("/v1/ai/proposals", {}, tk) : Promise.resolve({ items: [] as typeof proposals }),
    ]);
    if (ai.status === "fulfilled") setCredits(ai.value.ai_credit_balance);
    if (pp.status === "fulfilled") setProposals(pp.value.items || []);
  }, [session]);

  useEffect(() => {
    if (!loading && !session) router.replace("/");
    else void load();
  }, [loading, session, router, load]);

  return (
    <AppShell
      title="AI assistant"
      subtitle={
        "Read orders and payments from messages, growth tips and charts" +
        (session?.role === "ADMIN" || session?.role === "SALES_MGR" ? ` · AI credits left: ${credits}` : "")
      }
    >
      {session && (
        <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
          <AiCopilotTab
            token={session.access_token}
            proposals={proposals}
            onRefresh={() => void load()}
            onToast={showToast}
          />
        </div>
      )}
      {toast && (
        <div className="fixed right-5 bottom-5 z-50 rounded-xl border border-teal-400 bg-brand-navy px-4 py-2.5 text-xs font-semibold text-white shadow-lg">
          {toast}
        </div>
      )}
    </AppShell>
  );
}
