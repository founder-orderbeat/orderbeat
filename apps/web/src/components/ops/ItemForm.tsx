"use client";

import { useState } from "react";
import { X } from "lucide-react";
import { apiFetch } from "@/lib/api";
import { Field, FieldSection, SelectField } from "@/components/ui/Field";
import { GST_RATES, check, digits } from "@/lib/gst";

// New item. Name and rate are required; GST and HSN go to Tally with the item,
// MRP, cost, brand, barcode and reorder level stay in OrderBeat.

const empty = {
  name: "",
  stock_group: "",
  brand: "",
  hsn_code: "",
  gst_rate: "18",
  wholesale_rate: "",
  mrp: "",
  cost_rate: "",
  box_qty: "12",
  barcode: "",
  reorder_level: "",
  opening_boxes: "",
};

const money = (x: string) => x.replace(/[^0-9.]/g, "");
const num = (x: string) => (x === "" ? undefined : Number(x));

export function ItemForm({ token, onDone, onCancel }: { token: string; onDone: (msg: string) => void; onCancel: () => void }) {
  const [v, setV] = useState(empty);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [touched, setTouched] = useState(false);
  const set = (k: keyof typeof empty) => (x: string) => setV((s) => ({ ...s, [k]: x }));

  const errors = {
    name: v.name.trim() ? "" : "Enter the item name",
    rate: Number(v.wholesale_rate) > 0 ? "" : "Enter the selling rate",
    hsn: check.hsn(v.hsn_code),
    gst: check.gstRate(v.gst_rate),
    barcode: check.barcode(v.barcode),
    mrp: v.mrp && Number(v.mrp) < Number(v.wholesale_rate) / Math.max(1, Number(v.box_qty) || 1) ? "The rate per piece is above this MRP" : "",
  };
  const show = (k: keyof typeof errors, typed: string) => (touched || typed ? errors[k] : "");

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setTouched(true);
    if (errors.name || errors.rate || errors.hsn || errors.gst || errors.barcode) return;
    setBusy(true);
    setError("");
    try {
      const res = await apiFetch<{ sku: string; name: string }>(
        "/v1/items",
        {
          method: "POST",
          body: JSON.stringify({
            name: v.name,
            stock_group: v.stock_group,
            brand: v.brand,
            hsn_code: v.hsn_code,
            gst_rate: Number(v.gst_rate),
            wholesale_rate: Number(v.wholesale_rate),
            box_qty: Number(v.box_qty) || 12,
            mrp: num(v.mrp),
            cost_rate: num(v.cost_rate),
            barcode: v.barcode,
            reorder_level: num(v.reorder_level),
            opening_boxes: Number(v.opening_boxes) || 0,
          }),
        },
        token
      );
      onDone(`Added ${res.name} (${res.sku}).`);
    } catch (err) {
      setError(err instanceof Error ? err.message : "The item could not be saved");
    } finally {
      setBusy(false);
    }
  }

  const gstOptions: [string, string][] = GST_RATES.map((r) => [String(r), r === 0 ? "0% (exempt)" : `${r}%`]);
  if (!GST_RATES.includes(Number(v.gst_rate))) gstOptions.push([v.gst_rate, `${v.gst_rate}%`]);

  return (
    <form onSubmit={submit} noValidate className="space-y-5 rounded-2xl border border-slate-200 bg-white p-4 shadow-sm">
      <div className="flex items-center justify-between">
        <h3 className="text-base font-semibold text-slate-900">New item</h3>
        <button type="button" onClick={onCancel} aria-label="Close" className="rounded p-1 text-slate-500 hover:bg-slate-100">
          <X className="h-4 w-4" />
        </button>
      </div>

      <FieldSection title="Item">
        <Field label="Item name" required value={v.name} onChange={set("name")} maxLength={120} error={show("name", "")} className="sm:col-span-2" />
        <Field label="Stock group" value={v.stock_group} onChange={set("stock_group")} maxLength={80} hint="As in Tally, e.g. Beverages" />
        <Field label="Brand" value={v.brand} onChange={set("brand")} maxLength={60} />
        <Field label="Pieces per box" inputMode="numeric" value={v.box_qty} onChange={(x) => set("box_qty")(digits(x).slice(0, 5))} hint="Rate below is per box" />
        <Field label="Barcode" inputMode="numeric" value={v.barcode} onChange={(x) => set("barcode")(digits(x).slice(0, 14))} error={show("barcode", v.barcode)} hint="EAN on the pack; scan to find the item" />
      </FieldSection>

      <FieldSection title="GST" cols={2}>
        <Field label="HSN code" inputMode="numeric" value={v.hsn_code} onChange={(x) => set("hsn_code")(digits(x).slice(0, 8))} error={show("hsn", v.hsn_code)} hint="4, 6 or 8 digits, printed on the invoice" />
        <SelectField label="GST rate" value={v.gst_rate} onChange={set("gst_rate")} options={gstOptions} hint="0% items go to Tally as exempt" />
      </FieldSection>

      <FieldSection title="Price and stock" cols={4}>
        <Field label="Selling rate per box (₹)" required inputMode="decimal" value={v.wholesale_rate} onChange={(x) => set("wholesale_rate")(money(x))} error={show("rate", v.wholesale_rate)} />
        <Field label="MRP per piece (₹)" inputMode="decimal" value={v.mrp} onChange={(x) => set("mrp")(money(x))} error={v.mrp ? errors.mrp : ""} />
        <Field label="Cost per box (₹)" inputMode="decimal" value={v.cost_rate} onChange={(x) => set("cost_rate")(money(x))} hint="Only the office sees this" />
        <Field label="Reorder below (boxes)" inputMode="decimal" value={v.reorder_level} onChange={(x) => set("reorder_level")(money(x))} />
        <Field label="Opening stock (boxes)" inputMode="decimal" value={v.opening_boxes} onChange={(x) => set("opening_boxes")(money(x))} />
      </FieldSection>

      <div className="flex flex-wrap items-center justify-end gap-2 border-t border-slate-200 pt-3">
        {error && <p role="alert" className="mr-auto text-sm text-rose-700">{error}</p>}
        <button type="button" onClick={onCancel} className="btn-secondary rounded-lg px-3 py-2 text-sm">
          Cancel
        </button>
        <button type="submit" disabled={busy} className="btn-primary rounded-lg px-4 py-2 text-sm">
          {busy ? "Saving…" : "Save item"}
        </button>
      </div>
    </form>
  );
}
