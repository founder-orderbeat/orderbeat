"use client";

import { useEffect, useState } from "react";
import { Plus, CheckCircle2, PauseCircle, X, Printer } from "lucide-react";
import { apiFetch, fmtINR, Party, StockBatch, StockItem, TallyStatus, Voucher } from "@/lib/api";
import { formatQty, toQuantities, unitInfoOf } from "@/lib/units";

interface Props {
  token: string;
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
}

export type DirTab = "parties" | "items" | "orders" | "invoices" | "receipts";

export function DirectoryTab({
  token,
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
}: Props) {
  const [subTab, setSubTab] = useState<DirTab>("orders");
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
  const [orderPartyId, setOrderPartyId] = useState(parties[0]?.id || "");
  const [orderSku, setOrderSku] = useState(items[0]?.sku || "SKU-TEA-500");
  // Quantity per unit of the selected item, e.g. { Case: 2, Box: 3 }.
  const [orderQty, setOrderQty] = useState<Record<string, number>>({});

  const [showReceiptForm, setShowReceiptForm] = useState(false);
  const [rcpPartyId, setRcpPartyId] = useState(parties[0]?.id || "");
  const [rcpAmt, setRcpAmt] = useState(10000);
  const [rcpMode, setRcpMode] = useState("UPI");
  const [rcpAgst, setRcpAgst] = useState("ON_ACCOUNT");

  useEffect(() => {
    if (!orderPartyId && parties[0]?.id) setOrderPartyId(parties[0].id);
    if (!rcpPartyId && parties[0]?.id) setRcpPartyId(parties[0].id);
  }, [orderPartyId, rcpPartyId, parties]);

  useEffect(() => {
    if ((!orderSku || !items.some((i) => i.sku === orderSku)) && items[0]?.sku) {
      setOrderSku(items[0].sku);
    }
  }, [orderSku, items]);

  const orderItem = items.find((i) => i.sku === orderSku);
  const orderUnits = unitInfoOf(orderItem || { box_qty: 1 });
  // A different item has different units: start its quantities fresh.
  useEffect(() => setOrderQty({}), [orderSku]);

  const [showPartyForm, setShowPartyForm] = useState(false);
  const [newPartyName, setNewPartyName] = useState("");
  const [newPartyCity, setNewPartyCity] = useState("Bengaluru");
  const [newPartyArea, setNewPartyArea] = useState("Indiranagar East");
  const [newPartyGstin, setNewPartyGstin] = useState("");
  const [newPartyCredit, setNewPartyCredit] = useState(50000);

  const [showItemForm, setShowItemForm] = useState(false);
  const [newItemName, setNewItemName] = useState("");
  const [newItemGroup, setNewItemGroup] = useState("Beverages");
  const [newItemRate, setNewItemRate] = useState(1500);
  const [newItemBoxes, setNewItemBoxes] = useState(40);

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

  async function submitOrder(e: React.FormEvent) {
    e.preventDefault();
    try {
      const res = await apiFetch<{
        voucher_number: string;
        workflow_state: string;
        net_amount: number;
      }>(
        "/v1/orders",
        {
          method: "POST",
          body: JSON.stringify({
            party_id: orderPartyId || parties[0]?.id,
            lines: [{ sku: orderSku, quantities: toQuantities(orderQty) }],
          }),
        },
        token
      );
      onToast(`Created ${res.voucher_number} (${res.workflow_state}) · ${fmtINR(res.net_amount)}`);
      setShowOrderForm(false);
      onRefresh();
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Order failed");
    }
  }

  async function submitReceipt(e: React.FormEvent) {
    e.preventDefault();
    try {
      const res = await apiFetch<{ voucher_number: string }>(
        "/v1/receipts",
        {
          method: "POST",
          body: JSON.stringify({
            party_id: rcpPartyId || parties[0]?.id,
            amount: Number(rcpAmt),
            payment_mode: rcpMode,
            agst_ref_number: rcpAgst,
          }),
        },
        token
      );
      onToast(`Posted receipt ${res.voucher_number} (${rcpAgst})`);
      setShowReceiptForm(false);
      onRefresh();
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Receipt failed");
    }
  }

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

  async function submitParty(e: React.FormEvent) {
    e.preventDefault();
    try {
      const res = await apiFetch<{ party_code: string; name: string }>(
        "/v1/parties",
        {
          method: "POST",
          body: JSON.stringify({
            name: newPartyName,
            city_name: newPartyCity,
            area_name: newPartyArea,
            gstin: newPartyGstin,
            credit_limit: Number(newPartyCredit),
          }),
        },
        token
      );
      onToast(`Registered ${res.name} (${res.party_code}).`);
      setNewPartyName("");
      setShowPartyForm(false);
      onRefresh();
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Party creation failed");
    }
  }

  async function submitItem(e: React.FormEvent) {
    e.preventDefault();
    try {
      const res = await apiFetch<{ sku: string; name: string }>(
        "/v1/items",
        {
          method: "POST",
          body: JSON.stringify({
            name: newItemName,
            stock_group: newItemGroup,
            wholesale_rate: Number(newItemRate),
            opening_boxes: Number(newItemBoxes),
          }),
        },
        token
      );
      onToast(`Created item ${res.name} (${res.sku}).`);
      setNewItemName("");
      setShowItemForm(false);
      onRefresh();
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Item creation failed");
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
              ["parties", `Customers / Parties (${parties.length})`],
              ["items", `Stock Items & Batches (${items.length})`],
              ["orders", `Sales Orders (${orderTotal ?? ordersList.length})`],
              ["invoices", `Sales Invoices (${invoiceTotal ?? invoicesList.length})`],
              ["receipts", `Receipts & Agst Ref (${receiptTotal ?? receiptsList.length})`],
            ] as [DirTab, string][]
          ).map(([k, label]) => (
            <button
              key={k}
              onClick={() => {
                setSubTab(k);
                onTabChange?.(k);
              }}
              className={`rounded-lg px-3 py-1.5 text-xs font-semibold ${
                subTab === k
                  ? "bg-[#0f2744] text-white"
                  : "border border-slate-200 bg-white text-slate-700 hover:bg-slate-50"
              }`}
            >
              {label}
            </button>
          ))}
        </div>

        <div className="flex flex-wrap gap-2">
          <button
            onClick={() => setShowPartyForm((v) => !v)}
            className="flex items-center gap-1 rounded-lg border border-slate-300 bg-white px-3 py-1.5 text-xs font-semibold text-slate-700 hover:bg-slate-50"
          >
            <Plus className="h-3.5 w-3.5" /> New Customer
          </button>
          <button
            onClick={() => setShowItemForm((v) => !v)}
            className="flex items-center gap-1 rounded-lg border border-slate-300 bg-white px-3 py-1.5 text-xs font-semibold text-slate-700 hover:bg-slate-50"
          >
            <Plus className="h-3.5 w-3.5" /> New Stock Item
          </button>
          <button
            onClick={() => setShowOrderForm((v) => !v)}
            className="flex items-center gap-1 rounded-lg bg-teal-700 px-3 py-1.5 text-xs font-semibold text-white hover:bg-teal-800"
          >
            <Plus className="h-3.5 w-3.5" /> New Sales Order
          </button>
          <button
            onClick={() => setShowReceiptForm((v) => !v)}
            className="flex items-center gap-1 rounded-lg border border-slate-300 bg-white px-3 py-1.5 text-xs font-semibold text-slate-700 hover:bg-slate-50"
          >
            <Plus className="h-3.5 w-3.5" /> Record Receipt
          </button>
        </div>
      </div>

      {showPartyForm && (
        <form onSubmit={submitParty} className="grid gap-2 rounded-xl border border-slate-200 bg-slate-50 p-4 sm:grid-cols-6">
          <input value={newPartyName} onChange={(e) => setNewPartyName(e.target.value)} placeholder="Shop Name *" required className="rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs sm:col-span-2" />
          <input value={newPartyCity} onChange={(e) => setNewPartyCity(e.target.value)} placeholder="City" className="rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs" />
          <input value={newPartyArea} onChange={(e) => setNewPartyArea(e.target.value)} placeholder="Area" className="rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs" />
          <input value={newPartyGstin} onChange={(e) => setNewPartyGstin(e.target.value)} placeholder="GSTIN" className="rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 font-mono text-xs" />
          <button type="submit" className="rounded-lg bg-[#0f2744] px-3 py-1.5 text-xs font-semibold text-white">Save Customer</button>
        </form>
      )}

      {showItemForm && (
        <form onSubmit={submitItem} className="grid gap-2 rounded-xl border border-slate-200 bg-slate-50 p-4 sm:grid-cols-5">
          <input value={newItemName} onChange={(e) => setNewItemName(e.target.value)} placeholder="Item Name *" required className="rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs sm:col-span-2" />
          <input value={newItemGroup} onChange={(e) => setNewItemGroup(e.target.value)} placeholder="Group" className="rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs" />
          <input type="number" value={newItemRate} onChange={(e) => setNewItemRate(Number(e.target.value))} placeholder="Rate" className="rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs" />
          <button type="submit" className="rounded-lg bg-[#0f2744] px-3 py-1.5 text-xs font-semibold text-white">Save Stock Item</button>
        </form>
      )}

      {showOrderForm && (
        <form onSubmit={submitOrder} className="grid gap-3 rounded-xl border border-teal-200 bg-teal-50/50 p-4 sm:grid-cols-4">
          <select value={orderPartyId || parties[0]?.id || ""} onChange={(e) => setOrderPartyId(e.target.value)} className="rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs">
            {parties.map((p) => (
              <option key={p.id} value={p.id}>{p.name} (Due {fmtINR(p.open_due)})</option>
            ))}
          </select>
          <select value={orderSku} onChange={(e) => setOrderSku(e.target.value)} className="rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs">
            {items.map((it) => (
              <option key={it.id} value={it.sku}>{it.name} ({fmtINR(it.wholesale_rate)}/{unitInfoOf(it).rateUnit})</option>
            ))}
          </select>
          <div className="flex flex-wrap items-center gap-2">
            {orderUnits.units.map((u) => (
              <label key={u.name} className="flex items-center gap-1 text-xs text-slate-600">
                <input
                  type="number"
                  min={0}
                  step="any"
                  value={orderQty[u.name] ?? ""}
                  onChange={(e) => setOrderQty((q) => ({ ...q, [u.name]: Math.max(0, Number(e.target.value) || 0) }))}
                  className="w-16 rounded-lg border border-slate-300 bg-white px-2 py-1.5 text-xs"
                  aria-label={`Quantity in ${u.name}`}
                />
                {u.name}
              </label>
            ))}
          </div>
          <button
            type="submit"
            disabled={toQuantities(orderQty).length === 0}
            className="rounded-lg bg-[#0f2744] px-3 py-1.5 text-xs font-semibold text-white disabled:opacity-50"
          >
            Confirm &amp; Queue Order{toQuantities(orderQty).length ? ` · ${formatQty(orderUnits, orderQty)}` : ""}
          </button>
        </form>
      )}

      {showReceiptForm && (
        <form onSubmit={submitReceipt} className="grid gap-3 rounded-xl border border-slate-200 bg-slate-50 p-4 sm:grid-cols-5">
          <select value={rcpPartyId || parties[0]?.id || ""} onChange={(e) => setRcpPartyId(e.target.value)} className="rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs">
            {parties.map((p) => (
              <option key={p.id} value={p.id}>{p.name}</option>
            ))}
          </select>
          <input type="number" value={rcpAmt} onChange={(e) => setRcpAmt(Number(e.target.value))} className="rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs" />
          <select value={rcpMode} onChange={(e) => setRcpMode(e.target.value)} className="rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs">
            <option value="UPI">UPI</option>
            <option value="CASH">CASH</option>
            <option value="NEFT">NEFT</option>
          </select>
          <input value={rcpAgst} onChange={(e) => setRcpAgst(e.target.value)} placeholder="Agst Ref Inv #" className="rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 font-mono text-xs" />
          <button type="submit" className="rounded-lg bg-teal-700 px-3 py-1.5 text-xs font-semibold text-white">Post Receipt &amp; Knock Off</button>
        </form>
      )}

      <div className="flex flex-wrap items-center gap-2 rounded-xl border border-slate-200 bg-slate-50 p-3 text-xs">
        <input
          value={search}
          onChange={(e) => setSearch(e.target.value)}
          placeholder="Search party, SKU, voucher #..."
          className="min-w-[200px] flex-1 rounded-lg border border-slate-300 bg-white px-3 py-1.5"
        />
        {isTxTab && (
          <>
            <input type="date" value={dateFrom} onChange={(e) => setDateFrom(e.target.value)} className="rounded-lg border border-slate-300 bg-white px-2 py-1" />
            <span className="text-slate-400">to</span>
            <input type="date" value={dateTo} onChange={(e) => setDateTo(e.target.value)} className="rounded-lg border border-slate-300 bg-white px-2 py-1" />
            <button type="button" onClick={() => applyPreset("today")} className="rounded border border-slate-300 bg-white px-2 py-1 font-medium">Today</button>
            <button type="button" onClick={() => applyPreset("7d")} className="rounded border border-slate-300 bg-white px-2 py-1 font-medium">7D</button>
            <button type="button" onClick={() => applyPreset("all")} className="rounded border border-slate-300 bg-white px-2 py-1 font-medium">All</button>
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
                    <td className="whitespace-nowrap px-3 py-2 font-mono">{v.voucher_date}</td>
                    <td className="px-3 py-2 font-mono font-semibold text-[#0f2744]">{v.voucher_number}</td>
                    <td className="px-3 py-2 font-mono text-[11px] text-slate-500">{v.origin_mode}</td>
                    <td className="px-3 py-2">{v.party_name || "—"}</td>
                    <td className="px-3 py-2">
                      <span className={`rounded-full px-2 py-0.5 text-[11px] font-semibold ${v.workflow_state === "COMMITTED" ? "bg-emerald-50 text-emerald-700" : v.workflow_state === "QUARANTINED" ? "bg-rose-50 text-rose-700" : "bg-amber-50 text-amber-700"}`}>
                        {v.workflow_state}
                      </span>
                    </td>
                    <td className="px-3 py-2 font-mono text-[11px]">{v.sync_status}</td>
                    <td className="px-3 py-2 text-right font-mono font-semibold">{fmtINR(v.net_amount)}</td>
                    <td className="px-3 py-2" onClick={(e) => e.stopPropagation()}>
                      <div className="flex flex-wrap items-center gap-1">
                        {v.voucher_type === "SALES_ORDER" && v.sync_status !== "SYNCED" && v.workflow_state !== "CANCELLED" && (
                          <button
                            title="Cancel this order (only before it reaches Tally)"
                            onClick={() => void cancelOrder(v.id, v.voucher_number)}
                            className="rounded border border-rose-200 bg-white px-2 py-0.5 text-[11px] font-semibold text-rose-700 hover:bg-rose-50"
                          >
                            Cancel
                          </button>
                        )}
                        {onPrintVoucher && (
                          <button
                            onClick={() => onPrintVoucher(v.id)}
                            title="Print Voucher / PDF"
                            className="inline-flex items-center gap-1 rounded border border-slate-300 bg-white px-2 py-0.5 text-[11px] font-semibold text-[#0f2744] hover:bg-slate-50"
                          >
                            <Printer className="h-3 w-3" /> Print
                          </button>
                        )}
                        {(v.workflow_state === "DRAFT" || v.workflow_state === "PENDING_APPROVAL") && (
                          <>
                            <button onClick={() => actVoucher(v.id, "approve")} className="inline-flex items-center gap-1 rounded bg-emerald-600 px-2 py-0.5 text-[11px] font-semibold text-white">
                              <CheckCircle2 className="h-3 w-3" /> Approve
                            </button>
                            <button onClick={() => actVoucher(v.id, "hold")} className="inline-flex items-center gap-1 rounded border border-slate-300 px-2 py-0.5 text-[11px]">
                              <PauseCircle className="h-3 w-3" /> Hold
                            </button>
                          </>
                        )}
                        {v.voucher_type === "SALES_INVOICE" && (
                          <button onClick={() => handleIrnAction(v.id)} className="rounded border border-amber-300 bg-amber-50 px-2 py-0.5 text-[11px] font-semibold text-amber-800">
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
              {parties
                .filter((p) => !q || p.name.toLowerCase().includes(q) || p.area_name.toLowerCase().includes(q))
                .map((p) => (
                  <tr
                    key={p.id}
                    onClick={() =>
                      setDetail({
                        title: `${p.name} (${p.party_code})`,
                        rows: [
                          ["Territory", `${p.city_name} · ${p.area_name}`],
                          ["Open Receivables", fmtINR(p.open_due)],
                          ["Credit Limit", fmtINR(p.credit_limit)],
                          ["Days Since Last Order", `${p.days_since_order}d`],
                          ["Geofence Radius", `${p.geo_radius_m}m`],
                          ["Tally", tallyStatusText(p.tally_status, p.tally_error)],
                          ["Credit hold", p.credit_hold ? `Yes${p.credit_hold_note ? ` (${p.credit_hold_note})` : ""}` : "No"],
                        ],
                        edit: {
                          kind: "parties",
                          id: p.id,
                          fields: [
                            { key: "name", label: "Name", value: p.name },
                            { key: "phone", label: "Phone", value: p.phone || "" },
                            { key: "gstin", label: "GSTIN", value: p.gstin || "" },
                            { key: "credit_limit", label: "Credit limit", value: String(p.credit_limit), numeric: true },
                            { key: "city_name", label: "City (OrderBeat only)", value: p.city_name },
                            { key: "area_name", label: "Area / beat (OrderBeat only)", value: p.area_name },
                            { key: "price_list", label: "Price list (OrderBeat only)", value: p.price_list || "" },
                            { key: "shop_type", label: "Shop type (OrderBeat only)", value: p.shop_type || "" },
                            { key: "owner_group", label: "Owner group (linked shops share credit)", value: p.owner_group || "" },
                            { key: "credit_hold_note", label: "Credit hold note", value: p.credit_hold_note || "" },
                          ],
                        },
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
                    <td className="px-3 py-2 font-mono">{p.days_since_order}d ago</td>
                    <td className="px-3 py-2 text-right font-mono font-semibold text-amber-700">{fmtINR(p.open_due)}</td>
                    <td className="px-3 py-2 text-right font-mono">{fmtINR(p.credit_limit)}</td>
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
                {items.filter((it) => !q || it.name.toLowerCase().includes(q) || it.sku.toLowerCase().includes(q)).map((it) => (
                  <tr
                    key={it.id}
                    onClick={() =>
                      setDetail({
                        title: `${it.name} (${it.sku})`,
                        rows: [
                          ["Stock Group", it.stock_group],
                          ["GST Rate", `${it.gst_rate}%`],
                          ["Units", describeUnits(it)],
                          ["Wholesale Rate", fmtINR(it.wholesale_rate)],
                          ["Tally", tallyStatusText(it.tally_status, it.tally_error)],
                        ],
                        edit: {
                          kind: "items",
                          id: it.id,
                          fields: [
                            { key: "name", label: "Name", value: it.name },
                            { key: "stock_group", label: "Stock group", value: it.stock_group },
                            { key: "hsn_code", label: "HSN", value: it.hsn_code || "" },
                            { key: "gst_rate", label: "GST %", value: String(it.gst_rate), numeric: true },
                            { key: "wholesale_rate", label: `Rate per ${unitInfoOf(it).rateUnit}`, value: String(it.wholesale_rate), numeric: true },
                          ],
                        },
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
                    <td className="px-3 py-2 font-mono">{it.gst_rate}%</td>
                    <td className="px-3 py-2 text-right font-mono">{fmtINR(it.wholesale_rate)}/{unitInfoOf(it).rateUnit}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <div className="overflow-x-auto rounded-xl border border-slate-200 bg-white">
            <table className="w-full text-left text-xs">
              <thead className="bg-slate-50 text-slate-500">
                <tr><th className="px-3 py-2">FEFO Batch</th><th className="px-3 py-2">Item</th><th className="px-3 py-2">Expiry</th><th className="px-3 py-2 text-right">Avail / Res</th></tr>
              </thead>
              <tbody className="divide-y divide-slate-100">
                {batches.map((b) => (
                  <tr key={b.id}>
                    <td className="px-3 py-2 font-mono">{b.batch_code}</td>
                    <td className="px-3 py-2">{b.item_name}</td>
                    <td className="px-3 py-2 font-mono">{b.expiry_date || "—"}</td>
                    <td className="px-3 py-2 text-right font-mono">{b.available_boxes} / {b.reserved_boxes} Bx</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      )}

      {detail && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-slate-900/50 p-4">
          <div className="w-full max-w-md rounded-2xl bg-white p-5 shadow-xl">
            <div className="mb-3 flex items-center justify-between">
              <strong className="text-sm text-[#0f2744]">{detail.title}</strong>
              <button onClick={() => setDetail(null)} className="rounded p-1 hover:bg-slate-100">
                <X className="h-4 w-4" />
              </button>
            </div>
            <div className="space-y-2 text-xs">
              {detail.rows.map(([k, v]) => (
                <div key={k} className="flex justify-between border-b border-slate-100 pb-1.5">
                  <span className="text-slate-500">{k}</span>
                  <span className="font-mono font-semibold text-[#0f2744]">{v}</span>
                </div>
              ))}
            </div>
            {detail.edit && (
              <form
                className="mt-4 space-y-2 border-t border-slate-200 pt-3 text-xs"
                onSubmit={(e) => {
                  e.preventDefault();
                  void saveEdit();
                }}
              >
                <div className="font-semibold text-slate-600">Edit</div>
                {detail.edit.fields.map((f) => (
                  <label key={f.key} className="flex items-center justify-between gap-3">
                    <span className="text-slate-500">{f.label}</span>
                    <input
                      type={f.numeric ? "number" : "text"}
                      step="any"
                      value={editValues[f.key] ?? ""}
                      onChange={(e) => setEditValues((v) => ({ ...v, [f.key]: e.target.value }))}
                      className="w-48 rounded-lg border border-slate-300 px-2 py-1"
                    />
                  </label>
                ))}
                <p className="text-[11px] text-slate-500">
                  Changes to name, phone, GSTIN, credit limit, group, HSN, GST and rate are sent to Tally on the next sync.
                  If Tally changed the same money or tax field meanwhile, it waits in the Sync Center for a decision.
                </p>
                <button type="submit" className="rounded-lg bg-[#0f2744] px-3 py-1.5 font-semibold text-white">
                  Save
                </button>
              </form>
            )}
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

interface EditSpec {
  kind: "parties" | "items";
  id: string;
  fields: { key: string; label: string; value: string; numeric?: boolean }[];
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
    NEEDS_REVIEW: "bg-violet-50 text-violet-700 border-violet-200",
  };
  const labels: Record<string, string> = {
    PENDING_TALLY: "Updating Tally",
    NEEDS_APPROVAL: "Needs approval",
    FAILED: "Tally error",
    NEEDS_REVIEW: "Needs review",
  };
  const action = status === "NEEDS_APPROVAL" ? "approve" : status === "FAILED" ? "retry" : null;
  return (
    <span className={`ml-1 inline-flex items-center gap-1 rounded-full border px-2 py-0.5 text-[10px] font-semibold ${styles[status]}`} title={error || tallyStatusText(status)}>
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
