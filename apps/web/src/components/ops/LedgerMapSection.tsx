"use client";

import { useEffect, useMemo, useState } from "react";
import { Section } from "@/components/field/common";
import { apiFetch } from "@/lib/api";
import { LEDGER_COLUMNS, ledgerFit, rateKey, type LedgerMap } from "@/lib/invoicing";

const rateLabel = (r: number) => (r === 0 ? "0% (exempt)" : `${rateKey(r)}%`);

/** Which Tally ledger sales and GST go to, in general and for each GST rate. */
export function LedgerMapSection({ token }: { token: string }) {
  const [data, setData] = useState<LedgerMap | null>(null);
  const [values, setValues] = useState<Record<string, string>>({});
  const [message, setMessage] = useState<{ text: string; bad?: boolean } | null>(null);
  const [busy, setBusy] = useState(false);

  const show = (d: LedgerMap) => {
    setData(d);
    setValues(d.mappings);
  };
  useEffect(() => {
    apiFetch<LedgerMap>("/v1/invoicing/ledgers", {}, token)
      .then(show)
      .catch((e) => setMessage({ text: e instanceof Error ? e.message : "Could not load the ledgers.", bad: true }));
  }, [token]);

  const inTally = useMemo(() => new Set((data?.ledgers || []).map((l) => l.name)), [data]);

  // Ledgers to suggest for a box: the best fits first, then the rest of the kind.
  const choices = (column: string, rate: number | null) => {
    const kind = column === "sales_ledger" ? "SALES" : "TAX";
    return (data?.ledgers || [])
      .filter((l) => l.kind === kind)
      .map((l) => ({ name: l.name, fit: rate === null ? 0 : ledgerFit(l, column, rate) }))
      .sort((a, b) => b.fit - a.fit || a.name.localeCompare(b.name));
  };

  const fillIn = () => {
    if (!data) return;
    const next = { ...values };
    let filled = 0;
    for (const r of data.rates) {
      for (const c of LEDGER_COLUMNS) {
        const k = `${c.key}_${rateKey(r)}`;
        if (next[k] || (r === 0 && c.key !== "sales_ledger")) continue;
        const options = choices(c.key, r);
        // The first row's ledger already right for this rate: leave it to that.
        if (options.some((o) => o.fit > 0 && o.name === next[c.key])) continue;
        const best = options[0];
        if (best && best.fit > 0) {
          next[k] = best.name;
          filled++;
        }
      }
    }
    setValues(next);
    setMessage({ text: filled ? `Filled in ${filled} from Tally's ledger names. Check them, then save.` : "No more matches found in Tally's ledger names.", bad: !filled });
  };

  const save = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setMessage(null);
    try {
      show(await apiFetch<LedgerMap>("/v1/invoicing/ledgers", { method: "PUT", body: JSON.stringify({ mappings: values }) }, token));
      setMessage({ text: "Saved. Orders, invoices and credit notes sent from now on use these ledgers." });
    } catch (err) {
      setMessage({ text: err instanceof Error ? err.message : "Could not save", bad: true });
    } finally {
      setBusy(false);
    }
  };

  const box = (column: (typeof LEDGER_COLUMNS)[number], rate: number | null) => {
    const k = rate === null ? column.key : `${column.key}_${rateKey(rate)}`;
    const v = values[k] || "";
    const listId = `ledgers-${k.replace(".", "-")}`;
    const unknown = v.trim() !== "" && inTally.size > 0 && !inTally.has(v.trim());
    return (
      <label key={k} className="block text-xs font-medium text-slate-700">
        {column.label}
        <input
          list={listId}
          value={v}
          maxLength={200}
          placeholder={rate === null ? column.fallback : "Same as other rates"}
          onChange={(e) => setValues({ ...values, [k]: e.target.value })}
          className={`mt-1 w-full rounded-lg border px-2 py-1.5 text-sm font-normal ${unknown ? "border-amber-500 bg-amber-50" : "border-slate-300"}`}
        />
        <datalist id={listId}>
          {choices(column.key, rate).map((c) => (
            <option key={c.name} value={c.name} />
          ))}
        </datalist>
        {unknown && <span className="mt-0.5 block font-normal text-amber-800">Not in Tally</span>}
      </label>
    );
  };

  return (
    <form onSubmit={save} className="mt-4 max-w-4xl">
      <Section title="Ledgers in Tally" hint="Where sales and GST are posted. Leave a rate blank to use the first row.">
        <div aria-live="polite">
          {message && <p className={`rounded-xl border px-4 py-2.5 text-sm ${message.bad ? "border-rose-300 bg-rose-50 text-rose-800" : "border-emerald-300 bg-emerald-50 text-emerald-900"}`}>{message.text}</p>}
        </div>
        {data && (
          <>
            <p className="text-sm text-slate-700">
              {data.read_at
                ? `Names are suggested from ${data.ledgers.length} sales and tax ledgers in Tally.`
                : "Tally's ledger names appear here within an hour of the connector running. Until then, type them exactly as in Tally."}{" "}
              A name Tally does not have stops sending to Tally until it is fixed.
            </p>
            {[null, ...data.rates].map((r) => (
              <fieldset key={r ?? "any"} className="rounded-xl border border-slate-200 p-3">
                <legend className="px-1 text-sm font-semibold text-slate-900">{r === null ? "Any other rate" : rateLabel(r)}</legend>
                {r === 0 && <p className="mb-2 text-xs text-slate-500">No GST on these items, so only the sales ledger.</p>}
                <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">{LEDGER_COLUMNS.filter((c) => r !== 0 || c.key === "sales_ledger").map((c) => box(c, r))}</div>
              </fieldset>
            ))}
            <div className="flex flex-wrap gap-2">
              <button type="submit" disabled={busy} className="btn-primary h-10 rounded-lg px-5 text-sm">{busy ? "Saving…" : "Save ledgers"}</button>
              {data.ledgers.length > 0 && (
                <button type="button" onClick={fillIn} className="h-10 rounded-lg border border-slate-300 bg-white px-4 text-sm font-medium text-slate-800 hover:bg-slate-50">
                  Fill in from Tally
                </button>
              )}
            </div>
          </>
        )}
      </Section>
    </form>
  );
}
