"use client";

import { useEffect, useState } from "react";
import { Section } from "@/components/field/common";
import { Field, SelectField } from "@/components/ui/Field";
import { apiFetch } from "@/lib/api";
import type { EinvoiceSettings } from "@/lib/einvoice";

const MODES: [string, string][] = [["OFF", "Not connected"], ["TEST", "Connected, test only"], ["LIVE", "Connected, real invoices"]];

/** Connects the company's own GST provider account. */
export function EinvoiceSettingsSection({ token }: { token: string }) {
  const [data, setData] = useState<EinvoiceSettings | null>(null);
  const [secret, setSecret] = useState("");
  const [savedMode, setSavedMode] = useState("OFF");
  const [message, setMessage] = useState<{ text: string; bad?: boolean } | null>(null);
  const [busy, setBusy] = useState(false);

  const show = (d: EinvoiceSettings) => {
    setData(d);
    setSavedMode(d.mode);
  };
  useEffect(() => {
    apiFetch<EinvoiceSettings>("/v1/einvoice/settings", {}, token)
      .then(show)
      .catch((e) => setMessage({ text: e instanceof Error ? e.message : "Could not load the e-invoice settings.", bad: true }));
  }, [token]);

  const save = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!data) return;
    setBusy(true);
    setMessage(null);
    try {
      const { mode, seller_address, seller_place, seller_pincode } = data;
      show(await apiFetch<EinvoiceSettings>("/v1/einvoice/settings", { method: "PUT", body: JSON.stringify({ mode, seller_address, seller_place, seller_pincode, token: secret }) }, token));
      setSecret("");
      setMessage({ text: "Saved." });
    } catch (err) {
      setMessage({ text: err instanceof Error ? err.message : "Could not save", bad: true });
    } finally {
      setBusy(false);
    }
  };

  return (
    <form onSubmit={save} className="mt-4 max-w-2xl">
      <Section title="E-invoices and e-way bills" hint="For invoices made in OrderBeat to GST-registered customers.">
        <div aria-live="polite">
          {message && <p className={`rounded-xl border px-4 py-2.5 text-sm ${message.bad ? "border-rose-300 bg-rose-50 text-rose-800" : "border-emerald-300 bg-emerald-50 text-emerald-900"}`}>{message.text}</p>}
        </div>
        {data && (
          <>
            <p className="text-sm text-slate-700">
              To get IRNs here you need your own account with {data.provider}, a GST provider. Without one, open an invoice, download its file, and upload that to the government&apos;s e-invoice portal.
            </p>
            <p className="text-sm text-slate-700">Your GSTIN: <strong className="font-mono">{data.gstin || "not set"}</strong></p>
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label="Your address" className="sm:col-span-2" value={data.seller_address} maxLength={100} onChange={(v) => setData({ ...data, seller_address: v })} />
              <Field label="Town or city" value={data.seller_place} maxLength={50} onChange={(v) => setData({ ...data, seller_place: v })} />
              <Field label="PIN code" inputMode="numeric" value={data.seller_pincode} maxLength={6} onChange={(v) => setData({ ...data, seller_pincode: v })} />
              <SelectField label={`Connection to ${data.provider}`} value={data.mode} options={MODES} onChange={(v) => setData({ ...data, mode: v as EinvoiceSettings["mode"] })} />
              {data.mode !== "OFF" && (
                <Field
                  label={`${data.provider} token`}
                  type="password"
                  autoComplete="off"
                  value={secret}
                  required={!data.has_token || data.mode !== savedMode}
                  onChange={setSecret}
                  hint={data.has_token && data.mode === savedMode ? "Saved. Enter a new one only to replace it" : "Test and real accounts have different tokens"}
                />
              )}
            </div>
            <button type="submit" disabled={busy} className="btn-primary h-10 rounded-lg px-5 text-sm">{busy ? "Saving…" : "Save e-invoice settings"}</button>
          </>
        )}
      </Section>
    </form>
  );
}
