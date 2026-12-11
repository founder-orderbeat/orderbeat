"use client";

import { useEffect, useState } from "react";
import { Plus, CheckCircle2, PauseCircle, X, Printer } from "lucide-react";
import { apiFetch, fmtINR, Party, StockBatch, StockItem, TallyStatus, Voucher } from "@/lib/api";
import { unitInfoOf } from "@/lib/units";
import { OrderForm } from "@/components/ops/OrderForm";
import { useAuth } from "@/lib/auth-context";
import { CustomerForm } from "@/components/ops/CustomerForm";
import { ItemForm } from "@/components/ops/ItemForm";
import { PaymentForm } from "@/components/ops/PaymentForm";
import { GST_RATES, GST_STATES, REG_TYPES, check, code, digits, stateName } from "@/lib/gst";
import { Field, FieldSection, SelectField } from "@/components/ui/Field";

interface Props {
  token: string;
  /** The list could not be loaded: say so instead of "No … yet". */
  loadFailed?: boolean;
  parties: Party[];
  items: StockItem[];
  batches: StockBatch[];
  vouchers: Voucher[];
  orderTotal?: number;
  invoiceTotal?: number;
  receiptTotal?: number;
  dateFrom: string;
  dateTo: string;
  setDateFrom: (v: string) => void;
  setDateTo: (v: string) => void;
  onPrintVoucher?: (id: string) => void;
  onRefresh: () => void;
  onToast: (msg: string) => void;
  /** Lets the page show only the pager for the list on screen. */
  onTabChange?: (tab: DirTab) => void;
  /** Lists this page shows (Orders page: orders + invoices); all when unset. */
  tabs?: DirTab[];
  initialTab?: DirTab;
}

export type DirTab = "parties" | "items" | "orders" | "invoices" | "receipts";

export function DirectoryTab({
  token,
  loadFailed,
  parties,
  items,
  batches,
  vouchers,
  orderTotal,
  invoiceTotal,
  receiptTotal,
  dateFrom,
  dateTo,
  setDateFrom,
  setDateTo,
  onPrintVoucher,
  onRefresh,
  onToast,
  onTabChange,
  tabs,
  initialTab,
}: Props) {
  const [subTab, setSubTab] = useState<DirTab>(initialTab ?? tabs?.[0] ?? "orders");
  // Same roles the API allows: delivery and warehouse staff do not book orders;
  // warehouse staff do not record payments.
  const role = useAuth().session?.role || "";
  const canOrder = ["ADMIN", "SALES_MGR", "ACCOUNTANT", "FIELD_REP"].includes(role);
  const canCollect = canOrder || role === "DELIVERY_EXEC";
  // Money, tax and credit terms are the office's to change (the API agrees).
  const office = ["ADMIN", "SALES_MGR", "ACCOUNTANT"].includes(role);
  const [search, setSearch] = useState("");
  const [detail, setDetail] = useState<{ title: string; rows: [string, string][]; edit?: EditSpec } | null>(null);
  const [editValues, setEditValues] = useState<Record<string, string>>({});
  useEffect(() => {
    setEditValues(Object.fromEntries((detail?.edit?.fields || []).map((f) => [f.key, f.value])));
  }, [detail]);

  /** Saves changed fields; synced ones go to Tally on the next sync. */
  async function saveEdit() {
    const spec = detail?.edit;
    if (!spec) return;
    const body: Record<string, string | number | boolean> = {};
    for (const f of spec.fields) {
      const v = editValues[f.key] ?? "";
      if (v === f.value) continue;
      if (f.numeric && v.trim() === "") continue; // a blank number keeps the saved value
      body[f.key] = f.numeric ? Number(v) : v;
    }
    // A credit hold is on while it has a note (item 37).
    if ("credit_hold_note" in body) body.credit_hold = String(body.credit_hold_note).trim() !== "";
    if (Object.keys(body).length === 0) {
      setDetail(null);
      return;
    }
    try {
      const res = await apiFetch<{ tally_status: TallyStatus }>(
        `/v1/${spec.kind}/${spec.id}`,
        { method: "PATCH", body: JSON.stringify(body) },
        token
      );
      onToast(res.tally_status === "IN_TALLY" ? "Saved." : `Saved. ${tallyStatusText(res.tally_status)}.`);
      setDetail(null);
      onRefresh();
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Save failed");
    }
  }

  const [showOrderForm, setShowOrderForm] = useState(false);
  // Links from the top bar and search: ?new=1 opens a new order, ?q= pre-fills the search.
  useEffect(() => {
    const qs = new URLSearchParams(window.location.search);
    if (qs.get("new") === "1") setShowOrderForm(true);
    const q = qs.get("q");
    if (q) setSearch(q);
  }, []);

  const [showReceiptForm, setShowReceiptForm] = useState(false);
  const [showPartyForm, setShowPartyForm] = useState(false);
  const [showItemForm, setShowItemForm] = useState(false);
  /** Closes a new-record form and reloads the lists. */
  const formDone = (close: (v: boolean) => void) => (msg: string) => {
    onToast(msg);
    close(false);
    onRefresh();
  };

  const ordersList = vouchers.filter((v) => v.voucher_type === "SALES_ORDER");
  const invoicesList = vouchers.filter((v) => v.voucher_type === "SALES_INVOICE");
  const receiptsList = vouchers.filter((v) => v.voucher_type === "RECEIPT");

  const applyPreset = (preset: "today" | "7d" | "all") => {
    const now = new Date();
    const toStr = now.toISOString().slice(0, 10);
    if (preset === "all") {
      setDateFrom("");
      setDateTo("");
      return;
    }
    if (preset === "today") {
      setDateFrom(toStr);
      setDateTo(toStr);
      return;
    }
    const d7 = new Date(now.getTime() - 7 * 86400000).toISOString().slice(0, 10);
    setDateFrom(d7);
    setDateTo(toStr);
  };



  /** Item 32: cancel an order that has not reached Tally yet. */
  async function cancelOrder(id: string, num: string) {
    const reason = prompt(`Cancel order ${num}? Reason:`);
    if (reason === null) return;
    try {
      await apiFetch(`/v1/vouchers/${id}/cancel`, { method: "POST", body: JSON.stringify({ reason }) }, token);
      onToast(`Cancelled ${num}.`);
      onRefresh();
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Cancel failed");
    }
  }

  /** Approve a rep-added customer, or retry a customer/item Tally refused. */
  async function tallyAction(kind: "parties" | "items", id: string, action: "approve" | "retry") {
    try {
      await apiFetch(`/v1/${kind}/${id}/tally`, { method: "POST", body: JSON.stringify({ action }) }, token);
      onToast(action === "approve" ? "Approved. It will be created in Tally on the next sync." : "Queued to try Tally again.");
      onRefresh();
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Could not update");
    }
  }



  async function actVoucher(id: string, action: "approve" | "hold") {
    try {
      await apiFetch(`/v1/vouchers/${id}/${action}`, { method: "POST" }, token);
      onToast(`Voucher ${action === "approve" ? "approved & queued" : "put on hold"}.`);
      onRefresh();
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Action failed");
    }
  }

  async function handleIrnAction(id: string) {
    try {
      const res = await apiFetch<{ irn_status: string }>(
        `/v1/invoices/${id}/irn-cancel`,
        { method: "POST" },
        token
      );
      onToast(`Invoice IRN updated: ${res.irn_status}`);
      onRefresh();
    } catch (err) {
      onToast(err instanceof Error ? err.message : "IRN action failed");
    }
  }

  const q = search.toLowerCase();
  const isTxTab = subTab === "orders" || subTab === "invoices" || subTab === "receipts";
  const activeVouchers =
    subTab === "orders"
      ? ordersList
      : subTab === "invoices"
      ? invoicesList
      : receiptsList;

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap gap-1.5">
          {(
            [
              ["parties", `Customers (${parties.length})`],
              ["items", `Items & batches (${items.length})`],
              ["orders", `Orders (${orderTotal ?? ordersList.length})`],
              ["invoices", `Invoices (${invoiceTotal ?? invoicesList.length})`],
              ["receipts", `Payments (${receiptTotal ?? receiptsList.length})`],
            ] as [DirTab, string][]
          )
            .filter(([k]) => !tabs || (tabs.length > 1 && tabs.includes(k)))
            .map(([k, label]) => (
            <button
              key={k}
              onClick={() => {
                setSubTab(k);
                onTabChange?.(k);
              }}
              className={`rounded-lg px-3 py-1.5 text-xs font-semibold ${
                subTab === k
                  ? "bg-brand-navy text-white"
                  : "border border-slate-200 bg-white text-slate-700 hover:bg-slate-50"
              }`}
            >
              {label}
            </button>
          ))}
        </div>

        <div className="flex flex-wrap gap-2">
          {subTab === "parties" && <button
            onClick={() => setShowPartyForm((v) => !v)}
            className="btn-secondary flex items-center gap-1 rounded-lg px-3 py-1.5 text-xs"
          >
            <Plus className="h-3.5 w-3.5" /> New customer
          </button>}
          {subTab === "items" && <button
            onClick={() => setShowItemForm((v) => !v)}
            className="btn-secondary flex items-center gap-1 rounded-lg px-3 py-1.5 text-xs"
          >
            <Plus className="h-3.5 w-3.5" /> New item
          </button>}
          {(subTab === "orders" || subTab === "invoices") && canOrder && <button
            onClick={() => setShowOrderForm((v) => !v)}
            className="btn-primary flex items-center gap-1 rounded-lg px-3 py-1.5 text-xs"
          >
            <Plus className="h-3.5 w-3.5" /> New order
          </button>}
          {subTab === "receipts" && canCollect && <button
            onClick={() => setShowReceiptForm((v) => !v)}
            className="btn-secondary flex items-center gap-1 rounded-lg px-3 py-1.5 text-xs"
          >
            <Plus className="h-3.5 w-3.5" /> Record payment
          </button>}
        </div>
      </div>

      {showPartyForm && <CustomerForm token={token} onCancel={() => setShowPartyForm(false)} onDone={formDone(setShowPartyForm)} />}

      {showItemForm && <ItemForm token={token} onCancel={() => setShowItemForm(false)} onDone={formDone(setShowItemForm)} />}

      {showOrderForm && (
        <OrderForm
          token={token}
          onCancel={() => setShowOrderForm(false)}
          onDone={(msg) => {
            onToast(msg);
            setShowOrderForm(false);
            onRefresh();
          }}
        />
      )}

      {showReceiptForm && (
        <PaymentForm token={token} parties={parties} onCancel={() => setShowReceiptForm(false)} onDone={formDone(setShowReceiptForm)} />
      )}

      <div className="flex flex-wrap items-center gap-2 text-xs">
        <input
          value={search}
          onChange={(e) => setSearch(e.target.value)}
          placeholder={subTab === "parties" ? "Search by name, area, phone, PIN or GSTIN" : subTab === "items" ? "Search by name, SKU, brand or barcode" : "Search by customer or order number"}
          aria-label="Search"
          type="search"
          className="min-w-[200px] max-w-md flex-1 rounded-lg border bg-white"
        />
        {isTxTab && (
          <>
            <input type="date" aria-label="From date" value={dateFrom} onChange={(e) => setDateFrom(e.target.value)} className="rounded-lg border bg-white" />
            <span className="text-slate-400">to</span>
            <input type="date" aria-label="To date" value={dateTo} onChange={(e) => setDateTo(e.target.value)} className="rounded-lg border bg-white" />
            <button type="button" onClick={() => applyPreset("today")} className="btn-secondary h-9 rounded-lg px-3 text-sm font-medium">Today</button>
            <button type="button" onClick={() => applyPreset("7d")} className="btn-secondary h-9 rounded-lg px-3 text-sm font-medium">7 days</button>
            <button type="button" onClick={() => applyPreset("all")} className="btn-secondary h-9 rounded-lg px-3 text-sm font-medium">All</button>
          </>
        )}
      </div>

      {isTxTab && (
        <div className="overflow-x-auto rounded-xl border border-slate-200 bg-white">
          <table className="w-full text-left text-xs">
            <thead className="bg-slate-50 text-slate-500">
              <tr>
                <th className="px-3 py-2.5">Date</th>
                <th className="px-3 py-2.5">Voucher #</th>
                <th className="px-3 py-2.5">Origin</th>
                <th className="px-3 py-2.5">Party</th>
                <th className="px-3 py-2.5">State</th>
                <th className="px-3 py-2.5">Sync</th>
                <th className="px-3 py-2.5 text-right">Net</th>
                <th className="px-3 py-2.5">Actions</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100">
              {activeVouchers.length === 0 && (
                <tr><td colSpan={8} className="px-3 py-6 text-center text-slate-500">{loadFailed ? "Could not load this list. Use Retry above." : subTab === "receipts" ? "No payments yet. Record one, or they arrive from Tally once it is connected." : subTab === "invoices" ? "No invoices yet. They arrive from Tally once it is connected." : "No orders yet. Create one with New order, or connect Tally to bring yours in."}</td></tr>
              )}
              {activeVouchers
                .filter((v) => !q || v.voucher_number.toLowerCase().includes(q) || (v.party_name || "").toLowerCase().includes(q))
                .map((v) => (
                  <tr
                    key={v.id}
                    onClick={() =>
                      setDetail({
                        title: `${v.voucher_type} · ${v.voucher_number}`,
                        rows: [
                          ["AppSyncTxnID", v.app_sync_txn_id],
                          ["Voucher Date", v.voucher_date],
                          ["Party", v.party_name || "—"],
                          ["Workflow State", v.workflow_state],
                          ["Sync Status", v.sync_status],
                          ["Origin Mode", v.origin_mode],
                          ["Net Amount", fmtINR(v.net_amount)],
                        ],
                      })
                    }
                    className="cursor-pointer hover:bg-slate-50/70"
                  >
                    <td className="tabular-nums whitespace-nowrap px-3 py-2">{v.voucher_date}</td>
                    <td className="px-3 py-2 font-mono font-semibold text-brand-navy">{v.voucher_number}</td>
                    <td className="px-3 py-2 font-mono text-xs text-slate-500">{v.origin_mode}</td>
                    <td className="px-3 py-2">{v.party_name || "—"}</td>
                    <td className="px-3 py-2">
                      <span className={`rounded-full px-2 py-0.5 text-xs font-semibold ${v.workflow_state === "COMMITTED" ? "bg-emerald-50 text-emerald-700" : v.workflow_state === "QUARANTINED" ? "bg-rose-50 text-rose-700" : "bg-amber-50 text-amber-700"}`}>
                        {v.workflow_state}
                      </span>
                    </td>
                    <td className="px-3 py-2 font-mono text-xs">{v.sync_status}</td>
                    <td className="tabular-nums px-3 py-2 text-right font-semibold">{fmtINR(v.net_amount)}</td>
                    <td className="px-3 py-2" onClick={(e) => e.stopPropagation()}>
                      <div className="flex flex-wrap items-center gap-1">
                        {v.voucher_type === "SALES_ORDER" && v.sync_status !== "SYNCED" && v.workflow_state !== "CANCELLED" && (
                          <button
                            title="Cancel this order (only before it reaches Tally)"
                            onClick={() => void cancelOrder(v.id, v.voucher_number)}
                            className="rounded border border-rose-200 bg-white px-2 py-0.5 text-xs font-semibold text-rose-700 hover:bg-rose-50"
                          >
                            Cancel
                          </button>
                        )}
                        {onPrintVoucher && (
                          <button
                            onClick={() => onPrintVoucher(v.id)}
                            title="Print Voucher / PDF"
                            className="btn-secondary inline-flex items-center gap-1 rounded px-2 py-0.5 text-xs"
                          >
                            <Printer className="h-3 w-3" /> Print
                          </button>
                        )}
                        {(v.workflow_state === "DRAFT" || v.workflow_state === "PENDING_APPROVAL") && (
                          <>
                            <button onClick={() => actVoucher(v.id, "approve")} className="btn-primary inline-flex items-center gap-1 rounded px-2 py-0.5 text-xs">
                              <CheckCircle2 className="h-3 w-3" /> Approve
                            </button>
                            <button onClick={() => actVoucher(v.id, "hold")} className="btn-secondary inline-flex items-center gap-1 rounded px-2 py-0.5 text-xs">
                              <PauseCircle className="h-3 w-3" /> Hold
                            </button>
                          </>
                        )}
                        {v.voucher_type === "SALES_INVOICE" && (
                          <button onClick={() => handleIrnAction(v.id)} className="rounded border border-amber-300 bg-amber-50 px-2 py-0.5 text-xs font-semibold text-amber-800">
                            Cancel IRN / CN
                          </button>
                        )}
                      </div>
                    </td>
                  </tr>
                ))}
            </tbody>
          </table>
        </div>
      )}

      {subTab === "parties" && (
        <div className="overflow-x-auto rounded-xl border border-slate-200 bg-white">
          <table className="w-full text-left text-xs">
            <thead className="bg-slate-50 text-slate-500">
              <tr>
                <th className="px-3 py-2.5">Code</th>
                <th className="px-3 py-2.5">Party</th>
                <th className="px-3 py-2.5">City / Area</th>
                <th className="px-3 py-2.5">Recency</th>
                <th className="px-3 py-2.5 text-right">Open Due</th>
                <th className="px-3 py-2.5 text-right">Credit Limit</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100">
              {parties.length === 0 && (
                <tr><td colSpan={6} className="px-3 py-6 text-center text-slate-500">{loadFailed ? "Could not load this list. Use Retry above." : "No customers yet. Add one with New customer, or connect Tally to bring in your ledgers."}</td></tr>
              )}
              {parties
                .filter((p) => !q || [p.name, p.area_name, p.city_name, p.party_code, p.phone, p.pincode, p.gstin].some((x) => (x || "").toLowerCase().includes(q)))
                .map((p) => (
                  <tr
                    key={p.id}
                    onClick={() =>
                      setDetail({
                        title: `${p.name} (${p.party_code})`,
                        rows: [
                          ["Address", [p.address_line1, p.address_line2, p.area_name, p.city_name, p.pincode].filter(Boolean).join(", ") || "—"],
                          ["Contact", [p.contact_person, p.phone, p.alt_phone, p.email].filter(Boolean).join(" · ") || "—"],
                          ["GST", p.gstin ? `${p.gstin} (${(p.gst_registration_type || "REGULAR").toLowerCase()})` : `Unregistered · ${stateName(p.state_code)}`],
                          ["Credit days", p.credit_days != null ? `${p.credit_days} days` : "—"],
                          ["Open Receivables", fmtINR(p.open_due)],
                          ["Credit Limit", fmtINR(p.credit_limit)],
                          ["Days Since Last Order", `${p.days_since_order}d`],
                          ["Geofence Radius", `${p.geo_radius_m}m`],
                          ["Tally", tallyStatusText(p.tally_status, p.tally_error)],
                          ["Credit hold", p.credit_hold ? `Yes${p.credit_hold_note ? ` (${p.credit_hold_note})` : ""}` : "No"],
                        ],
                        edit: { kind: "parties", id: p.id, fields: partyEditFields(p, office) },
                      })
                    }
                    className="cursor-pointer hover:bg-slate-50"
                  >
                    <td className="px-3 py-2 font-mono">{p.party_code}</td>
                    <td className="px-3 py-2 font-semibold">
                      {p.name}{" "}
                      <TallyBadge
                        status={p.tally_status}
                        error={p.tally_error}
                        onAction={(a) => void tallyAction("parties", p.id, a)}
                      />
                    </td>
                    <td className="px-3 py-2">{p.city_name} · {p.area_name}</td>
                    <td className="tabular-nums px-3 py-2">{p.days_since_order}d ago</td>
                    <td className="tabular-nums px-3 py-2 text-right font-semibold text-amber-700">{fmtINR(p.open_due)}</td>
                    <td className="tabular-nums px-3 py-2 text-right">{fmtINR(p.credit_limit)}</td>
                  </tr>
                ))}
            </tbody>
          </table>
        </div>
      )}

      {subTab === "items" && (
        <div className="grid gap-4 md:grid-cols-2">
          <div className="overflow-x-auto rounded-xl border border-slate-200 bg-white">
            <table className="w-full text-left text-xs">
              <thead className="bg-slate-50 text-slate-500">
                <tr><th className="px-3 py-2">SKU</th><th className="px-3 py-2">Item</th><th className="px-3 py-2">GST</th><th className="px-3 py-2 text-right">Rate</th></tr>
              </thead>
              <tbody className="divide-y divide-slate-100">
                {items.length === 0 && (
                  <tr><td colSpan={4} className="px-3 py-6 text-center text-slate-500">{loadFailed ? "Could not load this list. Use Retry above." : "No items yet. Add one with New item, or connect Tally to bring in your stock items."}</td></tr>
                )}
                {items.filter((it) => !q || [it.name, it.sku, it.brand, it.barcode].some((x) => (x || "").toLowerCase().includes(q))).map((it) => (
                  <tr
                    key={it.id}
                    onClick={() =>
                      setDetail({
                        title: `${it.name} (${it.sku})`,
                        rows: [
                          ["Stock Group", it.stock_group],
                          ["GST Rate", `${it.gst_rate}%${it.gst_rate === 0 ? " (exempt)" : ""}`],
                          ["HSN", it.hsn_code || "—"],
                          ["Brand", it.brand || "—"],
                          ["MRP", it.mrp != null ? fmtINR(it.mrp) : "—"],
                          ["Barcode", it.barcode || "—"],
                          ["Units", describeUnits(it)],
                          ["Wholesale Rate", fmtINR(it.wholesale_rate)],
                          ["Tally", tallyStatusText(it.tally_status, it.tally_error)],
                        ],
                        edit: { kind: "items", id: it.id, fields: itemEditFields(it) },
                      })
                    }
                    className="cursor-pointer hover:bg-slate-50"
                  >
                    <td className="px-3 py-2 font-mono">{it.sku}</td>
                    <td className="px-3 py-2 font-semibold">
                      {it.name}{" "}
                      <TallyBadge
                        status={it.tally_status}
                        error={it.tally_error}
                        onAction={(a) => a === "retry" && void tallyAction("items", it.id, a)}
                      />
                    </td>
                    <td className="tabular-nums px-3 py-2">{it.gst_rate}%</td>
                    <td className="tabular-nums px-3 py-2 text-right">{fmtINR(it.wholesale_rate)}/{unitInfoOf(it).rateUnit}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <div className="overflow-x-auto rounded-xl border border-slate-200 bg-white">
            <table className="w-full text-left text-xs">
              <thead className="bg-slate-50 text-slate-500">
                <tr><th className="px-3 py-2">Batch (earliest expiry first)</th><th className="px-3 py-2">Item</th><th className="px-3 py-2">Expiry</th><th className="px-3 py-2 text-right">Avail / Res</th></tr>
              </thead>
              <tbody className="divide-y divide-slate-100">
                {batches.map((b) => (
                  <tr key={b.id}>
                    <td className="px-3 py-2 font-mono">{b.batch_code}</td>
                    <td className="px-3 py-2">{b.item_name}</td>
                    <td className="tabular-nums px-3 py-2">{b.expiry_date || "—"}</td>
                    <td className="tabular-nums px-3 py-2 text-right">{b.available_boxes} / {b.reserved_boxes} Bx</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      )}

      {detail && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-slate-900/50 p-4">
          <div role="dialog" aria-modal="true" aria-label={detail.title} className={`max-h-[90vh] w-full overflow-y-auto rounded-2xl bg-white p-5 shadow-xl ${detail.edit ? "max-w-2xl" : "max-w-md"}`}>
            <div className="mb-3 flex items-center justify-between">
              <strong className="text-sm text-brand-navy">{detail.title}</strong>
              <button onClick={() => setDetail(null)} className="rounded p-1 hover:bg-slate-100">
                <X className="h-4 w-4" />
              </button>
            </div>
            <div className="space-y-2 text-xs">
              {detail.rows.map(([k, v]) => (
                <div key={k} className="flex justify-between gap-4 border-b border-slate-100 pb-1.5">
                  <span className="shrink-0 text-slate-500">{k}</span>
                  <span className="text-right font-medium text-slate-900">{v}</span>
                </div>
              ))}
            </div>
            {detail.edit && (() => {
              const fields = detail.edit.fields;
              const errs = Object.fromEntries(fields.map((f) => [f.key, f.check ? f.check(editValues[f.key] ?? "", editValues) : ""]));
              const changed = fields.some((f) => (editValues[f.key] ?? "") !== f.value);
              const groups = Array.from(new Set(fields.map((f) => f.group || "")));
              return (
                <form
                  noValidate
                  className="mt-4 space-y-4 border-t border-slate-200 pt-4"
                  onSubmit={(e) => {
                    e.preventDefault();
                    if (Object.values(errs).some(Boolean)) return;
                    void saveEdit();
                  }}
                >
                  {groups.map((g) => (
                    <FieldSection key={g} title={g || "Edit"} cols={2}>
                      {fields
                        .filter((f) => (f.group || "") === g)
                        .map((f) => {
                          const val = editValues[f.key] ?? "";
                          const setVal = (x: string) => setEditValues((v) => ({ ...v, [f.key]: f.tidy ? f.tidy(x) : x }));
                          // Show an error once the value differs from what was saved.
                          const err = val !== f.value ? errs[f.key] : "";
                          return f.type === "select" ? (
                            <SelectField key={f.key} label={f.label} value={val} onChange={setVal} options={f.options || []} hint={err || f.hint} />
                          ) : (
                            <Field
                              key={f.key}
                              label={f.label}
                              type={f.type === "tel" || f.type === "email" ? f.type : "text"}
                              inputMode={f.inputMode}
                              value={val}
                              onChange={setVal}
                              error={err}
                              hint={f.hint}
                              spellCheck={f.tidy ? false : undefined}
                            />
                          );
                        })}
                    </FieldSection>
                  ))}
                  <p className="text-xs text-slate-500">
                    Name, phone, address, GST, PAN, credit limit, group, HSN and rate go to Tally on the next sync. If Tally changed the same
                    money or tax field meanwhile, it waits in the Sync Center for a decision.
                  </p>
                  <div className="flex justify-end gap-2">
                    <button type="button" onClick={() => setDetail(null)} className="btn-secondary rounded-lg px-3 py-2 text-sm">
                      Cancel
                    </button>
                    <button type="submit" disabled={!changed} className="btn-primary rounded-lg px-4 py-2 text-sm">
                      Save changes
                    </button>
                  </div>
                </form>
              );
            })()}
          </div>
        </div>
      )}
    </div>
  );
}

/** "1 Case = 144 Pcs · 1 Box = 12 Pcs" for an item's larger units. */
function describeUnits(it: StockItem): string {
  const info = unitInfoOf(it);
  const big = info.units.filter((u) => u.factor !== 1);
  return big.length ? big.map((u) => `1 ${u.name} = ${u.factor} ${info.baseUnit}`).join(" · ") : info.baseUnit;
}

interface EditField {
  key: string;
  label: string;
  value: string;
  numeric?: boolean;
  /** Heading the field is shown under. */
  group?: string;
  type?: "text" | "tel" | "email" | "select";
  options?: [string, string][];
  inputMode?: React.HTMLAttributes<HTMLInputElement>["inputMode"];
  /** Tidies what is typed (upper case, digits only). */
  tidy?: (v: string) => string;
  /** Returns an error message for the value, given all the values. */
  check?: (v: string, all: Record<string, string>) => string;
  hint?: string;
}

interface EditSpec {
  kind: "parties" | "items";
  id: string;
  fields: EditField[];
}

const money = (v: string) => v.replace(/[^0-9.]/g, "");

/** Edit fields for a customer; office-only ones are left out for others. */
function partyEditFields(p: Party, office: boolean): EditField[] {
  const shop = "Shop and contact", addr = "Address", tax = "GST and credit", ob = "OrderBeat only";
  const f: (EditField & { officeOnly?: boolean })[] = [
    { group: shop, key: "name", label: "Shop name", value: p.name, check: (v) => (v.trim() ? "" : "Enter the shop name") },
    { group: shop, key: "contact_person", label: "Contact person", value: p.contact_person || "" },
    { group: shop, key: "phone", label: "Mobile", value: p.phone || "", type: "tel", inputMode: "tel", check: check.phone },
    { group: shop, key: "alt_phone", label: "Second phone", value: p.alt_phone || "", type: "tel", inputMode: "tel", check: check.phone },
    { group: shop, key: "email", label: "Email", value: p.email || "", type: "email", inputMode: "email", check: check.email },
    { group: addr, key: "address_line1", label: "Address line 1", value: p.address_line1 || "" },
    { group: addr, key: "address_line2", label: "Address line 2", value: p.address_line2 || "" },
    { group: addr, key: "area_name", label: "Area / beat", value: p.area_name },
    { group: addr, key: "city_name", label: "City", value: p.city_name },
    { group: addr, key: "pincode", label: "PIN code", value: p.pincode || "", inputMode: "numeric", tidy: (v) => digits(v).slice(0, 6), check: check.pincode },
    { group: addr, key: "state_code", label: "State", value: p.state_code || "", type: "select", options: GST_STATES.map(([c, n]) => [c, `${n} (${c})`]), officeOnly: true, hint: "Decides CGST + SGST or IGST" },
    { group: tax, key: "gstin", label: "GSTIN", value: p.gstin || "", tidy: (v) => code(v).slice(0, 15), check: (v, all) => check.gstin(v, all.state_code), officeOnly: true },
    { group: tax, key: "gst_registration_type", label: "GST registration", value: p.gst_registration_type || (p.gstin ? "REGULAR" : "UNREGISTERED"), type: "select", options: REG_TYPES, officeOnly: true,
      check: (v, all) => (v !== "UNREGISTERED" && !all.gstin ? "Needs a GSTIN" : v === "UNREGISTERED" && all.gstin ? "A shop with a GSTIN is registered" : "") },
    { group: tax, key: "pan", label: "PAN", value: p.pan || "", tidy: (v) => code(v).slice(0, 10), check: check.pan, officeOnly: true },
    { group: tax, key: "credit_limit", label: "Credit limit (₹)", value: String(p.credit_limit), numeric: true, inputMode: "decimal", tidy: money, officeOnly: true },
    { group: tax, key: "credit_days", label: "Credit days", value: String(p.credit_days ?? ""), numeric: true, inputMode: "numeric", tidy: (v) => digits(v).slice(0, 3), officeOnly: true },
    { group: tax, key: "credit_hold_note", label: "Credit hold note", value: p.credit_hold_note || "", officeOnly: true, hint: "A note puts the shop on hold" },
    { group: ob, key: "price_list", label: "Price list", value: p.price_list || "", officeOnly: true },
    { group: ob, key: "shop_type", label: "Shop type", value: p.shop_type || "" },
    { group: ob, key: "owner_group", label: "Owner group", value: p.owner_group || "", officeOnly: true, hint: "Linked shops share one credit limit" },
  ];
  return f.filter((x) => office || !x.officeOnly);
}

/** Edit fields for an item; cost only when the list sent it (office). */
function itemEditFields(it: StockItem): EditField[] {
  const item = "Item", gst = "GST", price = "Price and stock";
  const rates: [string, string][] = GST_RATES.map((r) => [String(r), r === 0 ? "0% (exempt)" : `${r}%`]);
  if (!GST_RATES.includes(it.gst_rate)) rates.push([String(it.gst_rate), `${it.gst_rate}%`]);
  const unit = unitInfoOf(it).rateUnit;
  const f: EditField[] = [
    { group: item, key: "name", label: "Item name", value: it.name, check: (v) => (v.trim() ? "" : "Enter the item name") },
    { group: item, key: "stock_group", label: "Stock group", value: it.stock_group },
    { group: item, key: "brand", label: "Brand", value: it.brand || "" },
    { group: item, key: "barcode", label: "Barcode", value: it.barcode || "", inputMode: "numeric", tidy: (v) => digits(v).slice(0, 14), check: check.barcode },
    { group: gst, key: "hsn_code", label: "HSN code", value: it.hsn_code || "", inputMode: "numeric", tidy: (v) => digits(v).slice(0, 8), check: check.hsn },
    { group: gst, key: "gst_rate", label: "GST rate", value: String(it.gst_rate), numeric: true, type: "select", options: rates },
    { group: price, key: "wholesale_rate", label: `Rate per ${unit} (₹)`, value: String(it.wholesale_rate), numeric: true, inputMode: "decimal", tidy: money,
      check: (v) => (Number(v) > 0 ? "" : "Enter the rate") },
    { group: price, key: "mrp", label: "MRP per piece (₹)", value: it.mrp != null ? String(it.mrp) : "", numeric: true, inputMode: "decimal", tidy: money },
    { group: price, key: "reorder_level", label: `Reorder below (${unit})`, value: it.reorder_level != null ? String(it.reorder_level) : "", numeric: true, inputMode: "decimal", tidy: money },
  ];
  if (it.cost_rate !== undefined) {
    f.push({ group: price, key: "cost_rate", label: `Cost per ${unit} (₹)`, value: it.cost_rate != null ? String(it.cost_rate) : "", numeric: true, inputMode: "decimal", tidy: money });
  }
  return f;
}

function tallyStatusText(status?: TallyStatus, error?: string): string {
  switch (status) {
    case "NEEDS_REVIEW":
      return "Changed in both OrderBeat and Tally: decide in the Sync Center";
    case "PENDING_TALLY":
      return "Being created in Tally (next sync)";
    case "NEEDS_APPROVAL":
      return "Waiting for approval before it goes to Tally";
    case "FAILED":
      return `Tally refused it: ${error || "unknown reason"}`;
    default:
      return "In Tally";
  }
}

/** Small status pill; nothing is shown for records already in Tally. */
function TallyBadge({
  status,
  error,
  onAction,
}: {
  status?: TallyStatus;
  error?: string;
  onAction: (action: "approve" | "retry") => void;
}) {
  if (!status || status === "IN_TALLY") return null;
  const styles: Record<string, string> = {
    PENDING_TALLY: "bg-sky-50 text-sky-700 border-sky-200",
    NEEDS_APPROVAL: "bg-amber-50 text-amber-800 border-amber-200",
    FAILED: "bg-rose-50 text-rose-700 border-rose-200",
    NEEDS_REVIEW: "bg-teal-50 text-teal-700 border-teal-200",
  };
  const labels: Record<string, string> = {
    PENDING_TALLY: "Updating Tally",
    NEEDS_APPROVAL: "Needs approval",
    FAILED: "Tally error",
    NEEDS_REVIEW: "Needs review",
  };
  const action = status === "NEEDS_APPROVAL" ? "approve" : status === "FAILED" ? "retry" : null;
  return (
    <span className={`ml-1 inline-flex items-center gap-1 rounded-full border px-2 py-0.5 text-[12px] font-semibold ${styles[status]}`} title={error || tallyStatusText(status)}>
      {labels[status]}
      {action && (
        <button
          type="button"
          onClick={(e) => {
            e.stopPropagation();
            onAction(action);
          }}
          className="underline"
        >
          {action === "approve" ? "Approve" : "Retry"}
        </button>
      )}
    </span>
  );
}
