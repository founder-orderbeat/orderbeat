"use client";

import { useEffect, useMemo, useRef, useState } from "react";
import { Plus, Trash2 } from "lucide-react";
import { apiFetch, fmtINR, Party, StockItem } from "@/lib/api";
import { formatQty, toBase, toQuantities, unitInfoOf, factorOf } from "@/lib/units";
import type { Invoicing } from "@/lib/invoicing";
import { useSearch } from "@/lib/use-search";
import { CustomerPicker } from "@/components/ops/CustomerPicker";
import { Field, SelectField } from "@/components/ui/Field";
import type { OrderField } from "@/lib/orderFields";
import { OrderFieldInput, fieldsOn } from "@/components/ops/OrderFieldInput";

// New order: find the customer, add as many items as needed (quantity in any of
// the item's units), see an estimate with GST, then confirm. The server prices
// the order (price list, schemes, discounts), so the total shown is an estimate.

interface Line {
  key: number;
  item: StockItem | null;
  qty: Record<string, number>;
}

function ItemPicker({ token, value, onPick }: { token: string; value: StockItem | null; onPick: (it: StockItem) => void }) {
  const [q, setQ] = useState("");
  const [open, setOpen] = useState(false);
  const rows = useSearch<StockItem>("/v1/items", token, q);
  if (value && !open) {
    return (
      <button type="button" onClick={() => setOpen(true)} className="btn-secondary w-full truncate rounded-lg px-2.5 py-1.5 text-left text-xs">
        <span className="font-semibold text-brand-navy">{value.name}</span>
        <span className="ml-2 text-slate-500">
          {fmtINR(value.wholesale_rate)} / {unitInfoOf(value).rateUnit}
        </span>
      </button>
    );
  }
  return (
    <div className="relative">
      <input
        autoFocus={open}
        type="search"
        autoComplete="off"
        value={q}
        onChange={(e) => setQ(e.target.value)}
        onFocus={() => setOpen(true)}
        onBlur={() => setTimeout(() => setOpen(false), 150)}
        placeholder="Search item by name or code"
        aria-label="Item"
        className="w-full rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs"
      />
      {open && (
        <div className="absolute z-30 mt-1 max-h-56 w-full overflow-auto rounded-lg border border-slate-200 bg-white shadow-lg">
          {rows.length === 0 && <div className="px-3 py-2 text-xs text-slate-500">No items found. Add items under Items first.</div>}
          {rows.map((it) => (
            <button
              type="button"
              key={it.id}
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => {
                onPick(it);
                setOpen(false);
                setQ("");
              }}
              className="block w-full px-3 py-1.5 text-left text-xs hover:bg-slate-50"
            >
              <span className="font-semibold text-brand-navy">{it.name}</span>
              <span className="ml-2 text-slate-500">
                {it.sku} · {fmtINR(it.wholesale_rate)} / {unitInfoOf(it).rateUnit}
                {it.available_text && <> · {it.available_text} available</>}
              </span>
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

export function OrderForm({
  token,
  onDone,
  onCancel,
}: {
  token: string;
  onDone: (message: string) => void;
  onCancel: () => void;
}) {
  const [party, setParty] = useState<Party | null>(null);
  const nextKey = useRef(1);
  const [lines, setLines] = useState<Line[]>([{ key: 0, item: null, qty: {} }]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [deliveryDate, setDeliveryDate] = useState("");
  const [customerPO, setCustomerPO] = useState("");
  const [note, setNote] = useState("");
  const [extra, setExtra] = useState<OrderField[]>([]);
  const [lineFields, setLineFields] = useState<OrderField[]>([]);
  const [invoiceFields, setInvoiceFields] = useState<OrderField[]>([]);
  const [invoiceValues, setInvoiceValues] = useState<Record<string, string>>({});
  const [values, setValues] = useState<Record<string, string>>({});
  const [lineValues, setLineValues] = useState<Record<number, Record<string, string>>>({});
  useEffect(() => {
    apiFetch<{ fields: OrderField[] }>("/v1/order-fields", {}, token)
      .then((r) => {
        setExtra(fieldsOn(r.fields, "ORDER"));
        setLineFields(fieldsOn(r.fields, "LINE"));
        setInvoiceFields(fieldsOn(r.fields, "INVOICE"));
      })
      .catch(() => undefined);
  }, [token]);
  const [canBill, setCanBill] = useState(false);
  useEffect(() => {
    apiFetch<Invoicing>("/v1/invoicing", {}, token).then((i) => setCanBill(i.can_bill)).catch(() => undefined);
  }, [token]);
  const today = new Date(Date.now() - new Date().getTimezoneOffset() * 60000).toISOString().slice(0, 10);

  const setLine = (key: number, patch: Partial<Line>) => setLines((ls) => ls.map((l) => (l.key === key ? { ...l, ...patch } : l)));
  const addLine = () => setLines((ls) => [...ls, { key: nextKey.current++, item: null, qty: {} }]);
  const removeLine = (key: number) => setLines((ls) => (ls.length > 1 ? ls.filter((l) => l.key !== key) : ls));

  // Estimate: quantity in the rate unit x rate, plus GST at the item's rate.
  const priced = useMemo(
    () =>
      lines.map((l) => {
        if (!l.item) return { ...l, amount: 0, gst: 0 };
        const info = unitInfoOf(l.item);
        const base = toBase(info, l.qty);
        const perRateUnit = factorOf(info, info.rateUnit) || 1;
        const amount = (base / perRateUnit) * (l.item.wholesale_rate || 0);
        return { ...l, amount, gst: (amount * (l.item.gst_rate || 0)) / 100 };
      }),
    [lines]
  );
  const subtotal = priced.reduce((s, l) => s + l.amount, 0);
  const gst = priced.reduce((s, l) => s + l.gst, 0);
  const ready = party && priced.some((l) => l.item && toQuantities(l.qty).length > 0);
  const overLimit = party && party.credit_limit > 0 && party.open_due + subtotal + gst > party.credit_limit;

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    if (!party) return;
    const billNow = ((e.nativeEvent as SubmitEvent).submitter as HTMLButtonElement | null)?.value === "bill";
    const body = {
      party_id: party.id,
      lines: lines
        .filter((l) => l.item && toQuantities(l.qty).length > 0)
        .map((l) => ({ sku: l.item!.sku, quantities: toQuantities(l.qty), fields: lineFields.length ? lineValues[l.key] || {} : undefined })),
      delivery_date: deliveryDate || undefined,
      customer_po: customerPO.trim() || undefined,
      delivery_note: note.trim() || undefined,
      fields: extra.length ? values : undefined,
      invoice_fields: billNow && invoiceFields.length ? invoiceValues : undefined,
    };
    setBusy(true);
    setError("");
    try {
      const res = await apiFetch<{ voucher_number: string; workflow_state: string; net_amount: number; invoice_number?: string; invoice_error?: string }>(
        billNow ? "/v1/invoices" : "/v1/orders",
        { method: "POST", body: JSON.stringify(body) },
        token
      );
      if (res.invoice_number) return onDone(`Invoice ${res.invoice_number} made · ${fmtINR(res.net_amount)}`);
      if (res.invoice_error) return onDone(`${res.voucher_number}: ${res.invoice_error}`);
      const held = res.workflow_state !== "COMMITTED";
      onDone(`Order ${res.voucher_number} ${held ? "saved and waiting for approval" : "placed"} · ${fmtINR(res.net_amount)}`);
    } catch (err) {
      setError(err instanceof Error ? err.message : "The order could not be placed");
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={submit} className="grid items-start gap-5 lg:grid-cols-[minmax(0,1fr)_20rem]">
      <div className="space-y-6 rounded-2xl border border-slate-200 bg-white p-4 sm:p-6">
      <CustomerPicker token={token} value={party} onPick={setParty} />

      <div className="space-y-2">
        <div className="hidden grid-cols-12 gap-2 px-1 text-xs font-semibold text-slate-500 sm:grid">
          <div className="col-span-5">Item</div>
          <div className="col-span-4">Quantity</div>
          <div className="col-span-2 text-right">Amount</div>
          <div />
        </div>
        {priced.map((l) => {
          const info = l.item ? unitInfoOf(l.item) : null;
          return (
            <div key={l.key} className="grid grid-cols-12 items-center gap-2 rounded-xl bg-slate-50 p-2">
              <div className="col-span-12 sm:col-span-5">
                <ItemPicker token={token} value={l.item} onPick={(it) => setLine(l.key, { item: it, qty: {} })} />
              </div>
              <div className="col-span-8 flex flex-wrap items-center gap-2 sm:col-span-4">
                {info ? (
                  info.units.map((u) => (
                    <label key={u.name} className="flex items-center gap-1 text-xs text-slate-600">
                      <input
                        type="number"
                        min={0}
                        step="any"
                        value={l.qty[u.name] ?? ""}
                        onChange={(e) => setLine(l.key, { qty: { ...l.qty, [u.name]: Math.max(0, Number(e.target.value) || 0) } })}
                        className="w-16 rounded-lg border border-slate-300 bg-white px-2 py-1.5 text-xs"
                        aria-label={`Quantity in ${u.name}`}
                      />
                      {u.name}
                    </label>
                  ))
                ) : (
                  <span className="text-xs text-slate-400">Pick an item first</span>
                )}
              </div>
              <div className="col-span-3 text-right text-xs font-semibold text-brand-navy sm:col-span-2">
                {l.amount > 0 ? fmtINR(l.amount) : "—"}
                {info && toQuantities(l.qty).length > 0 && <div className="font-normal text-slate-500">{formatQty(info, l.qty)}</div>}
              </div>
              <div className="col-span-1 text-right">
                <button type="button" onClick={() => removeLine(l.key)} disabled={lines.length === 1} aria-label="Remove line" className="rounded p-1 text-slate-400 hover:text-rose-600 disabled:opacity-30">
                  <Trash2 className="h-4 w-4" />
                </button>
              </div>
              {l.item && lineFields.length > 0 && (
                <div className="col-span-12 grid gap-2 sm:grid-cols-3">
                  {lineFields.map((f) => (
                    <OrderFieldInput
                      key={f.id}
                      f={f}
                      label={`${f.label}, ${l.item!.name}`}
                      value={lineValues[l.key]?.[f.id] || ""}
                      onChange={(v) => setLineValues((x) => ({ ...x, [l.key]: { ...x[l.key], [f.id]: v } }))}
                    />
                  ))}
                </div>
              )}
            </div>
          );
        })}
        <button type="button" onClick={addLine} className="btn-secondary inline-flex items-center gap-1 rounded-lg px-3 py-1.5 text-xs">
          <Plus className="h-3.5 w-3.5" /> Add item
        </button>
      </div>

      <div className="grid gap-3 sm:grid-cols-3">
        <Field label="Deliver by" type="date" min={today} value={deliveryDate} onChange={setDeliveryDate} hint="Optional" />
        <Field label="Customer's PO no." value={customerPO} onChange={setCustomerPO} maxLength={40} spellCheck={false} hint="If the shop gave one" />
        <Field label="Note for delivery" value={note} onChange={setNote} maxLength={300} hint="e.g. Call before coming, back gate" />
        {extra.map((f) => (
          <OrderFieldInput key={f.id} f={f} value={values[f.id] || ""} onChange={(v) => setValues((x) => ({ ...x, [f.id]: v }))} />
        ))}
      </div>
      </div>

      <div className="rounded-2xl border border-slate-200 bg-white p-4 sm:p-5 lg:sticky lg:top-20">
        <h2 className="text-[15px] font-semibold text-slate-900">Summary</h2>
        <dl className="mt-3 space-y-2 text-sm">
          <div className="flex justify-between"><dt className="text-slate-600">Items</dt><dd className="tabular-nums">{fmtINR(subtotal)}</dd></div>
          <div className="flex justify-between"><dt className="text-slate-600">GST</dt><dd className="tabular-nums">{fmtINR(gst)}</dd></div>
          <div className="flex justify-between border-t border-slate-200 pt-2 text-base font-semibold text-slate-900"><dt>Estimated total</dt><dd className="tabular-nums">{fmtINR(subtotal + gst)}</dd></div>
        </dl>
        <p className="mt-2 text-[12px] leading-4 text-slate-500">The final amount may change with the price list, schemes and discounts.</p>
        {overLimit && <p className="mt-3 rounded-lg bg-amber-50 px-3 py-2 text-sm text-amber-800">This takes the customer over their credit limit, so the order may need approval.</p>}
        {error && <p role="alert" className="mt-3 text-sm text-rose-700">{error}</p>}
        <div className="mt-4 space-y-2">
          <button type="submit" disabled={!ready || busy} className="btn-primary h-11 w-full rounded-lg text-sm">
            {busy ? "Placing…" : "Place order"}
          </button>
          {canBill && invoiceFields.length > 0 && (
            <div className="space-y-2 rounded-lg bg-slate-50 p-2">
              <p className="text-[12px] text-slate-600">For the invoice, if you make it now:</p>
              {invoiceFields.map((f) => (
                <OrderFieldInput key={f.id} f={{ ...f, required: false }} value={invoiceValues[f.id] || ""} onChange={(v) => setInvoiceValues((x) => ({ ...x, [f.id]: v }))} />
              ))}
            </div>
          )}
          {canBill && (
            <button type="submit" value="bill" disabled={!ready || busy} className="btn-secondary h-11 w-full rounded-lg text-sm">
              Place and make invoice
            </button>
          )}
          <button type="button" onClick={onCancel} className="btn-secondary h-10 w-full rounded-lg text-sm">
            Cancel
          </button>
          {!ready && <p className="text-center text-[12px] text-slate-500">Choose a customer and at least one item.</p>}
        </div>
      </div>
    </form>
  );
}
