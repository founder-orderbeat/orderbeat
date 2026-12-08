"use client";

import { useEffect, useState } from "react";
import { useParams } from "next/navigation";
import { apiFetch, fmtINR } from "@/lib/api";
import { brandFill } from "@/lib/brand";

interface Line {
  item_id: string;
  sku: string;
  item_name: string;
  unit: string;
  factor: number;
  qty: number;
  rate: number;
  gst_rate: number;
  reason: string;
}

/**
 * Retailer reorder page (roadmap item 19). Opened from a WhatsApp link the
 * rep sends; shows the shop's usual items to repeat in one tap. No login: the
 * link itself is the key, it expires after 30 days.
 */
export default function ReorderPage() {
  const { token } = useParams<{ token: string }>();
  const [data, setData] = useState<{ shop: string; company: string; lines: Line[]; logo_url?: string; brand_color?: string } | null>(null);
  const [qty, setQty] = useState<Record<string, number>>({});
  const [error, setError] = useState("");
  const [done, setDone] = useState("");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    apiFetch<{ shop: string; company: string; lines: Line[]; logo_url?: string; brand_color?: string }>(`/v1/public/reorder/${token}`)
      .then((d) => {
        setData(d);
        setQty(Object.fromEntries(d.lines.map((l) => [l.sku, l.qty])));
      })
      .catch((e) => setError(e instanceof Error ? e.message : "This link does not work."));
  }, [token]);

  const total = (data?.lines || []).reduce((s, l) => s + (qty[l.sku] || 0) * l.rate * (1 + l.gst_rate / 100), 0);

  async function place() {
    if (!data) return;
    setBusy(true);
    try {
      const res = await apiFetch<{ voucher_number: string; workflow_state: string }>(`/v1/public/reorder/${token}`, {
        method: "POST",
        body: JSON.stringify({ lines: data.lines.filter((l) => (qty[l.sku] || 0) > 0).map((l) => ({ sku: l.sku, qty: qty[l.sku], unit: l.unit })) }),
      });
      setDone(
        res.workflow_state === "PENDING_APPROVAL"
          ? `Order ${res.voucher_number} received. It needs a quick check by ${data.company} before dispatch.`
          : `Order ${res.voucher_number} placed. Thank you!`
      );
    } catch (e) {
      setError(e instanceof Error ? e.message : "Could not place the order.");
    } finally {
      setBusy(false);
    }
  }

  return (
    <main className="mx-auto min-h-screen max-w-md space-y-4 bg-slate-50 p-4 text-sm">
      {error && <div className="rounded-xl bg-rose-50 p-4 text-rose-800">{error}</div>}
      {done && <div className="rounded-xl bg-emerald-50 p-4 font-semibold text-emerald-800">{done}</div>}
      {data && !done && (
        <>
          <header>
            <div className="mb-2 flex items-center gap-2">
              {data.logo_url && (
                // eslint-disable-next-line @next/next/no-img-element
                <img src={data.logo_url} alt="" className="h-9 w-9 rounded-lg bg-white object-contain p-0.5 shadow-sm" />
              )}
              <div className="text-xs font-semibold text-slate-600">{data.company}</div>
            </div>
            <h1 className="text-lg font-bold text-brand-navy">{data.shop}: repeat your order</h1>
            <p className="text-xs text-slate-500">Your usual items. Change quantities with − and +, then place the order.</p>
          </header>
          {data.lines.length === 0 && <div className="rounded-xl bg-white p-4">No usual items yet. Your salesman will take your next order.</div>}
          {data.lines.map((l) => (
            <div key={l.sku} className="flex items-center justify-between rounded-xl bg-white p-3 shadow-sm">
              <div>
                <div className="font-semibold text-brand-navy">{l.item_name}</div>
                <div className="text-xs text-slate-500">
                  {fmtINR(l.rate)} / {l.unit} + GST
                </div>
              </div>
              <div className="flex items-center gap-2">
                <button aria-label={`Less ${l.item_name}`} className="h-9 w-9 rounded-full border text-lg" onClick={() => setQty((q) => ({ ...q, [l.sku]: Math.max(0, (q[l.sku] || 0) - 1) }))}>
                  −
                </button>
                <span className="w-16 text-center font-mono">
                  {qty[l.sku] || 0} {l.unit}
                </span>
                <button aria-label={`More ${l.item_name}`} className="h-9 w-9 rounded-full border text-lg" onClick={() => setQty((q) => ({ ...q, [l.sku]: (q[l.sku] || 0) + 1 }))}>
                  +
                </button>
              </div>
            </div>
          ))}
          {data.lines.length > 0 && (
            <button
              disabled={busy || total <= 0}
              onClick={() => void place()}
              style={brandFill(data.brand_color)}
              className="w-full rounded-xl bg-brand-navy p-3 font-bold text-white disabled:opacity-50"
            >
              Place order · about {fmtINR(total)}
            </button>
          )}
          <p className="text-center text-xs text-slate-400">Final amount as per invoice (schemes and discounts applied).</p>
          <p className="flex items-center justify-center gap-1.5 text-xs text-slate-400">
            {/* eslint-disable-next-line @next/next/no-img-element */}
            <img src="/brand-mark.svg" alt="" className="h-4 w-4" /> Ordering by OrderBeat
          </p>
        </>
      )}
    </main>
  );
}
