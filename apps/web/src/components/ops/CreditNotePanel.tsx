"use client";

import { useEffect, useRef, useState } from "react";
import { apiFetch, fmtINR, VoucherDetail } from "@/lib/api";
import { SidePanel, PanelForm } from "@/components/ui/SidePanel";

/** Takes back all or part of an invoice made in OrderBeat. */
export function CreditNotePanel({ token, invoiceId, onClose, onDone }: {
  token: string;
  invoiceId: string;
  onClose: () => void;
  onDone: (message: string) => void;
}) {
  const [inv, setInv] = useState<VoucherDetail | null>(null);
  const [qty, setQty] = useState<Record<number, string>>({});
  const [reason, setReason] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const requestId = useRef(`${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`);

  // Free goods cannot be told apart here; a line's qty is what was charged.
  const left = (l: VoucherDetail["lines"][number]) => Math.round((l.qty - l.billed_qty) * 10000) / 10000;

  useEffect(() => {
    apiFetch<VoucherDetail>(`/v1/vouchers/${invoiceId}`, {}, token)
      .then(setInv)
      .catch((e) => setError(e instanceof Error ? e.message : "Could not load the invoice"));
  }, [invoiceId, token]);

  const lines = (inv?.lines || []).filter((l) => left(l) > 0);
  const amount = (l: VoucherDetail["lines"][number]) => Number(qty[l.line_no]) || 0;
  const bad = (l: VoucherDetail["lines"][number]) => amount(l) < 0 || amount(l) > left(l) + 1e-4;
  const total = lines.reduce((s, l) => s + (l.qty > 0 ? (l.line_total * amount(l)) / l.qty : 0), 0);
  const ready = lines.some((l) => amount(l) > 0) && !lines.some(bad) && reason.trim() !== "";

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!ready || busy) return;
    setBusy(true);
    setError("");
    try {
      const r = await apiFetch<{ credit_note_number: string; net_amount: number }>(
        `/v1/invoices/${invoiceId}/credit-note`,
        {
          method: "POST",
          body: JSON.stringify({
            request_id: requestId.current,
            reason: reason.trim(),
            lines: lines.filter((l) => amount(l) > 0).map((l) => ({ line_no: l.line_no, qty: amount(l) })),
          }),
        },
        token
      );
      onDone(`Credit note ${r.credit_note_number} made · ${fmtINR(r.net_amount)}`);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not make the credit note");
      setBusy(false);
    }
  };

  return (
    <SidePanel title="Make credit note" subtitle={inv ? `${inv.voucher_number} · ${inv.party_name}` : "Loading…"} onClose={onClose}>
      <PanelForm onCancel={onClose} error={error} submitLabel={busy ? "Making…" : "Make credit note"} submitDisabled={!ready || busy} onSubmit={submit}>
        {inv && lines.length === 0 && <p className="text-sm text-slate-600">All of this invoice has been taken back.</p>}
        <ul className="divide-y divide-slate-100 rounded-xl border border-slate-200">
          {lines.map((l) => (
            <li key={l.line_no} className="flex flex-wrap items-center gap-3 p-3">
              <div className="min-w-0 flex-1 basis-40 text-sm font-semibold text-slate-900">{l.item_name}</div>
              <label className="flex items-center gap-2 text-sm text-slate-600">
                <input
                  type="number"
                  min={0}
                  max={left(l)}
                  step="any"
                  placeholder="0"
                  aria-label={`Take back ${l.item_name}`}
                  aria-invalid={bad(l) || undefined}
                  value={qty[l.line_no] ?? ""}
                  onChange={(e) => setQty((q) => ({ ...q, [l.line_no]: e.target.value }))}
                  className="w-24"
                />
                of {left(l)} {l.base_unit}
              </label>
            </li>
          ))}
        </ul>
        <label className="block text-sm font-medium text-slate-700">
          Reason
          <input value={reason} maxLength={200} onChange={(e) => setReason(e.target.value)} className="mt-1 w-full" />
        </label>
        <p className="flex justify-between text-base font-semibold text-slate-900">
          <span>Total with GST</span>
          <span className="tabular-nums">{fmtINR(total)}</span>
        </p>
      </PanelForm>
    </SidePanel>
  );
}
