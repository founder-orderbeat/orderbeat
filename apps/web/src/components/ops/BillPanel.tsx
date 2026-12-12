"use client";

import { useEffect, useRef, useState } from "react";
import { apiFetch, fmtINR, LineBatch, VoucherDetail } from "@/lib/api";
import { SidePanel, PanelForm } from "@/components/ui/SidePanel";
import type { OrderField } from "@/lib/orderFields";
import { OrderFieldInput, fieldsOn } from "@/components/ops/OrderFieldInput";

/** Makes an invoice for an order: everything still unbilled, or part of it. */
export function BillPanel({ token, orderId, office, onClose, onDone }: {
  token: string;
  orderId: string;
  office: boolean;
  onClose: () => void;
  onDone: (message: string) => void;
}) {
  const [order, setOrder] = useState<VoucherDetail | null>(null);
  const [qty, setQty] = useState<Record<number, string>>({});
  const [stock, setStock] = useState<Record<number, LineBatch[]>>({});
  // Lines where the person chooses batches: line number -> quantity per batch.
  const [picks, setPicks] = useState<Record<number, Record<string, string>>>({});
  const [closeRest, setCloseRest] = useState(false);
  const [checked, setChecked] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [extra, setExtra] = useState<OrderField[]>([]);
  const [values, setValues] = useState<Record<string, string>>({});
  // Pressing twice, or again after a lost reply, gives the same invoice.
  const requestId = useRef(`${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`);

  const left = (l: VoucherDetail["lines"][number]) => Math.round((l.qty - l.billed_qty) * 10000) / 10000;

  useEffect(() => {
    apiFetch<VoucherDetail>(`/v1/vouchers/${orderId}`, {}, token)
      .then((d) => {
        setOrder(d);
        setQty(Object.fromEntries((d.lines || []).map((l) => [l.line_no, String(left(l))])));
      })
      .catch((e) => setError(e instanceof Error ? e.message : "Could not load the order"));
    // Only companies that track batches get any; billing works without them.
    apiFetch<{ lines: { line_no: number; batches: LineBatch[] }[] }>(`/v1/vouchers/${orderId}/batches`, {}, token)
      .then((r) => setStock(Object.fromEntries(r.lines.map((l) => [l.line_no, l.batches]))))
      .catch(() => {});
    apiFetch<{ fields: OrderField[] }>("/v1/order-fields", {}, token).then((r) => setExtra(fieldsOn(r.fields, "INVOICE"))).catch(() => {});
  }, [orderId, token]);

  const batchKey = (b: LineBatch) => `${b.godown}|${b.batch}`;
  const chosen = (no: number) =>
    picks[no] ? (stock[no] || []).map((b) => ({ godown: b.godown, batch: b.batch, qty: Number(picks[no][batchKey(b)]) || 0 })).filter((b) => b.qty !== 0) : [];
  const lines = (order?.lines || []).filter((l) => left(l) > 0);
  const amount = (l: VoucherDetail["lines"][number]) => Number(qty[l.line_no]) || 0;
  const bad = (l: VoucherDetail["lines"][number]) => amount(l) < 0 || amount(l) > left(l) + 1e-4;
  const part = lines.some((l) => amount(l) < left(l));
  const total = lines.reduce((s, l) => s + (l.qty > 0 ? (l.line_total * amount(l)) / l.qty : 0), 0);
  const ready = Boolean(order) && lines.some((l) => amount(l) > 0) && !lines.some(bad) && (!order?.check_tally_billing || checked);

  const post = async (path: string, body: unknown, done: (r: { invoice_number: string; net_amount: number }) => string) => {
    setBusy(true);
    setError("");
    try {
      onDone(done(await apiFetch(path, { method: "POST", body: JSON.stringify(body) }, token)));
    } catch (e) {
      setError(e instanceof Error ? e.message : "Could not make the invoice");
      setBusy(false);
    }
  };

  return (
    <SidePanel title="Make invoice" subtitle={order ? `${order.voucher_number} · ${order.party_name}` : "Loading…"} onClose={onClose}>
      <PanelForm
        onCancel={onClose}
        error={error}
        submitLabel={busy ? "Making…" : "Make invoice"}
        submitDisabled={!ready || busy}
        onSubmit={(e) => {
          e.preventDefault();
          if (!ready || busy) return;
          void post(
            `/v1/vouchers/${orderId}/invoice`,
            {
              request_id: requestId.current,
              // All of it: let the server bill whatever is left.
              lines: part || Object.keys(picks).length > 0 ? lines.filter((l) => amount(l) > 0).map((l) => ({ line_no: l.line_no, qty: amount(l), batches: chosen(l.line_no) })) : [],
              close_rest: part && closeRest,
              not_billed_in_tally: checked,
              fields: extra.length ? values : undefined,
            },
            (r) => `Invoice ${r.invoice_number} made · ${fmtINR(r.net_amount)}`
          );
        }}
      >
        {order?.check_tally_billing && (
          <div className="rounded-xl border border-amber-300 bg-amber-50 p-3 text-sm text-amber-950">
            <p>This order reached Tally while you were still making invoices there. Check in Tally that it is not billed already.</p>
            <label className="mt-2 flex items-center gap-2">
              <input type="checkbox" checked={checked} onChange={(e) => setChecked(e.target.checked)} />
              It is not billed in Tally
            </label>
            {office && (
              <button type="button" disabled={busy} className="mt-2 text-sm font-semibold underline" onClick={() => void post(`/v1/vouchers/${orderId}/close-billing`, {}, () => `${order.voucher_number} marked as billed in Tally.`)}>
                It is billed in Tally
              </button>
            )}
          </div>
        )}
        {order && lines.length === 0 && <p className="text-sm text-slate-600">Everything on this order is billed.</p>}
        <ul className="divide-y divide-slate-100 rounded-xl border border-slate-200">
          {lines.map((l) => (
            <li key={l.line_no} className="flex flex-wrap items-center gap-3 p-3">
              <div className="min-w-0 flex-1 basis-40">
                <div className="text-sm font-semibold text-slate-900">{l.item_name}</div>
                <div className="text-xs text-slate-500">
                  Ordered {l.qty_text}
                  {l.billed_qty > 0 && <> · {l.billed_qty} {l.base_unit} already billed</>}
                </div>
              </div>
              <label className="flex items-center gap-2 text-sm text-slate-600">
                <input
                  type="number"
                  min={0}
                  max={left(l)}
                  step="any"
                  aria-label={`Bill ${l.item_name}`}
                  aria-invalid={bad(l) || undefined}
                  value={qty[l.line_no] ?? ""}
                  onChange={(e) => setQty((q) => ({ ...q, [l.line_no]: e.target.value }))}
                  className="w-24"
                />
                of {left(l)} {l.base_unit}
              </label>
              {(stock[l.line_no] || []).length > 0 && (
                <div className="basis-full text-xs">
                  {!picks[l.line_no] ? (
                    <button type="button" className="font-semibold text-teal-700 underline" onClick={() => setPicks((p) => ({ ...p, [l.line_no]: {} }))}>
                      Choose godown and batch
                    </button>
                  ) : (
                    <fieldset className="space-y-1.5 rounded-lg bg-slate-50 p-2">
                      <legend className="sr-only">Godowns and batches for {l.item_name}</legend>
                      {stock[l.line_no].map((b) => (
                        <label key={batchKey(b)} className={`flex items-center justify-between gap-2 ${b.expired ? "text-slate-400" : "text-slate-700"}`}>
                          <span>
                            {[b.batch, b.godown].filter(Boolean).join(" · ")}
                            {b.expiry_date && ` · ${b.expired ? "expired" : "expires"} ${b.expiry_date}`}
                          </span>
                          <span className="flex shrink-0 items-center gap-1">
                            <input
                              type="number"
                              min={0}
                              max={b.qty}
                              step="any"
                              placeholder="0"
                              disabled={b.expired}
                              className="w-20"
                              value={picks[l.line_no][batchKey(b)] ?? ""}
                              onChange={(e) => setPicks((p) => ({ ...p, [l.line_no]: { ...p[l.line_no], [batchKey(b)]: e.target.value } }))}
                            />
                            of {b.qty}
                          </span>
                        </label>
                      ))}
                      <p className="text-slate-500">These must add up to the quantity billed, free goods included.</p>
                      <button type="button" className="font-semibold text-teal-700 underline" onClick={() => setPicks((p) => Object.fromEntries(Object.entries(p).filter(([k]) => k !== String(l.line_no))))}>
                        Choose for me
                      </button>
                    </fieldset>
                  )}
                </div>
              )}
            </li>
          ))}
        </ul>
        {lines.length > 0 && extra.length > 0 && (
          <div className="grid gap-3 sm:grid-cols-2">
            {extra.map((f) => (
              <OrderFieldInput key={f.id} f={f} value={values[f.id] || ""} onChange={(v) => setValues((x) => ({ ...x, [f.id]: v }))} />
            ))}
          </div>
        )}
        {part && (
          <label className="flex items-center gap-2 text-sm text-slate-700">
            <input type="checkbox" checked={closeRest} onChange={(e) => setCloseRest(e.target.checked)} />
            The rest will not be billed
          </label>
        )}
        {lines.length > 0 && (
          <p className="flex justify-between text-base font-semibold text-slate-900">
            <span>Total with GST</span>
            <span className="tabular-nums">{fmtINR(total)}</span>
          </p>
        )}
        <p className="text-xs text-slate-500">An invoice cannot be edited. If something is wrong, cancel it and make a new one; its number is not used again.</p>
      </PanelForm>
    </SidePanel>
  );
}
