"use client";

import { useCallback, useEffect, useState } from "react";
import { apiFetch, fmtINR, StockItem } from "@/lib/api";
import { btn, btnOutline, input, pct, Section, Table } from "./common";

type Props = { token: string; role: string; toast: (m: string) => void };

function useGet<T>(path: string, token: string): [T | null, () => void] {
  const [data, setData] = useState<T | null>(null);
  const load = useCallback(() => {
    apiFetch<T>(path, {}, token).then(setData).catch(() => setData(null));
  }, [path, token]);
  useEffect(() => load(), [load]);
  return [data, load];
}

/** Item 27: what separates strong reps from weak ones. */
export function CoachingSection({ token }: Props) {
  const [data] = useGet<{ team_median: Record<string, number>; reps: { name: string; metrics: Record<string, number>; notes: string[] | null }[] }>(
    "/v1/reports/coaching",
    token
  );
  return (
    <Section title="Coaching · last 30 days" hint="Each rep against the team median; notes show where a rep is more than 20% below it.">
      <Table
        head={["Rep", "Lines/order", "Orders per visit", "Lines with scheme", "Min between visits", "Collections vs sales", "Suggestions used", "Worth a conversation"]}
        rows={(data?.reps || []).map((r) => [
          r.name,
          r.metrics.lines_per_order.toFixed(1),
          pct(r.metrics.strike_rate),
          pct(r.metrics.scheme_line_share),
          Math.round(r.metrics.minutes_between_visits),
          pct(r.metrics.collection_ratio),
          pct(r.metrics.suggestion_take_rate),
          (r.notes || []).join("; ") || "—",
        ])}
      />
    </Section>
  );
}

const FLAG_LABEL: Record<string, string> = {
  SAME_SPOT: "Several shops from one spot",
  IMPOSSIBLE_SPEED: "Impossible travel speed",
  END_OF_DAY_BATCH: "Evening batch of visits",
  OUTSIDE_SHOP: "Logged away from the shop",
};

/** Item 31: visits that look made up. */
export function VisitChecksSection({ token }: Props) {
  const [data] = useGet<{ visits: number; flags: { rep: string; kind: string; when: string; detail: string }[] }>("/v1/reports/visit-checks", token);
  return (
    <Section title="Visit checks · last 7 days" hint={`${data?.visits ?? 0} visits with GPS checked. A flag is a reason to ask, not proof.`}>
      <Table
        head={["Rep", "Check", "When", "Detail"]}
        rows={(data?.flags || []).map((f) => [f.rep, FLAG_LABEL[f.kind] || f.kind, new Date(f.when).toLocaleString("en-IN"), f.detail])}
        empty="Nothing unusual."
      />
    </Section>
  );
}

/** Item 35: why shops did not order. */
export function NoOrderSection({ token }: Props) {
  const [data] = useGet<{ rows: { rep: string; area: string; reason: string; count: number }[] }>("/v1/reports/no-order", token);
  return (
    <Section title="No-order reasons · last 30 days">
      <Table head={["Reason", "Rep", "Area", "Visits"]} rows={(data?.rows || []).map((r) => [r.reason.toLowerCase().replace(/_/g, " "), r.rep, r.area, r.count])} />
    </Section>
  );
}

/** Item 36: possible duplicate shops, wrong pins, products with several names. */
export function DataQualitySection({ token }: Props) {
  const [data] = useGet<{ issues: { kind: string; names: string[]; detail: string }[] }>("/v1/reports/data-quality", token);
  const label: Record<string, string> = {
    DUPLICATE_SHOP: "Possible duplicate shop",
    SHARED_GPS: "Shared GPS pin",
    FAR_GPS: "GPS pin far from its area",
    SIMILAR_PRODUCTS: "Product with two names",
  };
  return (
    <Section title="Data checks" hint="Fix these in the customer or item record; duplicates confuse suggestions and Tally.">
      <Table head={["Check", "Records", "Why"]} rows={(data?.issues || []).map((i) => [label[i.kind] || i.kind, i.names.join(" · "), i.detail])} empty="No problems found." />
    </Section>
  );
}

/** Item 33: festivals and stocking advice. */
export function StockingSection({ token, role, toast }: Props) {
  const [stock] = useGet<{ days: number; items: { name: string; expected_demand: number; stock: number; shortfall: number; festival?: string; festival_uplift: number }[] }>(
    "/v1/reports/stocking?days=30",
    token
  );
  const [fests, reloadFests] = useGet<{ items: { name: string; starts_on: string; ends_on: string }[] }>("/v1/festivals", token);
  const [text, setText] = useState("");
  useEffect(() => setText((fests?.items || []).map((f) => `${f.name}, ${f.starts_on}, ${f.ends_on}`).join("\n")), [fests]);
  return (
    <>
      <Section title="Stocking advice · next 30 days" hint="Expected demand from recent sales (in each item's rate unit), raised for a festival when last year's sales rose around it.">
        <Table
          head={["Item", "Expected demand", "In stock", "Short by", "Festival"]}
          rows={(stock?.items || []).map((i) => [
            i.name,
            i.expected_demand,
            i.stock,
            i.shortfall > 0 ? <b key="s" className="text-rose-700">{i.shortfall}</b> : "—",
            i.festival ? `${i.festival} (${pct(i.festival_uplift - 1)})` : "—",
          ])}
        />
      </Section>
      <Section title="Festival calendar" hint="One per line: name, start date, end date. Suggestions rise before these dates by last year's change.">
        <textarea className={`${input} h-32 w-full font-mono`} value={text} onChange={(e) => setText(e.target.value)} disabled={role !== "ADMIN"} placeholder={"Diwali, 2026-11-05, 2026-11-09\nHoli, 2027-03-20, 2027-03-22"} />
        {role === "ADMIN" && (
          <button
            className={btn}
            onClick={async () => {
              const rows = text
                .split("\n")
                .map((l) => l.split(",").map((x) => x.trim()))
                .filter((p) => p.length === 3 && p[0])
                .map(([name, starts_on, ends_on]) => ({ name, starts_on, ends_on }));
              try {
                await apiFetch("/v1/festivals", { method: "PUT", body: JSON.stringify(rows) }, token);
                toast("Festival calendar saved.");
                reloadFests();
              } catch (e) {
                toast(e instanceof Error ? e.message : "Save failed");
              }
            }}
          >
            Save calendar
          </button>
        )}
      </Section>
    </>
  );
}

/** Item 28: new-product launches. */
export function LaunchSection({ token, toast }: Props) {
  const [launches, reload] = useGet<{ items: { id: string; item_name: string; starts_on: string; ends_on: string; targets: number; bought: number; by_rep: { rep: string; targets: number; bought: number }[] | null }[] }>(
    "/v1/launches",
    token
  );
  const [items, setItems] = useState<StockItem[]>([]);
  const [itemId, setItemId] = useState("");
  const [targets, setTargets] = useState<{ party_id: string; name: string; area: string; group_value_90d: number; rep: string }[]>([]);
  const [picked, setPicked] = useState<Record<string, boolean>>({});
  useEffect(() => {
    apiFetch<{ items: StockItem[] }>("/v1/items?limit=200", {}, token).then((r) => setItems(r.items || [])).catch(() => undefined);
  }, [token]);
  async function findTargets() {
    const res = await apiFetch<{ targets: typeof targets }>(`/v1/launches/targets?item_id=${itemId}`, {}, token);
    setTargets(res.targets);
    setPicked(Object.fromEntries(res.targets.slice(0, 30).map((t) => [t.party_id, true])));
  }
  return (
    <Section title="New-product launches" hint="Likely buyers are strong buyers of the same product group who do not stock it yet. Picked shops get it as a 'New launch' line in their plan for 30 days.">
      <div className="flex flex-wrap gap-2 text-xs">
        <select className={input} value={itemId} onChange={(e) => setItemId(e.target.value)}>
          <option value="">New product…</option>
          {items.map((i) => (
            <option key={i.id} value={i.id}>
              {i.name}
            </option>
          ))}
        </select>
        <button className={btnOutline} disabled={!itemId} onClick={() => void findTargets()}>
          Find likely buyers
        </button>
        {targets.length > 0 && (
          <button
            className={btn}
            onClick={async () => {
              const ids = Object.keys(picked).filter((k) => picked[k]);
              try {
                await apiFetch("/v1/launches", { method: "POST", body: JSON.stringify({ item_id: itemId, party_ids: ids }) }, token);
                toast(`Launch started for ${ids.length} shops.`);
                setTargets([]);
                reload();
              } catch (e) {
                toast(e instanceof Error ? e.message : "Could not start");
              }
            }}
          >
            Start launch
          </button>
        )}
      </div>
      {targets.length > 0 && (
        <Table
          head={["", "Shop", "Area", "Group sales 90d", "Rep"]}
          rows={targets.map((t) => [
            <input key="c" type="checkbox" checked={!!picked[t.party_id]} onChange={(e) => setPicked((p) => ({ ...p, [t.party_id]: e.target.checked }))} />,
            t.name,
            t.area,
            fmtINR(t.group_value_90d),
            t.rep || "—",
          ])}
        />
      )}
      <Table
        head={["Product", "From", "To", "Shops bought / targeted", "By rep"]}
        rows={(launches?.items || []).map((l) => [
          l.item_name,
          l.starts_on,
          l.ends_on,
          `${l.bought} / ${l.targets}`,
          (l.by_rep || []).map((r) => `${r.rep} ${r.bought}/${r.targets}`).join(", "),
        ])}
        empty="No launches yet."
      />
    </Section>
  );
}

/** Item 38: phones holding unsent orders or visits for over a day. */
export function DevicesAtRiskSection({ token }: Props) {
  const [data] = useGet<{ items: { user: string; device_label: string; pending_items: number; oldest_pending_at: string; last_seen_at: string }[] }>(
    "/v1/admin/devices/at-risk",
    token
  );
  return (
    <Section title="Phones with unsent work" hint="Orders and visits still on a phone for more than a day. Ask the rep to open the app with internet before the phone is lost or handed over.">
      <Table
        head={["Rep", "Phone", "Unsent", "Oldest", "Last seen"]}
        rows={(data?.items || []).map((d) => [d.user, d.device_label, d.pending_items, d.oldest_pending_at.slice(0, 16), d.last_seen_at.slice(0, 16)])}
        empty="All phones are up to date."
      />
    </Section>
  );
}
