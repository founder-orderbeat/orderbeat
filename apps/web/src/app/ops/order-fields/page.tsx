"use client";

import { useCallback, useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { Trash2 } from "lucide-react";
import { AppShell } from "@/components/AppShell";
import { LoadErrorBanner } from "@/components/LoadErrorBanner";
import { Section } from "@/components/field/common";
import { Field, SelectField } from "@/components/ui/Field";
import { useAuth } from "@/lib/auth-context";
import { apiFetch } from "@/lib/api";
import type { OrderField } from "@/lib/orderFields";

const KINDS: [string, string][] = [["TEXT", "Text"], ["NUMBER", "Number"], ["DATE", "Date"], ["YESNO", "Yes or no"], ["LIST", "Choose from a list"]];

type Draft = OrderField & { key: number; optionText: string };

/** The fields a company adds to its orders. */
export default function OrderFieldsPage() {
  const router = useRouter();
  const { session, loading } = useAuth();
  const token = session?.access_token;
  const [fields, setFields] = useState<Draft[] | null>(null);
  const [loadError, setLoadError] = useState("");
  const [message, setMessage] = useState<{ text: string; bad?: boolean } | null>(null);
  const [busy, setBusy] = useState(false);
  const [inTally, setInTally] = useState<{ name: string; samples: string[] }[]>([]);

  const show = (list: OrderField[]) => setFields(list.map((f, i) => ({ ...f, key: i, optionText: f.options.join(", ") })));

  const load = useCallback(async () => {
    if (!token) return;
    try {
      const r = await apiFetch<{ fields: OrderField[]; tally_fields?: { name: string; samples: string[] }[] }>("/v1/order-fields", {}, token);
      show(r.fields);
      setInTally(r.tally_fields || []);
      setLoadError("");
    } catch (e) {
      setLoadError(e instanceof Error ? e.message : "Could not load the order fields.");
    }
  }, [token]);

  useEffect(() => {
    if (loading) return;
    if (!session) router.replace("/");
    else if (session.role !== "ADMIN") router.replace("/ops");
    else void load();
  }, [loading, session, router, load]);

  const set = (key: number, patch: Partial<Draft>) => setFields((fs) => (fs || []).map((f) => (f.key === key ? { ...f, ...patch } : f)));

  const save = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!fields) return;
    setBusy(true);
    setMessage(null);
    try {
      const body = fields.map(({ key: _key, optionText, ...f }) => ({ ...f, options: f.kind === "LIST" ? optionText.split(",") : [] }));
      show((await apiFetch<{ fields: OrderField[] }>("/v1/order-fields", { method: "PUT", body: JSON.stringify({ fields: body }) }, token)).fields);
      setMessage({ text: "Saved." });
    } catch (err) {
      setMessage({ text: err instanceof Error ? err.message : "Could not save", bad: true });
    } finally {
      setBusy(false);
    }
  };

  const findInTally = async () => {
    try {
      await apiFetch("/v1/tally/fields/discover", { method: "POST" }, token);
      setMessage({ text: "Looking in Tally. Save your changes, then open this page again in a minute or two." });
    } catch (err) {
      setMessage({ text: err instanceof Error ? err.message : "Could not look in Tally", bad: true });
    }
  };

  const add = () =>
    setFields((fs) => [
      ...(fs || []),
      { key: Date.now(), id: "", label: "", kind: "TEXT", options: [], optionText: "", required: false, office_only: false, on_print: true, rule_op: "", rule_value: "", rule_action: "APPROVAL", tally_name: "", tally_mode: "OFF", applies_to: "ORDER" },
    ]);

  return (
    <AppShell title="Order fields" subtitle="Extra details to fill in on orders, their items, invoices and payments">
      <LoadErrorBanner message={loadError} onRetry={() => void load()} />
      <div aria-live="polite">
        {message && (
          <p className={`mb-4 rounded-xl border px-4 py-2.5 text-sm ${message.bad ? "border-rose-300 bg-rose-50 text-rose-800" : "border-emerald-300 bg-emerald-50 text-emerald-900"}`}>{message.text}</p>
        )}
      </div>
      {fields && (
        <form onSubmit={save} className="max-w-3xl space-y-4">
          {fields.length === 0 && <p className="text-sm text-slate-600">No extra fields yet. Add one, such as “Vehicle no.” or “Payment terms”.</p>}
          {fields.map((f) => (
            <Section key={f.key} title={f.label || "New field"}>
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label="Name" value={f.label} maxLength={60} required onChange={(v) => set(f.key, { label: v })} />
                <SelectField label="Type" value={f.kind} disabled={Boolean(f.id)} options={KINDS} onChange={(v) => set(f.key, { kind: v, rule_op: "" })} />
                <SelectField
                  label="Filled in on"
                  value={f.applies_to || "ORDER"}
                  disabled={Boolean(f.id)}
                  options={[["ORDER", "The whole order"], ["LINE", "Each item in the order"], ["INVOICE", "Invoices"], ["PAYMENT", "Payments"]]}
                  onChange={(v) => set(f.key, { applies_to: v as Draft["applies_to"], ...(v === "PAYMENT" || v === "INVOICE" ? { rule_op: "" } : {}), ...(v === "LINE" || v === "PAYMENT" ? { tally_mode: "OFF" } : {}) })}
                  hint={f.id ? "Fixed once saved" : undefined}
                />
                {f.kind === "LIST" && <Field label="Choices" className="sm:col-span-2" value={f.optionText} onChange={(v) => set(f.key, { optionText: v })} hint="Separate them with commas" />}
              </div>
              <div className="flex flex-wrap gap-x-5 gap-y-2 text-sm text-slate-800">
                <label className="flex items-center gap-2"><input type="checkbox" checked={f.required} onChange={(e) => set(f.key, { required: e.target.checked })} /> Must be filled in</label>
                <label className="flex items-center gap-2"><input type="checkbox" checked={f.office_only} onChange={(e) => set(f.key, { office_only: e.target.checked })} /> Hide from salespeople</label>
                <label className="flex items-center gap-2"><input type="checkbox" checked={f.on_print} onChange={(e) => set(f.key, { on_print: e.target.checked })} /> Print it</label>
              </div>
              {f.applies_to !== "PAYMENT" && f.applies_to !== "INVOICE" && <div className="grid items-end gap-4 sm:grid-cols-3">
                <SelectField
                  label="Hold the order back?"
                  value={f.rule_op}
                  options={[["", "Never"], ["IS", "When it is…"], ...(f.kind === "NUMBER" ? ([["ABOVE", "When it is above…"]] as [string, string][]) : [])]}
                  onChange={(v) => set(f.key, { rule_op: v })}
                />
                {f.rule_op && <Field label="Value" value={f.rule_value} maxLength={60} required onChange={(v) => set(f.key, { rule_value: v })} hint={f.kind === "YESNO" ? "Yes or No" : f.kind === "DATE" ? "Like 2026-12-31" : undefined} />}
                {f.rule_op && <SelectField label="Then" value={f.rule_action} options={[["APPROVAL", "Send for approval"], ["BLOCK", "Do not allow it"]]} onChange={(v) => set(f.key, { rule_action: v })} />}
              </div>}
              {["ORDER", "INVOICE"].includes(f.applies_to || "ORDER") && <div className="grid items-end gap-4 sm:grid-cols-3">
                <SelectField
                  label="Keep in Tally too?"
                  value={f.tally_mode}
                  options={[["OFF", "No"], ["FROM_TALLY", "Read it from Tally"], ["TO_TALLY", "Send it to Tally"], ["BOTH", "Both ways"]]}
                  onChange={(v) => set(f.key, { tally_mode: v })}
                />
                {f.tally_mode !== "OFF" && <Field label="Field name in Tally" value={f.tally_name} maxLength={60} required list="tally-order-fields" onChange={(v) => set(f.key, { tally_name: v })} />}
                {f.tally_mode !== "OFF" && <button type="button" onClick={() => void findInTally()} className="btn-secondary h-10 rounded-lg px-4 text-sm">Find fields in Tally</button>}
              </div>}
              <button type="button" onClick={() => setFields(fields.filter((x) => x.key !== f.key))} className="inline-flex items-center gap-1 text-sm font-medium text-rose-700">
                <Trash2 className="h-4 w-4" /> Remove field
              </button>
            </Section>
          ))}
          <datalist id="tally-order-fields">
            {inTally.map((t) => <option key={t.name} value={t.name}>{t.samples.join(", ")}</option>)}
          </datalist>
          <div className="flex gap-2">
            <button type="button" onClick={add} disabled={fields.length >= 20} className="btn-secondary h-10 rounded-lg px-4 text-sm">Add field</button>
            <button type="submit" disabled={busy} className="btn-primary h-10 rounded-lg px-5 text-sm">{busy ? "Saving…" : "Save"}</button>
          </div>
        </form>
      )}
    </AppShell>
  );
}
