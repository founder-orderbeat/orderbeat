"use client";

import { useEffect, useMemo, useState } from "react";
import { apiFetch } from "@/lib/api";

type ListItem = { name: string; parent: string; depth: number };
type Lists = { ledger_groups: ListItem[]; stock_groups: ListItem[]; godowns: ListItem[] };
export type GroupKind = "ledger" | "stock" | "godown";

const COLUMNS: { kind: GroupKind; list: keyof Lists; label: string; none: string; hint: string }[] = [
  { kind: "ledger", list: "ledger_groups", label: "Customer ledger groups", none: "None selected: every ledger is read.", hint: "Customers in a selected group and in every group under it are read." },
  { kind: "stock", list: "stock_groups", label: "Stock groups", none: "None selected: every item is read.", hint: "Items in a selected group and in every group under it are read." },
  { kind: "godown", list: "godowns", label: "Godowns / vans", none: "None selected: stock in every godown counts.", hint: "Stock counts only in the selected godowns and those under them." },
];

/**
 * Section 5 of Tally Mapping: which ledger groups, stock groups and godowns
 * sync, chosen from Tally's own lists (sent by the connector or the add-on).
 * OrderBeat adds every group under a selected one before the sync reads them.
 */
export function TallyGroupPicker({
  token,
  selected,
  onAdd,
  onRemove,
}: {
  token: string;
  selected: Record<GroupKind, string[]>;
  onAdd: (kind: GroupKind, name: string) => void;
  onRemove: (kind: GroupKind, index: number) => void;
}) {
  const [lists, setLists] = useState<Lists | null>(null);
  const [error, setError] = useState("");
  const [pick, setPick] = useState<Record<GroupKind, string>>({ ledger: "", stock: "", godown: "" });

  useEffect(() => {
    apiFetch<Lists>("/v1/tally/lists", {}, token)
      .then(setLists)
      .catch((e) => setError(e instanceof Error ? e.message : "Could not load Tally's groups."));
  }, [token]);

  const known = useMemo(() => {
    const out: Record<GroupKind, Set<string>> = { ledger: new Set(), stock: new Set(), godown: new Set() };
    for (const c of COLUMNS) for (const it of lists?.[c.list] || []) out[c.kind].add(it.name.toLowerCase());
    return out;
  }, [lists]);

  return (
    <div>
      {error && <p className="mb-2 text-xs text-rose-700">{error}</p>}
      <div className="grid gap-4 md:grid-cols-3">
        {COLUMNS.map((c) => {
          const items = lists?.[c.list] || [];
          const chosen = selected[c.kind] || [];
          const value = pick[c.kind] || items.find((it) => !chosen.includes(it.name))?.name || "";
          return (
            <div key={c.kind}>
              <label htmlFor={`tally-pick-${c.kind}`} className="block text-xs font-bold text-slate-700">
                {c.label}
              </label>
              <div className="mt-1 flex gap-1.5">
                <select
                  id={`tally-pick-${c.kind}`}
                  value={value}
                  onChange={(e) => setPick((p) => ({ ...p, [c.kind]: e.target.value }))}
                  disabled={items.length === 0}
                  className="min-w-0 flex-1 rounded-lg border border-slate-300 bg-white px-2.5 py-1.5"
                >
                  {items.length === 0 && <option value="">{lists ? "Not read from Tally yet" : "Loading…"}</option>}
                  {items.map((it) => (
                    <option key={it.name} value={it.name} disabled={chosen.includes(it.name)}>
                      {"   ".repeat(it.depth) + (it.depth ? "└ " : "") + it.name}
                    </option>
                  ))}
                </select>
                <button
                  type="button"
                  disabled={!value || chosen.includes(value)}
                  onClick={() => {
                    onAdd(c.kind, value);
                    setPick((p) => ({ ...p, [c.kind]: "" }));
                  }}
                  className="btn-secondary rounded-lg px-3 py-1.5 disabled:opacity-50"
                >
                  + Add
                </button>
              </div>
              <div className="mt-2 flex flex-wrap gap-1.5">
                {chosen.map((g, i) => {
                  const missing = items.length > 0 && !known[c.kind].has(g.toLowerCase());
                  return (
                    <span
                      key={g}
                      title={missing ? "Tally has no group by this name: remove it, or check the name in Tally." : undefined}
                      className={`inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-xs font-bold ${
                        missing ? "border-amber-600 bg-amber-50 text-amber-900" : "border-teal-700 bg-teal-50 text-teal-900"
                      }`}
                    >
                      {g}
                      {missing && <span className="font-normal">(not in Tally)</span>}
                      <button
                        type="button"
                        aria-label={`Remove ${g}`}
                        onClick={() => onRemove(c.kind, i)}
                        className="font-extrabold hover:text-teal-700"
                      >
                        &times;
                      </button>
                    </span>
                  );
                })}
              </div>
              <p className="mt-1.5 text-[11px] text-slate-500">{chosen.length ? c.hint : c.none}</p>
            </div>
          );
        })}
      </div>
      {lists && COLUMNS.every((c) => (lists[c.list] || []).length === 0) && (
        <p className="mt-2 text-[11px] text-slate-500">
          Tally&apos;s groups and godowns appear here after the connector or the add-on next syncs.
        </p>
      )}
    </div>
  );
}
