"use client";

import { Suspense, useCallback, useEffect, useRef, useState } from "react";
import { useRouter, useSearchParams } from "next/navigation";
import { Printer, X } from "lucide-react";
import { AppShell } from "@/components/AppShell";
import { EinvoicePanel, EinvoiceQR } from "@/components/ops/EinvoicePanel";
import { DirectoryTab, DirTab } from "@/components/ops/DirectoryTab";
import { firstLoadError, LoadErrorBanner } from "@/components/LoadErrorBanner";
import { brandFill } from "@/lib/brand";
import { useAuth } from "@/lib/auth-context";
import { stateName } from "@/lib/gst";
import { apiFetch, fmtExact, fmtINR, Party, StockBatch, StockItem, Voucher, VoucherDetail } from "@/lib/api";

const PAGE_SIZE = 25;
const PAGER_LABEL: Record<DirTab, string> = { parties: "Customers", items: "Items", orders: "Sales orders", invoices: "Invoices", receipts: "Payments" };

/**
 * One list page of the sales area: Orders (orders + invoices), Payments,
 * Customers or Items. All four share loading, the voucher drawer and printing.
 */
export function DirectoryPage(props: DirectoryPageProps) {
  // The page reads ?q= from the address, which Next.js wants inside Suspense.
  return (
    <Suspense>
      <Directory {...props} />
    </Suspense>
  );
}

interface DirectoryPageProps {
  title: string;
  subtitle: string;
  tabs: DirTab[];
  /** More sections for this page below the list (e.g. outlet health on Customers). */
  extras?: (ctx: { token: string; role: string; toast: (m: string) => void }) => React.ReactNode;
}

type Offsets = Record<DirTab, number>;
const FIRST_PAGE: Offsets = { parties: 0, items: 0, orders: 0, invoices: 0, receipts: 0 };

function Directory({ title, subtitle, tabs, extras }: DirectoryPageProps) {
  const router = useRouter();
  const { session, loading } = useAuth();
  const [dateFrom, setDateFrom] = useState("");
  const [dateTo, setDateTo] = useState("");
  const [parties, setParties] = useState<Party[]>([]);
  const [items, setItems] = useState<StockItem[]>([]);
  const [batches, setBatches] = useState<StockBatch[]>([]);
  const [vouchers, setVouchers] = useState<Voucher[]>([]);
  const [partyTotal, setPartyTotal] = useState(0);
  const [itemTotal, setItemTotal] = useState(0);
  const [offsets, setOffsets] = useState<Offsets>(FIRST_PAGE);
  // What is typed, and (a moment later) what the lists were asked for.
  const linkQuery = useSearchParams().get("q") || "";
  const [search, setSearch] = useState(linkQuery);
  const [query, setQuery] = useState(linkQuery);
  const [shownQuery, setShownQuery] = useState("");
  const loadNo = useRef(0);
  const [activeTab, setActiveTab] = useState<DirTab>(tabs[0]);
  const [loadError, setLoadError] = useState("");
  const [orderTotal, setOrderTotal] = useState(0);
  const [invoiceTotal, setInvoiceTotal] = useState(0);
  const [receiptTotal, setReceiptTotal] = useState(0);
  const [drawerVoucher, setDrawerVoucher] = useState<VoucherDetail | null>(null);
  const [printVoucher, setPrintVoucher] = useState<VoucherDetail | null>(null);
  const [toast, setToast] = useState("");

  const showToast = useCallback((msg: string) => {
    setToast(msg);
    setTimeout(() => setToast((cur) => (cur === msg ? "" : cur)), 3600);
  }, []);

  // A message left by the page before this one (e.g. "Order SO-12 placed").
  useEffect(() => {
    const msg = sessionStorage.getItem("orderbeat_flash");
    if (!msg) return;
    sessionStorage.removeItem("orderbeat_flash");
    showToast(msg);
  }, [showToast]);

  // A search result opened while already on this page only changes the address.
  useEffect(() => {
    if (linkQuery) setSearch(linkQuery);
  }, [linkQuery]);
  useEffect(() => {
    const t = setTimeout(() => setQuery(search.trim()), 250);
    return () => clearTimeout(t);
  }, [search]);
  // Another search or period starts at its first page.
  useEffect(() => setOffsets(FIRST_PAGE), [query, dateFrom, dateTo]);

  const load = useCallback(async () => {
    if (!session) return;
    const tk = session.access_token;
    const mine = ++loadNo.current;
    const baseQs = new URLSearchParams();
    if (query) baseQs.set("q", query);
    const buildPath = (path: string, offset: number) => {
      const qs = new URLSearchParams({ limit: String(PAGE_SIZE), offset: String(offset) });
      if (query) qs.set("q", query);
      return `${path}?${qs.toString()}`;
    };
    if (dateFrom) baseQs.set("from", dateFrom);
    if (dateTo) baseQs.set("to", dateTo);

    const buildVPath = (type: string, offset: number) => {
      const qs = new URLSearchParams(baseQs.toString());
      qs.set("type", type);
      qs.set("limit", String(PAGE_SIZE));
      qs.set("offset", String(offset));
      return `/v1/vouchers?${qs.toString()}`;
    };

    const [p, it, bt, so, inv, rcp] = await Promise.allSettled([
      apiFetch<{ items: Party[]; total?: number }>(buildPath("/v1/parties", offsets.parties), {}, tk),
      apiFetch<{ items: StockItem[]; total?: number }>(buildPath("/v1/items", offsets.items), {}, tk),
      apiFetch<{ items: StockBatch[] }>("/v1/batches", {}, tk),
      apiFetch<{ items: Voucher[]; total?: number }>(buildVPath("SALES_ORDER", offsets.orders), {}, tk),
      apiFetch<{ items: Voucher[]; total?: number }>(buildVPath("SALES_INVOICE,CREDIT_NOTE", offsets.invoices), {}, tk),
      apiFetch<{ items: Voucher[]; total?: number }>(buildVPath("RECEIPT", offsets.receipts), {}, tk),
    ]);
    if (mine !== loadNo.current) return; // a newer search or page is on its way
    setShownQuery(query);
    if (p.status === "fulfilled") {
      setParties(p.value.items || []);
      setPartyTotal(p.value.total ?? p.value.items?.length ?? 0);
    }
    if (it.status === "fulfilled") {
      setItems(it.value.items || []);
      setItemTotal(it.value.total ?? it.value.items?.length ?? 0);
    }
    if (bt.status === "fulfilled") setBatches(bt.value.items || []);
    setLoadError(firstLoadError([p, it, bt, so, inv, rcp]));

    const combined: Voucher[] = [];
    if (so.status === "fulfilled") {
      combined.push(...(so.value.items || []));
      setOrderTotal(so.value.total ?? so.value.items?.length ?? 0);
    }
    if (inv.status === "fulfilled") {
      combined.push(...(inv.value.items || []));
      setInvoiceTotal(inv.value.total ?? inv.value.items?.length ?? 0);
    }
    if (rcp.status === "fulfilled") {
      combined.push(...(rcp.value.items || []));
      setReceiptTotal(rcp.value.total ?? rcp.value.items?.length ?? 0);
    }
    setVouchers(combined);
  }, [session, dateFrom, dateTo, query, offsets]);

  useEffect(() => {
    if (!loading && !session) router.replace("/");
    else void load();
  }, [loading, session, router, load]);

  async function openVoucherDrawer(id: string) {
    if (!session) return;
    try {
      const det = await apiFetch<VoucherDetail>(`/v1/vouchers/${id}`, {}, session.access_token);
      setDrawerVoucher(det);
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Could not load voucher detail");
    }
  }

  async function openPrintSheet(id: string) {
    if (!session) return;
    try {
      const det = await apiFetch<VoucherDetail>(`/v1/vouchers/${id}`, {}, session.access_token);
      setPrintVoucher(det);
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Could not load printable document");
    }
  }

  // The pager for the list on screen.
  const total = { parties: partyTotal, items: itemTotal, orders: orderTotal, invoices: invoiceTotal, receipts: receiptTotal }[activeTab];
  const offset = offsets[activeTab];
  const turnTo = (n: number) => setOffsets((o) => ({ ...o, [activeTab]: n }));

  const docTitle =
    printVoucher?.voucher_type === "SALES_INVOICE"
      ? "TAX INVOICE"
      : printVoucher?.voucher_type === "CREDIT_NOTE"
      ? "CREDIT NOTE"
      : printVoucher?.voucher_type === "RECEIPT"
      ? "OFFICIAL PAYMENT RECEIPT"
      : "SALES ORDER";

  return (
    <AppShell
      title={title}
      subtitle={subtitle}
    >
      {session && (
        <div className="no-print space-y-4">
          <LoadErrorBanner message={loadError} onRetry={() => void load()} />
          {/* No card around the list: the table is the card (no boxes inside boxes). */}
          <div>
            <DirectoryTab
              token={session.access_token}
              search={search}
              setSearch={setSearch}
              searched={Boolean(search.trim()) && search.trim() === shownQuery}
              loadFailed={Boolean(loadError)}
              parties={parties}
              items={items}
              batches={batches}
              vouchers={vouchers}
              orderTotal={orderTotal}
              invoiceTotal={invoiceTotal}
              receiptTotal={receiptTotal}
              dateFrom={dateFrom}
              dateTo={dateTo}
              setDateFrom={setDateFrom}
              setDateTo={setDateTo}
              onOpenVoucher={(id) => void openVoucherDrawer(id)}
              onPrintVoucher={(id) => void openPrintSheet(id)}
              onRefresh={() => void load()}
              onToast={showToast}
              onTabChange={setActiveTab}
              tabs={tabs}
              initialTab={tabs[0]}
            />
            <div className="mt-4 flex flex-wrap items-center gap-2 border-t border-slate-100 pt-3 text-xs text-slate-600">
              <span className="font-semibold">{PAGER_LABEL[activeTab]}:</span>
              <div className="flex items-center gap-2">
                <span>{total === 0 ? "0" : `${offset + 1}-${Math.min(offset + PAGE_SIZE, total)} of ${total}`}</span>
                <button disabled={offset === 0} onClick={() => turnTo(Math.max(0, offset - PAGE_SIZE))} className="btn-secondary rounded px-2 py-0.5">Prev</button>
                <button disabled={offset + PAGE_SIZE >= total} onClick={() => turnTo(offset + PAGE_SIZE)} className="btn-secondary rounded px-2 py-0.5">Next</button>
              </div>
            </div>
          </div>

          {vouchers.length > 0 && tabs.some((t) => t === "orders" || t === "invoices" || t === "receipts") && (
            <div className="rounded-2xl border border-slate-200 bg-white p-4 text-xs shadow-xs">
              <div className="mb-2 font-bold text-brand-navy">
                Recent documents: open one for its lines, GST and print view
              </div>
              <div className="flex flex-wrap gap-1.5">
                {vouchers.slice(0, 12).map((v) => (
                  <button
                    key={v.id}
                    onClick={() => void openVoucherDrawer(v.id)}
                    className="rounded-lg border border-slate-200 bg-slate-50 px-2.5 py-1 font-mono hover:border-teal-600"
                  >
                    {v.voucher_number} ({fmtINR(v.net_amount)})
                  </button>
                ))}
              </div>
            </div>
          )}
          {extras?.({ token: session.access_token, role: session.role, toast: showToast })}
        </div>
      )}

      {drawerVoucher && (
        <div className="no-print fixed inset-0 z-50 flex justify-end bg-slate-900/40">
          <div role="dialog" aria-modal="true" aria-label={drawerVoucher.voucher_number} className="flex h-full w-full max-w-lg flex-col bg-white p-6 shadow-2xl">
            <div className="flex items-center justify-between border-b border-slate-200 pb-3">
              <div>
                <h3 className="text-base font-bold text-brand-navy">{drawerVoucher.voucher_number}</h3>
                <p className="font-mono text-xs text-slate-500">
                  {drawerVoucher.voucher_type} · {drawerVoucher.app_sync_txn_id}
                </p>
              </div>
              <div className="flex items-center gap-2">
                <button
                  onClick={() => {
                    setPrintVoucher(drawerVoucher);
                    setDrawerVoucher(null);
                  }}
                  className="btn-primary inline-flex items-center gap-1 rounded-lg px-3 py-1.5 text-xs"
                >
                  <Printer className="h-3.5 w-3.5" /> Print / PDF
                </button>
                <button aria-label="Close" onClick={() => setDrawerVoucher(null)} className="rounded-lg p-1.5 hover:bg-slate-100">
                  <X className="h-4 w-4" />
                </button>
              </div>
            </div>

            <div className="mt-4 flex-1 space-y-4 overflow-y-auto text-xs">
              <div className="grid grid-cols-2 gap-2 rounded-xl bg-slate-50 p-3">
                <div>Party: <strong>{drawerVoucher.party_name || "—"}</strong></div>
                <div>State: <strong className="font-mono">{drawerVoucher.workflow_state}</strong></div>
                <div>Gross: <strong className="tabular-nums ">{fmtINR(drawerVoucher.gross_amount)}</strong></div>
                <div>Tax: <strong className="tabular-nums ">{fmtINR(drawerVoucher.tax_amount)}</strong></div>
                <div>Net: <strong className="tabular-nums  text-teal-700">{fmtINR(drawerVoucher.net_amount)}</strong></div>
                {drawerVoucher.fields?.map((f) => <div key={f.label}>{f.label}: <strong>{f.value}</strong></div>)}
                {drawerVoucher.customer_po && <div>Customer PO: <strong>{drawerVoucher.customer_po}</strong></div>}
                {drawerVoucher.delivery_date && <div>Deliver by: <strong className="tabular-nums">{drawerVoucher.delivery_date}</strong></div>}
                {drawerVoucher.delivery_note && <div className="col-span-2">Delivery note: <strong>{drawerVoucher.delivery_note}</strong></div>}
                {drawerVoucher.instrument_no && (
                  <div className="col-span-2">
                    Cheque: <strong>{drawerVoucher.instrument_no}</strong>
                    {drawerVoucher.instrument_date ? ` dated ${drawerVoucher.instrument_date}` : ""}
                    {drawerVoucher.bank_name ? `, ${drawerVoucher.bank_name}` : ""}
                  </div>
                )}
                {drawerVoucher.payment_ref && <div className="col-span-2">Reference: <strong className="font-mono">{drawerVoucher.payment_ref}</strong></div>}
              </div>

              {session && drawerVoucher.made_here && drawerVoucher.workflow_state === "COMMITTED" && ["ADMIN", "ACCOUNTANT"].includes(session.role) && (
                <EinvoicePanel token={session.access_token} voucher={drawerVoucher} onChanged={() => void openVoucherDrawer(drawerVoucher.id)} />
              )}

              {drawerVoucher.allocations?.length > 0 && (
                <div>
                  <h4 className="mb-1.5 font-bold text-brand-navy">Receipt Allocations ({drawerVoucher.allocations.length})</h4>
                  <div className="space-y-1.5">
                    {drawerVoucher.allocations.map((a, idx) => (
                      <div key={idx} className="flex items-center justify-between rounded-lg border border-slate-200 p-2.5">
                        <span className="font-mono">{a.payment_mode} · pays off invoice {a.agst_ref_number}</span>
                        <strong className="tabular-nums  text-emerald-700">{fmtINR(a.allocated_amount)}</strong>
                      </div>
                    ))}
                  </div>
                </div>
              )}

              <div>
                <h4 className="mb-1.5 font-bold text-brand-navy">Line Items ({drawerVoucher.lines?.length || 0})</h4>
                <div className="space-y-2">
                  {(drawerVoucher.lines || []).map((l) => (
                    <div key={l.line_no} className="rounded-lg border border-slate-200 p-2.5">
                      <div className="flex justify-between font-semibold">
                        <span>{l.item_name} ({l.sku})</span>
                        <span className="tabular-nums ">{fmtINR(l.line_total)}</span>
                      </div>
                      <div className="tabular-nums mt-1 text-xs text-slate-500">
                        {l.batches?.length ? `${l.batches.map((b) => [b.godown, b.batch].filter(Boolean).join(" / ")).join(", ")} · ` : ""}{l.qty_text}{l.free_text ? ` (+${l.free_text} free)` : ""}{l.hsn_code ? ` · HSN ${l.hsn_code}` : ""} · {l.igst_amount > 0 ? `IGST ${fmtINR(l.igst_amount)}` : `CGST ${fmtINR(l.cgst_amount)} · SGST ${fmtINR(l.sgst_amount)}`}
                      </div>
                      {l.fields?.length ? <div className="mt-1 text-xs text-slate-700">{l.fields.map((f) => `${f.label}: ${f.value}`).join(" · ")}</div> : null}
                    </div>
                  ))}
                </div>
              </div>

              {drawerVoucher.rule_reason_codes?.length > 0 && (
                <div>
                  <h4 className="mb-1.5 font-bold text-brand-navy">Deterministic Rule Reason Codes</h4>
                  <div className="flex flex-wrap gap-1.5">
                    {drawerVoucher.rule_reason_codes.map((rc) => (
                      <span key={rc} className="rounded bg-teal-50 px-2 py-0.5 text-[12px] text-teal-700">
                        {rc}
                      </span>
                    ))}
                  </div>
                </div>
              )}
            </div>
          </div>
        </div>
      )}

      {printVoucher && session && (
        <div className="fixed inset-0 z-50 flex items-start justify-center overflow-y-auto bg-slate-900/60 p-4 sm:p-8 print:static print:bg-white print:p-0">
          <div className="w-full max-w-3xl rounded-2xl bg-white p-8 shadow-2xl print:max-w-none print:rounded-none print:p-6 print:shadow-none">
            <div className="no-print mb-6 flex items-center justify-between border-b border-slate-200 pb-4">
              <div className="text-xs font-semibold text-slate-500">
                Print Preview · {docTitle} ({printVoucher.voucher_number})
              </div>
              <div className="flex items-center gap-2">
                <button
                  onClick={() => window.print()}
                  className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs"
                >
                  <Printer className="h-3.5 w-3.5" /> Print / Save PDF
                </button>
                <button
                  onClick={() => setPrintVoucher(null)}
                  className="btn-secondary rounded-lg px-3 py-2 text-xs"
                >
                  Close
                </button>
              </div>
            </div>

            {/* A4 Printable Sheet */}
            <div className="space-y-6 text-xs text-slate-900">
              <div
                style={printVoucher.company_brand_color ? { borderColor: printVoucher.company_brand_color } : undefined}
                className="flex flex-wrap items-start justify-between gap-4 border-b-2 border-brand-navy pb-4"
              >
                <div className="flex items-start gap-3">
                  {printVoucher.company_logo_url && (
                    // eslint-disable-next-line @next/next/no-img-element
                    <img
                      src={printVoucher.company_logo_url}
                      alt={printVoucher.company_legal_name || session.legal_name}
                      className="h-12 w-12 shrink-0 rounded-lg border border-slate-200 bg-white object-contain p-1"
                    />
                  )}
                  <div>
                    <div className="text-xl font-black tracking-tight text-brand-navy">
                      {printVoucher.company_legal_name || session.legal_name}
                    </div>
                    {printVoucher.company_brand_tagline && (
                      <div className="text-xs font-medium text-teal-700">
                        {printVoucher.company_brand_tagline}
                      </div>
                    )}
                    {printVoucher.company_address && (
                      <div className="mt-0.5 text-xs text-slate-600">
                        {printVoucher.company_address}
                      </div>
                    )}
                    <div className="mt-0.5 font-mono text-xs text-slate-500">
                      {printVoucher.company_gstin ? `GSTIN: ${printVoucher.company_gstin} · ` : ""}
                      State Code: {printVoucher.company_state_code || "29"} · Workspace: {session.workspace_code}
                    </div>
                  </div>
                </div>
                <div className="text-right">
                  <div
                    style={brandFill(printVoucher.company_brand_color)}
                    className="inline-block rounded bg-brand-navy px-3 py-1 font-mono text-xs font-bold text-white"
                  >
                    {docTitle}
                  </div>
                  <div className="mt-2 font-mono text-base font-semibold text-slate-900">
                    {printVoucher.voucher_number}
                  </div>
                  <div className="tabular-nums  text-xs text-slate-600">
                    Date: {printVoucher.voucher_date}
                  </div>
                  {printVoucher.order_number && <div className="text-xs text-slate-600">Order: {printVoucher.order_number}</div>}
                  {printVoucher.workflow_state === "CANCELLED" && <div className="mt-1 text-base font-bold text-rose-700">CANCELLED</div>}
                </div>
              </div>

              <div className="grid gap-4 rounded-xl border border-slate-200 bg-slate-50/70 p-4 sm:grid-cols-2">
                <div>
                  <div className="text-[12px] font-bold uppercase tracking-wider text-slate-400">
                    Billed To / Party Ledger
                  </div>
                  <div className="mt-1 text-base font-semibold text-slate-900">
                    {printVoucher.party_name || "Cash Customer"}
                  </div>
                  {(() => {
                    const pv = printVoucher;
                    const addr = [pv.party_address_line1, pv.party_address_line2, pv.party_area, pv.party_city].filter(Boolean).join(", ");
                    return addr || pv.party_pincode ? (
                      <div className="mt-0.5 text-xs text-slate-600">
                        {addr}
                        {pv.party_pincode ? ` – ${pv.party_pincode}` : ""}
                      </div>
                    ) : null;
                  })()}
                  {printVoucher.party_state_code && (
                    <div className="mt-0.5 text-xs text-slate-600">
                      State: {stateName(printVoucher.party_state_code)} ({printVoucher.party_state_code}) · Place of supply:{" "}
                      {stateName(printVoucher.party_state_code)}
                    </div>
                  )}
                  <div className="mt-0.5 font-mono text-xs text-slate-500">
                    {printVoucher.party_gstin ? `GSTIN: ${printVoucher.party_gstin}` : "Unregistered / Cash"}
                    {printVoucher.party_pan && !printVoucher.party_gstin ? ` · PAN: ${printVoucher.party_pan}` : ""}
                    {printVoucher.party_phone ? ` · Ph: ${printVoucher.party_phone}` : ""}
                  </div>
                  {printVoucher.fields?.some((f) => f.on_print) && (
                    <div className="mt-1 text-xs text-slate-600">
                      {printVoucher.fields.filter((f) => f.on_print).map((f) => `${f.label}: ${f.value}`).join(" · ")}
                    </div>
                  )}
                  {(printVoucher.customer_po || printVoucher.delivery_date || printVoucher.delivery_note) && (
                    <div className="mt-1 text-xs text-slate-600">
                      {[
                        printVoucher.customer_po && `Your PO: ${printVoucher.customer_po}`,
                        printVoucher.delivery_date && `Deliver by: ${printVoucher.delivery_date}`,
                        printVoucher.delivery_note,
                      ]
                        .filter(Boolean)
                        .join(" · ")}
                    </div>
                  )}
                  {(printVoucher.instrument_no || printVoucher.payment_ref) && (
                    <div className="mt-1 text-xs text-slate-600">
                      {printVoucher.instrument_no
                        ? `Cheque ${printVoucher.instrument_no}${printVoucher.instrument_date ? ` dated ${printVoucher.instrument_date}` : ""}${printVoucher.bank_name ? `, ${printVoucher.bank_name}` : ""}`
                        : `Reference: ${printVoucher.payment_ref}`}
                    </div>
                  )}
                </div>
                <div className="space-y-1 sm:text-right">
                  <div className="text-[12px] font-bold uppercase tracking-wider text-slate-400">
                    Status &amp; Compliance
                  </div>
                  <div>
                    Workflow: <strong className="font-mono">{printVoucher.workflow_state}</strong> · Sync:{" "}
                    <strong className="font-mono">{printVoucher.sync_status}</strong>
                  </div>
                  {printVoucher.tally_number && printVoucher.tally_number !== printVoucher.voucher_number && (
                    ["SALES_INVOICE", "CREDIT_NOTE"].includes(printVoucher.voucher_type) ? (
                      <div role="alert" className="rounded-lg border border-amber-300 bg-amber-50 p-2 text-left text-xs text-amber-950 print:hidden">
                        Tally saved this as number <strong>{printVoucher.tally_number}</strong>, not {printVoucher.voucher_number}. Its voucher type in Tally numbers vouchers itself: set it to no numbering, then correct the number in Tally.
                      </div>
                    ) : (
                      <div className="text-xs text-slate-600">In Tally: no. {printVoucher.tally_number}</div>
                    )
                  )}
                  {printVoucher.einvoice?.status === "ACTIVE" && (
                    <div className="flex flex-col gap-1 text-xs text-slate-700 sm:items-end">
                      {printVoucher.einvoice.test && <div className="font-bold text-rose-700">TEST E-INVOICE, NOT VALID</div>}
                      <EinvoiceQR e={printVoucher.einvoice} className="h-36 w-36" />
                      <div className="break-all">IRN: <span className="font-mono">{printVoucher.einvoice.irn}</span></div>
                      {printVoucher.einvoice.ack_no && <div>Ack. no. {printVoucher.einvoice.ack_no}, {printVoucher.einvoice.ack_date}</div>}
                      {printVoucher.einvoice.ewb_no && <div>E-way bill {printVoucher.einvoice.ewb_no}{printVoucher.einvoice.ewb_valid_till ? `, valid till ${printVoucher.einvoice.ewb_valid_till}` : ""}</div>}
                    </div>
                  )}
                </div>
              </div>

              {printVoucher.lines && printVoucher.lines.length > 0 && (() => {
                const inter = printVoucher.lines.some((l) => l.igst_amount > 0);
                return (
                <table className="w-full border-collapse border border-slate-300 text-left">
                  <thead className="bg-slate-100 text-xs text-slate-700">
                    <tr>
                      <th className="border border-slate-300 px-2.5 py-2">#</th>
                      <th className="border border-slate-300 px-2.5 py-2">Item &amp; SKU</th>
                      <th className="border border-slate-300 px-2.5 py-2">HSN</th>
                      <th className="border border-slate-300 px-2.5 py-2 text-right">Qty (Free)</th>
                      <th className="border border-slate-300 px-2.5 py-2 text-right">Rate</th>
                      <th className="border border-slate-300 px-2.5 py-2 text-right">Taxable</th>
                      <th className="border border-slate-300 px-2.5 py-2 text-right">GST %</th>
                      {inter ? (
                        <th className="border border-slate-300 px-2.5 py-2 text-right">IGST</th>
                      ) : (
                        <>
                          <th className="border border-slate-300 px-2.5 py-2 text-right">CGST</th>
                          <th className="border border-slate-300 px-2.5 py-2 text-right">SGST</th>
                        </>
                      )}
                      <th className="border border-slate-300 px-2.5 py-2 text-right">Total</th>
                    </tr>
                  </thead>
                  <tbody>
                    {printVoucher.lines.map((l) => (
                      <tr key={l.line_no}>
                        <td className="border border-slate-300 px-2.5 py-2 font-mono">{l.line_no}</td>
                        <td className="border border-slate-300 px-2.5 py-2">
                          <div className="font-semibold">{l.item_name}</div>
                          <div className="font-mono text-[12px] text-slate-500">{l.sku}</div>
                          {l.batch_text && <div className="text-[12px] text-slate-600">Batch: {l.batch_text}</div>}
                          {l.fields?.some((f) => f.on_print) && <div className="text-[12px] text-slate-600">{l.fields.filter((f) => f.on_print).map((f) => `${f.label}: ${f.value}`).join(" · ")}</div>}
                        </td>
                        <td className="border border-slate-300 px-2.5 py-2 font-mono">{l.hsn_code || "—"}</td>
                        <td className="tabular-nums border border-slate-300 px-2.5 py-2 text-right">
                          {l.qty_text}{l.free_text ? ` (+${l.free_text} free)` : ""}
                        </td>
                        <td className="tabular-nums border border-slate-300 px-2.5 py-2 text-right">
                          {fmtExact(l.unit_rate)}<span className="text-slate-500"> / {l.rate_unit}</span>
                        </td>
                        <td className="tabular-nums border border-slate-300 px-2.5 py-2 text-right">
                          {fmtExact(l.line_total - l.cgst_amount - l.sgst_amount - l.igst_amount)}
                        </td>
                        <td className="tabular-nums border border-slate-300 px-2.5 py-2 text-right">
                          {l.gst_rate}%
                        </td>
                        {inter ? (
                          <td className="tabular-nums border border-slate-300 px-2.5 py-2 text-right">{fmtExact(l.igst_amount)}</td>
                        ) : (
                          <>
                            <td className="tabular-nums border border-slate-300 px-2.5 py-2 text-right">{fmtExact(l.cgst_amount)}</td>
                            <td className="tabular-nums border border-slate-300 px-2.5 py-2 text-right">{fmtExact(l.sgst_amount)}</td>
                          </>
                        )}
                        <td className="tabular-nums border border-slate-300 px-2.5 py-2 text-right font-bold">
                          {fmtExact(l.line_total)}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
                );
              })()}

              {printVoucher.allocations && printVoucher.allocations.length > 0 && (
                <table className="w-full border-collapse border border-slate-300 text-left">
                  <thead className="bg-slate-100 text-xs text-slate-700">
                    <tr>
                      <th className="border border-slate-300 px-3 py-2">Payment Mode</th>
                      <th className="border border-slate-300 px-3 py-2">Against Reference (Bill)</th>
                      <th className="border border-slate-300 px-3 py-2 text-right">Allocated Amount</th>
                    </tr>
                  </thead>
                  <tbody>
                    {printVoucher.allocations.map((a, idx) => (
                      <tr key={idx}>
                        <td className="border border-slate-300 px-3 py-2 font-mono">{a.payment_mode}</td>
                        <td className="border border-slate-300 px-3 py-2 font-mono">{a.agst_ref_number}</td>
                        <td className="tabular-nums border border-slate-300 px-3 py-2 text-right font-bold">
                          {fmtExact(a.allocated_amount)}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              )}

              <div className="flex justify-end">
                <div className="w-64 space-y-1.5 rounded-xl border border-slate-300 bg-slate-50 p-4 font-mono">
                  <div className="flex justify-between text-slate-600">
                    <span>Gross / Taxable:</span>
                    <span>{fmtExact(printVoucher.gross_amount)}</span>
                  </div>
                  <div className="flex justify-between text-slate-600">
                    <span>Total GST Tax:</span>
                    <span>{fmtExact(printVoucher.tax_amount)}</span>
                  </div>
                  <div className="flex justify-between border-t border-slate-300 pt-1.5 text-sm font-black text-brand-navy">
                    <span>Net Total:</span>
                    <span>{fmtExact(printVoucher.net_amount)}</span>
                  </div>
                </div>
              </div>

              <div className="border-t border-slate-200 pt-3 text-[12px] text-slate-500">
                Computer-generated document synced via OrderBeat. Authorised Signatory ({session.full_name}).
              </div>
            </div>
          </div>
        </div>
      )}

      {toast && (
        <div className="no-print fixed right-5 bottom-5 z-50 rounded-xl border border-teal-400 bg-brand-navy px-4 py-2.5 text-xs font-semibold text-white shadow-lg">
          {toast}
        </div>
      )}
    </AppShell>
  );
}
