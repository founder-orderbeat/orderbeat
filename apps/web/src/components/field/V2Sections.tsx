"use client";

import { useEffect, useState } from "react";
import { apiFetch, fmtINR } from "@/lib/api";
import { btnOutline, input, pct, Section, Table } from "./common";

type Props = { token: string; role: string; toast: (m: string) => void };

const STATUS_STYLE: Record<string, string> = {
  QUIET: "bg-rose-100 text-rose-800",
  SLIPPING: "bg-amber-100 text-amber-800",
  GROWING: "bg-emerald-100 text-emerald-800",
  NEW: "bg-sky-100 text-sky-800",
  STEADY: "bg-slate-100 text-slate-700",
};

/** Item 21: shops growing, slipping or gone quiet. */
export function OutletHealthSection({ token }: Props) {
  const [weeks, setWeeks] = useState(4);
  const [filter, setFilter] = useState("ALL");
  const [data, setData] = useState<{ counts: Record<string, number>; outlets: { party_id: string; name: string; area: string; recent_value: number; previous_value: number; change: number; status: string; days_since_order: number }[] } | null>(null);
  useEffect(() => {
    apiFetch<typeof data>(`/v1/reports/outlet-health?weeks=${weeks}`, {}, token).then(setData).catch(() => setData(null));
  }, [token, weeks]);
  const rows = (data?.outlets || []).filter((o) => filter === "ALL" || o.status === filter);
  return (
    <Section
      title="Outlet health"
      hint={`Last ${weeks} weeks against the ${weeks} before. Quiet = ordered before, nothing lately.`}
      actions={
        <select className={input} value={weeks} onChange={(e) => setWeeks(Number(e.target.value))}>
          {[2, 4, 8, 12].map((w) => (
            <option key={w} value={w}>
              {w} weeks
            </option>
          ))}
        </select>
      }
    >
      <div className="flex flex-wrap gap-2 text-xs">
        {["ALL", "QUIET", "SLIPPING", "GROWING", "NEW", "STEADY"].map((k) => (
          <button key={k} className={`rounded-full px-3 py-1 ${filter === k ? "bg-brand-navy text-white" : STATUS_STYLE[k] || "bg-slate-100"}`} onClick={() => setFilter(k)}>
            {k.toLowerCase()} {k !== "ALL" ? `(${data?.counts?.[k] || 0})` : ""}
          </button>
        ))}
      </div>
      <Table
        head={["Shop", "Area", "Status", "Recent", "Before", "Change", "Days since order"]}
        rows={rows.map((o) => [
          o.name,
          o.area,
          <span key="s" className={`rounded px-1.5 py-0.5 ${STATUS_STYLE[o.status]}`}>
            {o.status.toLowerCase()}
          </span>,
          fmtINR(o.recent_value),
          fmtINR(o.previous_value),
          o.previous_value > 0 ? pct(o.change) : "—",
          o.days_since_order,
        ])}
      />
    </Section>
  );
}

/** Item 24: end-of-day summary per rep and the team digest. */
export function DaySummarySection({ token, toast }: Props) {
  const [date, setDate] = useState(new Date().toISOString().slice(0, 10));
  const [data, setData] = useState<{ team_digest: string; reps: { user_id: string; name: string; shops_planned: number; shops_visited: number; orders: number; order_value: number; collections: number; no_order_reasons: Record<string, number>; suggested_lines: number; suggested_lines_taken: number; text: string }[] } | null>(null);
  useEffect(() => {
    apiFetch<typeof data>(`/v1/reports/day?date=${date}`, {}, token).then(setData).catch(() => setData(null));
  }, [token, date]);
  return (
    <Section
      title="Day summary"
      hint="Each rep's day and a team digest, ready to paste into WhatsApp."
      actions={
        <div className="flex gap-2">
          <input type="date" className={input} value={date} onChange={(e) => setDate(e.target.value)} />
          {data && (
            <button
              className={btnOutline}
              onClick={() => {
                void navigator.clipboard.writeText(data.team_digest);
                toast("Team digest copied.");
              }}
            >
              Copy team digest
            </button>
          )}
          {data && (
            <a className={btnOutline} href={`https://wa.me/?text=${encodeURIComponent(data.team_digest)}`} target="_blank" rel="noreferrer">
              WhatsApp
            </a>
          )}
        </div>
      }
    >
      <Table
        head={["Rep", "Shops", "Orders", "Value", "Collected", "No-order reasons", "Suggestions used", ""]}
        rows={(data?.reps || []).map((r) => [
          r.name,
          r.shops_planned ? `${r.shops_visited}/${r.shops_planned}` : r.shops_visited,
          r.orders,
          fmtINR(r.order_value),
          fmtINR(r.collections),
          Object.entries(r.no_order_reasons || {})
            .map(([k, v]) => `${k.toLowerCase().replace(/_/g, " ")} ${v}`)
            .join(", ") || "—",
          r.suggested_lines ? `${r.suggested_lines_taken}/${r.suggested_lines}` : "—",
          <button
            key="c"
            className={btnOutline}
            onClick={() => {
              void navigator.clipboard.writeText(r.text);
              toast(`Copied ${r.name}'s summary.`);
            }}
          >
            Copy
          </button>,
        ])}
      />
    </Section>
  );
}
