"use client";

import { useCallback, useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { AppShell } from "@/components/AppShell";
import { LoadErrorBanner } from "@/components/LoadErrorBanner";
import { Section } from "@/components/field/common";
import { Field } from "@/components/ui/Field";
import { EinvoiceSettingsSection } from "@/components/ops/EinvoiceSettingsSection";
import { LedgerMapSection } from "@/components/ops/LedgerMapSection";
import { useAuth } from "@/lib/auth-context";
import { apiFetch } from "@/lib/api";
import type { Invoicing } from "@/lib/invoicing";

const ABOUT: Record<string, string> = {
  TALLY: "Orders go to Tally and you make the invoice there, as before.",
  ORDERBEAT: "You make the invoice here from the order. It goes to Tally by itself.",
};

export default function InvoicingPage() {
  const router = useRouter();
  const { session, loading } = useAuth();
  const token = session?.access_token;
  const [data, setData] = useState<Invoicing | null>(null);
  const [loadError, setLoadError] = useState("");
  const [message, setMessage] = useState<{ text: string; bad?: boolean } | null>(null);
  const [busy, setBusy] = useState(false);

  const load = useCallback(async () => {
    if (!token) return;
    try {
      setData(await apiFetch<Invoicing>("/v1/invoicing", {}, token));
      setLoadError("");
    } catch (e) {
      setLoadError(e instanceof Error ? e.message : "Could not load the invoice settings.");
    }
  }, [token]);

  useEffect(() => {
    if (loading) return;
    if (!session) router.replace("/");
    else if (session.role !== "ADMIN") router.replace("/ops");
    else void load();
  }, [loading, session, router, load]);

  const save = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!data) return;
    setBusy(true);
    setMessage(null);
    try {
      const { place, prefix, tally_type, credit_note_type, direct, track_batches, default_godown } = data;
      setData(await apiFetch<Invoicing>("/v1/invoicing", { method: "PUT", body: JSON.stringify({ place, prefix, tally_type, credit_note_type, direct, track_batches, default_godown }) }, token));
      setMessage({ text: "Saved." });
    } catch (err) {
      setMessage({ text: err instanceof Error ? err.message : "Could not save", bad: true });
    } finally {
      setBusy(false);
    }
  };

  const here = data?.place === "ORDERBEAT";
  return (
    <AppShell title="Invoices" subtitle="Choose where your sales invoices are made">
      <LoadErrorBanner message={loadError} onRetry={() => void load()} />
      <div aria-live="polite">
        {message && (
          <p className={`mb-4 rounded-xl border px-4 py-2.5 text-sm ${message.bad ? "border-rose-300 bg-rose-50 text-rose-800" : "border-emerald-300 bg-emerald-50 text-emerald-900"}`}>
            {message.text}
          </p>
        )}
      </div>
      {data && (
        <form onSubmit={save} className="max-w-2xl space-y-4">
          <Section title="Where are invoices made?">
            <fieldset className="space-y-2">
              <legend className="sr-only">Where are invoices made?</legend>
              {data.places.map((p) => (
                <label key={p.key} className="flex cursor-pointer gap-3 rounded-xl border border-slate-200 p-3 has-checked:border-teal-600 has-checked:bg-teal-50/50">
                  <input type="radio" name="place" className="mt-1" checked={data.place === p.key} onChange={() => setData({ ...data, place: p.key })} />
                  <span>
                    <span className="block text-sm font-semibold text-slate-900">{p.label}</span>
                    <span className="block text-sm text-slate-600">{ABOUT[p.key]}</span>
                  </span>
                </label>
              ))}
            </fieldset>
          </Section>
          {here && (
            <Section title="Invoices made in OrderBeat">
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label="Number prefix" value={data.prefix} maxLength={4} onChange={(v) => setData({ ...data, prefix: v.toUpperCase() })} hint={`Numbers look like ${data.prefix || "OB"}${data.next_number.slice(data.next_number.indexOf("/"))}`} />
                <Field label="Voucher type in Tally" value={data.tally_type} maxLength={60} onChange={(v) => setData({ ...data, tally_type: v })} hint="Must match the name in Tally exactly" />
                <Field label="Credit note type in Tally" value={data.credit_note_type} maxLength={60} onChange={(v) => setData({ ...data, credit_note_type: v })} hint="Must match the name in Tally exactly" />
              </div>
              <label className="flex items-start gap-2 text-sm text-slate-800">
                <input type="checkbox" className="mt-1" checked={data.direct} onChange={(e) => setData({ ...data, direct: e.target.checked })} />
                <span>
                  Salespeople may make invoices
                  <span className="block text-xs text-slate-500">For their own orders. Anything over a credit or discount limit still needs approval first.</span>
                </span>
              </label>
              <label className="flex items-start gap-2 text-sm text-slate-800">
                <input type="checkbox" className="mt-1" checked={data.track_batches} onChange={(e) => setData({ ...data, track_batches: e.target.checked })} />
                <span>
                  Choose godowns and batches
                  <span className="block text-xs text-slate-500">Reads each item&apos;s stock by godown and batch from Tally. Invoices take the batch that expires first unless you choose another.</span>
                </span>
              </label>
              <div className="sm:max-w-xs">
                <Field label="Godown you sell from" value={data.default_godown} maxLength={100} onChange={(v) => setData({ ...data, default_godown: v })} hint="As named in Tally. Blank means Main Location" />
              </div>
              <div className="rounded-xl bg-sky-50 p-3 text-sm text-sky-950">
                <p className="font-semibold">Before the first invoice, in Tally:</p>
                <ol className="mt-1 list-decimal space-y-0.5 pl-5">
                  <li>Create a voucher type named exactly “{data.tally_type}”, of type Sales, and one named “{data.credit_note_type}”, of type Credit Note.</li>
                  <li>Set the numbering of both to Manual and prevent duplicates. Otherwise Tally gives its own numbers, not the ones on your customers&apos; copies.</li>
                  <li>Stop billing OrderBeat&apos;s orders in Tally, so nothing is billed twice.</li>
                </ol>
              </div>
            </Section>
          )}
          <button type="submit" disabled={busy} className="btn-primary h-10 rounded-lg px-5 text-sm">{busy ? "Saving…" : "Save"}</button>
        </form>
      )}
      {data && token && <LedgerMapSection token={token} />}
      {data?.place === "ORDERBEAT" && token && <EinvoiceSettingsSection token={token} />}
    </AppShell>
  );
}
