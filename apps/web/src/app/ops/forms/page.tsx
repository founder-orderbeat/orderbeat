"use client";

import { useCallback, useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { AppShell } from "@/components/AppShell";
import { useAuth } from "@/lib/auth-context";
import { apiFetch, Party } from "@/lib/api";

export default function OpsFormsPage() {
  const router = useRouter();
  const { session, loading } = useAuth();
  const [forms, setForms] = useState<any[]>([]);
  const [parties, setParties] = useState<Party[]>([]);
  const [title, setTitle] = useState("");
  const [description, setDescription] = useState("");
  const [fieldLabels, setFieldLabels] = useState("Stock on Shelf, Competitor Price, Display Clean?");
  const [activeForm, setActiveForm] = useState<any | null>(null);
  const [responses, setResponses] = useState<any[]>([]);
  const [partyId, setPartyId] = useState("");
  const [answers, setAnswers] = useState<Record<string, string>>({});
  const [toast, setToast] = useState("");

  const showToast = useCallback((m: string) => {
    setToast(m);
    setTimeout(() => setToast((cur) => (cur === m ? "" : cur)), 3600);
  }, []);

  const load = useCallback(async () => {
    if (!session) return;
    const [fm, pt] = await Promise.allSettled([
      apiFetch<{ items: any[] }>("/v1/forms", {}, session.access_token),
      apiFetch<{ items: Party[] }>("/v1/parties", {}, session.access_token),
    ]);
    if (fm.status === "fulfilled") setForms(fm.value.items || []);
    if (pt.status === "fulfilled") setParties(pt.value.items || []);
  }, [session]);

  const loadResponses = useCallback(
    async (formId: string) => {
      if (!session) return;
      try {
        const res = await apiFetch<{ items: any[] }>(`/v1/forms/${formId}/responses`, {}, session.access_token);
        setResponses(res.items || []);
      } catch {
        setResponses([]);
      }
    },
    [session]
  );

  useEffect(() => {
    if (!loading && !session) router.replace("/");
    else void load();
  }, [loading, session, router, load]);

  const canCreate = session?.role === "ADMIN" || session?.role === "SALES_MGR";

  return (
    <AppShell
      title="Custom Forms & Merchandising Surveys"
      subtitle="Build custom outlet checklists, competitor price surveys, and audit field submissions"
    >
      {session && (
        <div className="space-y-6">
          {canCreate && (
            <form
              onSubmit={async (e) => {
                e.preventDefault();
                if (!title.trim()) return;
                const fields = fieldLabels
                  .split(",")
                  .map((s) => s.trim())
                  .filter(Boolean)
                  .map((label, idx) => ({ key: `f_${idx + 1}`, label, type: "text" }));
                try {
                  await apiFetch(
                    "/v1/forms",
                    {
                      method: "POST",
                      body: JSON.stringify({ title: title.trim(), description: description.trim(), fields }),
                    },
                    session.access_token
                  );
                  setTitle("");
                  setDescription("");
                  showToast("Custom form created");
                  void load();
                } catch (err) {
                  showToast(err instanceof Error ? err.message : "Failed to create form");
                }
              }}
              className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs"
            >
              <h2 className="text-sm font-bold text-[#0f2744]">Create Survey / Merchandising Form</h2>
              <div className="mt-3 grid gap-3 sm:grid-cols-3">
                <input
                  value={title}
                  onChange={(e) => setTitle(e.target.value)}
                  placeholder="Form Title (e.g. Retail Shelf Audit) *"
                  required
                  className="rounded-lg border border-slate-300 px-3 py-2 text-xs"
                />
                <input
                  value={description}
                  onChange={(e) => setDescription(e.target.value)}
                  placeholder="Short description"
                  className="rounded-lg border border-slate-300 px-3 py-2 text-xs"
                />
                <input
                  value={fieldLabels}
                  onChange={(e) => setFieldLabels(e.target.value)}
                  placeholder="Comma-separated questions"
                  className="rounded-lg border border-slate-300 px-3 py-2 text-xs"
                />
              </div>
              <div className="mt-3 flex justify-end">
                <button
                  type="submit"
                  className="rounded-xl bg-[#0f2744] px-4 py-2 text-xs font-semibold text-white hover:bg-slate-800"
                >
                  + Create Form
                </button>
              </div>
            </form>
          )}

          <div className="grid gap-4 md:grid-cols-2">
            {forms.length === 0 ? (
              <div className="rounded-2xl border border-slate-200 bg-white p-6 text-xs text-slate-400">
                No custom forms yet.
              </div>
            ) : (
              forms.map((f) => (
                <div key={f.id} className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
                  <div className="flex items-start justify-between gap-2">
                    <div>
                      <h3 className="text-sm font-bold text-[#0f2744]">{f.title}</h3>
                      <p className="mt-0.5 text-xs text-slate-500">{f.description || "Custom field checklist"}</p>
                    </div>
                    <span className="rounded-full bg-slate-100 px-2.5 py-0.5 text-[11px] font-semibold text-slate-700">
                      {f.response_count} responses
                    </span>
                  </div>
                  <div className="mt-3 flex justify-end">
                    <button
                      type="button"
                      onClick={() => {
                        setActiveForm(f);
                        setAnswers({});
                        void loadResponses(f.id);
                      }}
                      className="rounded-lg bg-teal-700 px-3 py-1.5 text-xs font-semibold text-white hover:bg-teal-800"
                    >
                      Open Form &amp; Responses
                    </button>
                  </div>
                </div>
              ))
            )}
          </div>

          {activeForm && (
            <div className="rounded-2xl border border-teal-200 bg-white p-5 shadow-xs space-y-5">
              <div className="flex items-center justify-between">
                <h3 className="text-sm font-bold text-[#0f2744]">{activeForm.title}</h3>
                <button
                  type="button"
                  onClick={() => setActiveForm(null)}
                  className="rounded-lg border border-slate-200 px-2.5 py-1 text-xs text-slate-600"
                >
                  Close
                </button>
              </div>

              <form
                onSubmit={async (e) => {
                  e.preventDefault();
                  try {
                    await apiFetch(
                      `/v1/forms/${activeForm.id}/responses`,
                      { method: "POST", body: JSON.stringify({ party_id: partyId, answers }) },
                      session.access_token
                    );
                    setAnswers({});
                    showToast("Form response submitted");
                    void loadResponses(activeForm.id);
                    void load();
                  } catch (err) {
                    showToast(err instanceof Error ? err.message : "Failed to submit response");
                  }
                }}
                className="space-y-3 rounded-xl border border-slate-200 bg-slate-50 p-4"
              >
                <div className="text-xs font-bold text-slate-700">Submit New Response</div>
                <select
                  value={partyId}
                  onChange={(e) => setPartyId(e.target.value)}
                  className="w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs"
                >
                  <option value="">Optional Outlet / Party...</option>
                  {parties.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name} ({p.area_name})
                    </option>
                  ))}
                </select>
                <div className="grid gap-3 sm:grid-cols-3">
                  {(Array.isArray(activeForm.fields) ? activeForm.fields : []).map((fld: any) => (
                    <input
                      key={fld.key || fld.label}
                      value={answers[fld.label] || ""}
                      onChange={(e) => setAnswers((prev) => ({ ...prev, [fld.label]: e.target.value }))}
                      placeholder={fld.label}
                      className="rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs"
                    />
                  ))}
                </div>
                <button
                  type="submit"
                  className="rounded-lg bg-[#0f2744] px-4 py-2 text-xs font-semibold text-white hover:bg-slate-800"
                >
                  Submit Response
                </button>
              </form>

              <div>
                <h4 className="mb-2 text-xs font-bold text-slate-700">Submitted Responses ({responses.length})</h4>
                {responses.length === 0 ? (
                  <p className="text-xs text-slate-400">No responses submitted yet.</p>
                ) : (
                  <div className="space-y-2">
                    {responses.map((r) => (
                      <div key={r.id} className="rounded-xl border border-slate-200 bg-slate-50 p-3 text-xs">
                        <div className="flex justify-between">
                          <span className="font-semibold text-[#0f2744]">
                            {r.user_name} {r.party_name ? `· ${r.party_name}` : ""}
                          </span>
                          <span className="font-mono text-[10px] text-slate-400">
                            {String(r.submitted_at).slice(0, 19).replace("T", " ")}
                          </span>
                        </div>
                        <div className="mt-1 font-mono text-[11px] text-slate-700">
                          {JSON.stringify(r.answers)}
                        </div>
                      </div>
                    ))}
                  </div>
                )}
              </div>
            </div>
          )}
        </div>
      )}
      {toast && (
        <div className="fixed right-5 bottom-5 z-50 rounded-xl border border-teal-400 bg-[#0f2744] px-4 py-2.5 text-xs font-semibold text-white shadow-lg">
          {toast}
        </div>
      )}
    </AppShell>
  );
}
