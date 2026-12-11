"use client";

import { useState } from "react";
import { API_BASE_URL, apiFetch, VoucherDetail } from "@/lib/api";
import { Einvoice, qrPath } from "@/lib/einvoice";
import { Field, SelectField } from "@/components/ui/Field";

/** The signed code that must be on a printed e-invoice. */
export function EinvoiceQR({ e, className }: { e: Einvoice; className?: string }) {
  if (!e.qr_size || !e.qr_bits) return null;
  const n = e.qr_size;
  return (
    <svg viewBox={`-4 -4 ${n + 8} ${n + 8}`} className={className} role="img" aria-label="Signed e-invoice code" shapeRendering="crispEdges">
      <rect x={-4} y={-4} width={n + 8} height={n + 8} fill="#fff" />
      <path d={qrPath(n, e.qr_bits)} fill="#000" />
    </svg>
  );
}

const MODES: [string, string][] = [["1", "Road"], ["2", "Rail"], ["3", "Air"], ["4", "Ship"]];
const REASONS: [string, string][] = [["2", "Entry mistake"], ["1", "Duplicate"], ["3", "Order cancelled"], ["4", "Other"]];

/** Gets an IRN and an e-way bill for an invoice made here. */
export function EinvoicePanel({ token, voucher, onChanged }: { token: string; voucher: VoucherDetail; onChanged: () => void }) {
  const e = voucher.einvoice;
  const active = e?.status === "ACTIVE" ? e : null;
  const [open, setOpen] = useState<"" | "ewb" | "cancel">("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [ewb, setEwb] = useState({ mode: "1", vehicle: "", transporter_id: "", transporter_name: "", distance: "", doc_no: "", doc_date: "" });
  const [cancel, setCancel] = useState({ reason: "2", remarks: "", ewb_cancelled: false });

  const run = async (work: () => Promise<unknown>) => {
    setBusy(true);
    setError("");
    try {
      await work();
      setOpen("");
      onChanged();
    } catch (err) {
      setError(err instanceof Error && err.message ? err.message : "That did not work");
    } finally {
      setBusy(false);
    }
  };
  const post = (what: string, body?: unknown) => run(() => apiFetch(`/v1/invoices/${voucher.id}/${what}`, { method: "POST", body: JSON.stringify(body ?? {}) }, token));

  const download = () =>
    run(async () => {
      const res = await fetch(`${API_BASE_URL}/v1/invoices/${voucher.id}/einvoice-file`, { headers: { Authorization: `Bearer ${token}` } });
      if (!res.ok) throw new Error(((await res.json()) as { error?: string }).error);
      const url = URL.createObjectURL(await res.blob());
      const a = document.createElement("a");
      a.href = url;
      a.download = `einvoice-${voucher.voucher_number.replaceAll("/", "-")}.json`;
      a.click();
      URL.revokeObjectURL(url);
    });

  const small = "btn-secondary h-9 rounded-lg px-3 text-xs";
  return (
    <section aria-labelledby="einv-h" className="rounded-xl border border-slate-200 p-3">
      <h4 id="einv-h" className="mb-1.5 font-bold text-brand-navy">E-invoice</h4>
      {e && (
        <div className="space-y-1 text-slate-700">
          <p>
            {e.status === "ACTIVE" ? "IRN" : "Cancelled IRN"}
            {e.test && <strong className="text-amber-800"> (test only, not valid)</strong>}: <span className="font-mono break-all">{e.irn}</span>
          </p>
          {e.ack_no && <p>Acknowledgement {e.ack_no}, {e.ack_date}</p>}
          {e.ewb_no && <p>E-way bill <strong>{e.ewb_no}</strong>{e.ewb_valid_till ? `, valid till ${e.ewb_valid_till}` : ""}</p>}
        </div>
      )}
      <div aria-live="polite">{error && <p className="mt-2 rounded-lg border border-rose-300 bg-rose-50 p-2 text-rose-800">{error}</p>}</div>
      <div className="mt-2 flex flex-wrap gap-2">
        {(!active || active.test) && (e?.status !== "CANCELLED" || e.test) && (
          <>
            {!active && <button type="button" disabled={busy} onClick={() => void post("irn")} className="btn-primary h-9 rounded-lg px-3 text-xs">{busy ? "Please wait…" : "Get IRN"}</button>}
            {active?.test && <button type="button" disabled={busy} onClick={() => void post("irn")} className={small}>Get real IRN</button>}
            <button type="button" disabled={busy} onClick={() => void download()} className={small}>Download file for GST portal</button>
          </>
        )}
        {active && !active.ewb_no && voucher.voucher_type === "SALES_INVOICE" && open !== "ewb" && <button type="button" disabled={busy} onClick={() => setOpen("ewb")} className={small}>Make e-way bill</button>}
        {active?.can_cancel && open !== "cancel" && <button type="button" disabled={busy} onClick={() => setOpen("cancel")} className={small}>Cancel IRN</button>}
      </div>
      {open === "ewb" && (
        <form className="mt-3 grid gap-3 sm:grid-cols-2" onSubmit={(ev) => { ev.preventDefault(); void post("eway-bill", { ...ewb, distance: Number(ewb.distance) || 0 }); }}>
          <SelectField label="Sent by" value={ewb.mode} options={MODES} onChange={(v) => setEwb({ ...ewb, mode: v })} />
          <Field label="Vehicle number" value={ewb.vehicle} maxLength={20} onChange={(v) => setEwb({ ...ewb, vehicle: v })} />
          <Field label="Distance" suffix="km" inputMode="numeric" value={ewb.distance} onChange={(v) => setEwb({ ...ewb, distance: v.replace(/\D/g, "") })} hint="Blank: the portal works it out" />
          <Field label="Transporter's GSTIN or ID" value={ewb.transporter_id} maxLength={15} onChange={(v) => setEwb({ ...ewb, transporter_id: v })} />
          <Field label="Transporter's name" value={ewb.transporter_name} maxLength={100} onChange={(v) => setEwb({ ...ewb, transporter_name: v })} />
          <Field label="LR or document number" value={ewb.doc_no} maxLength={15} required={ewb.mode !== "1"} onChange={(v) => setEwb({ ...ewb, doc_no: v })} />
          <Field label="Document date" type="date" value={ewb.doc_date} onChange={(v) => setEwb({ ...ewb, doc_date: v })} />
          <div className="flex gap-2 sm:col-span-2">
            <button type="submit" disabled={busy} className="btn-primary h-9 rounded-lg px-3 text-xs">{busy ? "Please wait…" : "Make e-way bill"}</button>
            <button type="button" onClick={() => setOpen("")} className={small}>Back</button>
          </div>
        </form>
      )}
      {open === "cancel" && (
        <form className="mt-3 grid gap-3 sm:grid-cols-2" onSubmit={(ev) => { ev.preventDefault(); void post("irn-cancel", cancel); }}>
          <SelectField label="Why?" value={cancel.reason} options={REASONS} onChange={(v) => setCancel({ ...cancel, reason: v })} />
          <Field label="Note" value={cancel.remarks} maxLength={100} onChange={(v) => setCancel({ ...cancel, remarks: v })} />
          {active?.ewb_no && (
            <label className="flex items-start gap-2 sm:col-span-2">
              <input type="checkbox" className="mt-0.5" required checked={cancel.ewb_cancelled} onChange={(ev) => setCancel({ ...cancel, ewb_cancelled: ev.target.checked })} />
              I have cancelled e-way bill {active.ewb_no} on the e-way bill portal
            </label>
          )}
          <p className="text-slate-600 sm:col-span-2">This invoice number can never get an IRN again.</p>
          <div className="flex gap-2 sm:col-span-2">
            <button type="submit" disabled={busy} className="btn-primary h-9 rounded-lg px-3 text-xs">{busy ? "Please wait…" : "Cancel IRN"}</button>
            <button type="button" onClick={() => setOpen("")} className={small}>Back</button>
          </div>
        </form>
      )}
    </section>
  );
}
