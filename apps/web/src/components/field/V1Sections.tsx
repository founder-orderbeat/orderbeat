"use client";

import { useCallback, useEffect, useState } from "react";
import { apiFetch, fmtINR, StockItem } from "@/lib/api";
import { btn, btnOutline, input, KPI_LABELS, pct, Section, Table } from "./common";

type Props = { token: string; role: string; toast: (m: string) => void };

interface KPIRow {
  user_id: string;
  name: string;
  in_pilot: boolean;
  values: Record<string, number>;
}

function useKPIs(token: string) {
  const [data, setData] = useState<{ kpis: string[]; available: string[]; reps: KPIRow[] } | null>(null);
  const load = useCallback(async () => {
    try {
      setData(await apiFetch("/v1/kpis", {}, token));
    } catch {
      setData(null);
    }
  }, [token]);
  useEffect(() => {
    void load();
  }, [load]);
  return { data, reload: load };
}

const money = (k: string) => k === "ORDER_VALUE" || k === "COLLECTIONS";

/** Item 17: KPIs per rep (month to date) and, for admins, which KPIs count. */
export function KPISection({ token, role, toast }: Props) {
  const { data, reload } = useKPIs(token);
  const [chosen, setChosen] = useState<string[]>([]);
  useEffect(() => setChosen(data?.kpis || []), [data]);
  if (!data) return null;
  return (
    <Section title="Rep KPIs · this month" hint="Chosen per company; shown in reps' plans and summaries.">
      <Table
        head={["Rep", ...data.kpis.map((k) => KPI_LABELS[k] || k)]}
        rows={data.reps.map((r) => [
          r.name,
          ...data.kpis.map((k) => {
            const v = r.values[k] || 0;
            const tgt = r.values[`${k}_TARGET`];
            const txt = money(k) ? fmtINR(v) : String(Math.round(v * 10) / 10);
            return tgt ? `${txt} / ${money(k) ? fmtINR(tgt) : tgt} (${pct(v / tgt)})` : txt;
          }),
        ])}
      />
      {role === "ADMIN" && (
        <div className="flex flex-wrap items-center gap-3 text-xs">
          {data.available.map((k) => (
            <label key={k} className="flex items-center gap-1">
              <input
                type="checkbox"
                checked={chosen.includes(k)}
                onChange={(e) => setChosen((c) => (e.target.checked ? [...c, k] : c.filter((x) => x !== k)))}
              />
              {KPI_LABELS[k] || k}
            </label>
          ))}
          <button
            className={btn}
            onClick={async () => {
              try {
                await apiFetch("/v1/admin/kpis", { method: "PUT", body: JSON.stringify({ kpis: chosen }) }, token);
                toast("KPIs saved.");
                void reload();
              } catch (e) {
                toast(e instanceof Error ? e.message : "Save failed");
              }
            }}
          >
            Save KPIs
          </button>
        </div>
      )}
    </Section>
  );
}

interface PlanShop {
  party_id: string;
  name: string;
  area: string;
  route?: string;
  sequence?: number;
  brief: string[] | null;
  cart: { item_id: string; item_name: string; qty_text: string; reason: string; in_stock: boolean }[];
  cart_label: string;
  flags?: string[] | null;
}

/** Items 11-14: a rep's day as the rep sees it. */
export function PlanViewer({ token }: Props) {
  const { data } = useKPIs(token);
  const [userId, setUserId] = useState("");
  const [plan, setPlan] = useState<{ plan_date: string; shops: PlanShop[]; worth_a_visit_off_beat: PlanShop[] | null; covering_for?: string[] | null } | null>(null);
  const [busy, setBusy] = useState(false);
  async function load(refresh: boolean) {
    if (!userId) return;
    setBusy(true);
    try {
      setPlan(await apiFetch(`/v1/plan?user_id=${userId}${refresh ? "&refresh=1" : ""}`, {}, token));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Section
      title="Rep plans"
      hint="Built overnight: shops in visit order, each with a brief and a suggested cart."
      actions={
        <div className="flex gap-2">
          <select className={input} value={userId} onChange={(e) => setUserId(e.target.value)}>
            <option value="">Choose a rep…</option>
            {(data?.reps || []).map((r) => (
              <option key={r.user_id} value={r.user_id}>
                {r.name}
              </option>
            ))}
          </select>
          <button className={btnOutline} disabled={!userId || busy} onClick={() => void load(false)}>
            Show
          </button>
          <button className={btnOutline} disabled={!userId || busy} onClick={() => void load(true)}>
            Rebuild now
          </button>
        </div>
      }
    >
      {plan && (
        <div className="space-y-2 text-xs">
          <div className="text-slate-500">
            {plan.plan_date} · {plan.shops.length} shops
            {plan.covering_for?.length ? ` · covering for ${plan.covering_for.join(", ")}` : ""}
          </div>
          {[...plan.shops, ...(plan.worth_a_visit_off_beat || [])].map((s) => (
            <details key={s.party_id} className="rounded-lg border border-slate-200 p-2">
              <summary className="cursor-pointer font-semibold text-brand-navy">
                {s.sequence ? `${s.sequence}. ` : ""}
                {s.name} <span className="font-normal text-slate-500">· {s.area}</span>
                {s.flags?.includes("REORDER_DUE") && <span className="ml-2 rounded bg-amber-100 px-1.5 text-amber-800">reorder due</span>}
                {s.flags?.includes("OFF_BEAT") && <span className="ml-2 rounded bg-teal-100 px-1.5 text-teal-800">off beat</span>}
              </summary>
              <ul className="mt-1 list-disc pl-5 text-slate-700">
                {(s.brief || []).map((b) => (
                  <li key={b}>{b}</li>
                ))}
              </ul>
              <div className="mt-2 font-semibold">{s.cart_label}</div>
              <ul className="pl-2">
                {s.cart.map((l) => (
                  <li key={l.item_id} className={l.in_stock ? "" : "text-slate-400"}>
                    {l.item_name} · {l.qty_text} — <span className="text-slate-500">{l.reason}</span>
                  </li>
                ))}
              </ul>
            </details>
          ))}
        </div>
      )}
    </Section>
  );
}

/** Item 18: are suggestions used? Pilot reps against the rest. */
export function SuggestionReport({ token, role, toast }: Props) {
  const { data, reload } = useKPIs(token);
  const [rep, setRep] = useState<{ groups: { group: string; reps: number; suggested_lines: number; taken_lines: number; not_relevant_lines: number; take_rate: number; ordered_vs_suggested_qty: number; orders: number; lines_per_order: number; avg_order_value: number }[] } | null>(null);
  useEffect(() => {
    apiFetch<typeof rep>("/v1/reports/suggestions", {}, token).then(setRep).catch(() => setRep(null));
  }, [token]);
  return (
    <Section title="Suggestions: pilot vs other reps · last 30 days" hint="Suggested lines taken, ignored or marked not relevant, and order size.">
      <Table
        head={["Group", "Reps", "Suggested", "Taken", "Take rate", "Not relevant", "Qty ordered / suggested", "Orders", "Lines/order", "Avg order"]}
        rows={(rep?.groups || []).map((g) => [
          g.group === "PILOT" ? "Pilot" : "Others",
          g.reps,
          g.suggested_lines,
          g.taken_lines,
          pct(g.take_rate),
          g.not_relevant_lines,
          pct(g.ordered_vs_suggested_qty),
          g.orders,
          g.lines_per_order.toFixed(1),
          fmtINR(g.avg_order_value),
        ])}
      />
      {role === "ADMIN" && data && (
        <div className="flex flex-wrap gap-3 text-xs">
          <span className="text-slate-500">Pilot group:</span>
          {data.reps.map((r) => (
            <label key={r.user_id} className="flex items-center gap-1">
              <input
                type="checkbox"
                checked={r.in_pilot}
                onChange={async (e) => {
                  try {
                    await apiFetch(`/v1/admin/users/${r.user_id}/pilot`, { method: "PUT", body: JSON.stringify({ in_pilot: e.target.checked }) }, token);
                    void reload();
                  } catch (err) {
                    toast(err instanceof Error ? err.message : "Save failed");
                  }
                }}
              />
              {r.name}
            </label>
          ))}
        </div>
      )}
    </Section>
  );
}

/** Item 5: price lists by shop type. */
export function PriceListSection({ token, toast }: Props) {
  const [lists, setLists] = useState<{ name: string; description: string; items: number; customers: number; source: string; upcoming: number }[]>([]);
  const [active, setActive] = useState("");
  const [items, setItems] = useState<StockItem[]>([]);
  const [rates, setRates] = useState<Record<string, { rate: string; disc: string }>>({});
  const [newName, setNewName] = useState("");
  const load = useCallback(async () => {
    const [l, it] = await Promise.allSettled([
      apiFetch<{ items: typeof lists }>("/v1/price-lists", {}, token),
      apiFetch<{ items: StockItem[] }>("/v1/items?limit=200", {}, token),
    ]);
    if (l.status === "fulfilled") setLists(l.value.items || []);
    if (it.status === "fulfilled") setItems(it.value.items || []);
  }, [token]);
  useEffect(() => {
    void load();
  }, [load]);
  const fromTally = lists.find((l) => l.name === active)?.source === "TALLY";
  async function open(name: string) {
    setActive(name);
    const res = await apiFetch<{ items: { item_id: string; rate: number; discount_pct: number }[] }>(`/v1/price-lists/${encodeURIComponent(name)}/rates`, {}, token);
    setRates(Object.fromEntries(res.items.map((r) => [r.item_id, { rate: String(r.rate), disc: String(r.discount_pct) }])));
  }
  async function save() {
    const payload = Object.entries(rates)
      .filter(([, v]) => v.rate.trim() !== "")
      .map(([item_id, v]) => ({ item_id, rate: Number(v.rate), discount_pct: Number(v.disc || 0) }));
    const remove = items.filter((i) => rates[i.id] && rates[i.id].rate.trim() === "").map((i) => i.id);
    try {
      await apiFetch(`/v1/price-lists/${encodeURIComponent(active)}`, { method: "PUT", body: JSON.stringify({ rates: payload, remove }) }, token);
      toast(`Saved ${active}.`);
      void load();
    } catch (e) {
      toast(e instanceof Error ? e.message : "Save failed");
    }
  }
  return (
    <Section
      title="Price lists"
      hint="Wholesale, retail, modern trade, key accounts… Put a customer on a list from their record; items not on the list use the item's own rate."
      actions={
        <form
          className="flex gap-2"
          onSubmit={async (e) => {
            e.preventDefault();
            if (!newName.trim()) return;
            await apiFetch(`/v1/price-lists/${encodeURIComponent(newName.trim())}`, { method: "PUT", body: JSON.stringify({ rates: [] }) }, token);
            setNewName("");
            void load();
          }}
        >
          <input className={input} placeholder="New list, e.g. Modern Trade" value={newName} onChange={(e) => setNewName(e.target.value)} />
          <button className={btnOutline}>Add</button>
        </form>
      }
    >
      <div className="flex flex-wrap gap-2 text-xs">
        {lists.map((l) => (
          <button key={l.name} className={active === l.name ? btn : btnOutline} onClick={() => void open(l.name)}>
            {l.name} · {l.items} items · {l.customers} customers{l.source === "TALLY" ? " · from Tally" : ""}
            {l.upcoming > 0 ? ` · ${l.upcoming} new rates coming` : ""}
          </button>
        ))}
      </div>
      {active && (
        <>
          <Table
            head={["Item", "Item rate", `Rate on ${active}`, "Discount %"]}
            rows={items.map((it) => [
              it.name,
              fmtINR(it.wholesale_rate),
              <input
                key="r"
                className={`${input} w-28`}
                type="number"
                disabled={fromTally}
                step="any"
                placeholder="(item rate)"
                value={rates[it.id]?.rate ?? ""}
                onChange={(e) => setRates((r) => ({ ...r, [it.id]: { rate: e.target.value, disc: r[it.id]?.disc ?? "0" } }))}
              />,
              <input
                key="d"
                className={`${input} w-20`}
                type="number"
                disabled={fromTally}
                step="any"
                value={rates[it.id]?.disc ?? ""}
                onChange={(e) => setRates((r) => ({ ...r, [it.id]: { rate: r[it.id]?.rate ?? "", disc: e.target.value } }))}
              />,
            ])}
          />
          {fromTally ? (
            <p className="text-xs text-slate-500">This list comes from Tally. Change its rates there.</p>
          ) : (
          <div className="flex gap-2">
            <button className={btn} onClick={() => void save()}>
              Save {active}
            </button>
            <button
              className={btnOutline}
              onClick={async () => {
                if (!confirm(`Delete price list ${active}? Customers on it go back to item rates.`)) return;
                await apiFetch(`/v1/price-lists/${encodeURIComponent(active)}`, { method: "DELETE" }, token);
                setActive("");
                void load();
              }}
            >
              Delete list
            </button>
          </div>
          )}
        </>
      )}
    </Section>
  );
}

/** Item 8: who stands in for whom. Orders still count for the beat's own rep. */
export function SubstituteSection({ token, toast }: Props) {
  const { data } = useKPIs(token);
  const [subs, setSubs] = useState<{ id: string; absent_name: string; substitute_name: string; from_date: string; to_date: string }[]>([]);
  const [absent, setAbsent] = useState("");
  const [sub, setSub] = useState("");
  const today = new Date().toISOString().slice(0, 10);
  const [from, setFrom] = useState(today);
  const [to, setTo] = useState(today);
  const load = useCallback(async () => {
    try {
      setSubs((await apiFetch<{ items: typeof subs }>("/v1/substitutions", {}, token)).items || []);
    } catch {
      setSubs([]);
    }
  }, [token]);
  useEffect(() => {
    void load();
  }, [load]);
  const reps = data?.reps || [];
  return (
    <Section title="Substitute reps" hint="A stand-in gets the absent rep's plan, briefs and suggestions; the orders count for the beat's own rep.">
      <form
        className="flex flex-wrap items-center gap-2 text-xs"
        onSubmit={async (e) => {
          e.preventDefault();
          try {
            await apiFetch("/v1/substitutions", { method: "POST", body: JSON.stringify({ absent_user_id: absent, substitute_user_id: sub, from_date: from, to_date: to }) }, token);
            toast("Substitute set.");
            void load();
          } catch (err) {
            toast(err instanceof Error ? err.message : "Save failed");
          }
        }}
      >
        <select className={input} value={absent} onChange={(e) => setAbsent(e.target.value)}>
          <option value="">Absent rep…</option>
          {reps.map((r) => (
            <option key={r.user_id} value={r.user_id}>
              {r.name}
            </option>
          ))}
        </select>
        <span>covered by</span>
        <select className={input} value={sub} onChange={(e) => setSub(e.target.value)}>
          <option value="">Stand-in…</option>
          {reps.filter((r) => r.user_id !== absent).map((r) => (
            <option key={r.user_id} value={r.user_id}>
              {r.name}
            </option>
          ))}
        </select>
        <input className={input} type="date" value={from} onChange={(e) => setFrom(e.target.value)} />
        <span>to</span>
        <input className={input} type="date" value={to} onChange={(e) => setTo(e.target.value)} />
        <button className={btn} disabled={!absent || !sub}>
          Save
        </button>
      </form>
      <Table
        head={["Absent", "Covered by", "From", "To", ""]}
        rows={subs.map((s) => [
          s.absent_name,
          s.substitute_name,
          s.from_date,
          s.to_date,
          <button
            key="x"
            className={btnOutline}
            onClick={async () => {
              await apiFetch(`/v1/substitutions/${s.id}`, { method: "DELETE" }, token);
              void load();
            }}
          >
            Remove
          </button>,
        ])}
        empty="No one is standing in for anyone."
      />
    </Section>
  );
}

/** Item 10: read past sales invoices from Tally so suggestions work from day one. */
export function HistoryImportSection({ token, toast }: Props) {
  const [st, setSt] = useState<{ from: string; status: string; note: string; through: string; lines: number } | null>(null);
  const [months, setMonths] = useState(12);
  const load = useCallback(async () => {
    try {
      setSt(await apiFetch("/v1/sync/history-import", {}, token));
    } catch {
      setSt(null);
    }
  }, [token]);
  useEffect(() => {
    void load();
  }, [load]);
  if (!st) return null;
  return (
    <Section title="Tally sales history" hint="The Tally connector reads one month per sync cycle and suggestions use it straight away.">
      <div className="flex flex-wrap items-center gap-3 text-xs">
        <span>
          Status: <b>{st.status || "not requested"}</b>
          {st.from ? ` · from ${st.from}` : ""}
          {st.through ? ` · read up to ${st.through}` : ""} · {st.lines} invoice lines stored
        </span>
        {st.note && <span className="text-rose-700">{st.note}</span>}
        <select className={input} value={months} onChange={(e) => setMonths(Number(e.target.value))}>
          {[6, 12, 18, 24].map((m) => (
            <option key={m} value={m}>
              {m} months
            </option>
          ))}
        </select>
        <button
          className={btn}
          onClick={async () => {
            await apiFetch("/v1/sync/history-import", { method: "POST", body: JSON.stringify({ months }) }, token);
            toast("Requested. The Tally connector will start on its next cycle.");
            void load();
          }}
        >
          Import from Tally
        </button>
      </div>
    </Section>
  );
}
