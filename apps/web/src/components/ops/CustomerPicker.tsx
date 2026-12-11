"use client";

import { useId, useState } from "react";
import { fmtINR, Party } from "@/lib/api";
import { useSearch } from "@/lib/use-search";

/** Finds one customer among all of them by typing; nothing is chosen until the person picks. */
export function CustomerPicker({
  token,
  value,
  onPick,
  required,
  error,
  className,
}: {
  token: string;
  value: Party | null;
  onPick: (p: Party) => void;
  required?: boolean;
  error?: string;
  className?: string;
}) {
  const id = useId();
  const [q, setQ] = useState("");
  const [open, setOpen] = useState(false);
  const parties = useSearch<Party>("/v1/parties", token, q);
  return (
    <div className={className}>
      <label htmlFor={id} className="mb-1.5 block text-[13px] font-medium text-slate-700">
        Customer
        {required && <span className="ml-0.5 text-rose-600" aria-hidden="true">*</span>}
      </label>
      {value && !open ? (
        <button type="button" onClick={() => setOpen(true)} className="btn-secondary flex w-full flex-wrap items-center gap-x-3 rounded-lg px-3 py-2 text-left text-xs">
          <span className="font-semibold text-brand-navy">{value.name}</span>
          <span className="text-slate-500">{[value.area_name, value.city_name].filter(Boolean).join(", ")}</span>
          <span className="text-slate-500">Due {fmtINR(value.open_due)}{value.credit_limit > 0 ? ` of ${fmtINR(value.credit_limit)} limit` : ""}</span>
          {value.credit_hold && <span className="rounded bg-rose-50 px-1.5 py-0.5 font-semibold text-rose-700">On credit hold</span>}
        </button>
      ) : (
        <div className="relative">
          <input
            id={id}
            type="search"
            aria-invalid={error ? true : undefined}
            aria-describedby={error ? `${id}-note` : undefined}
            autoComplete="off"
            value={q}
            onChange={(e) => setQ(e.target.value)}
            onFocus={() => setOpen(true)}
            onBlur={() => setTimeout(() => setOpen(false), 150)}
            placeholder="Search customer by name, area or code"
            className="w-full rounded-lg border border-slate-300 px-3 py-2 text-xs"
          />
          {open && (
            <div className="absolute z-30 mt-1 max-h-60 w-full overflow-auto rounded-lg border border-slate-200 bg-white shadow-lg">
              {parties.length === 0 && <div className="px-3 py-2 text-xs text-slate-500">No customers found. Add one under Customers first.</div>}
              {parties.map((p) => (
                <button
                  type="button"
                  key={p.id}
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={() => {
                    onPick(p);
                    setOpen(false);
                    setQ("");
                  }}
                  className="block w-full px-3 py-1.5 text-left text-xs hover:bg-slate-50"
                >
                  <span className="font-semibold text-brand-navy">{p.name}</span>
                  <span className="ml-2 text-slate-500">
                    {[p.area_name, p.city_name].filter(Boolean).join(", ")} · due {fmtINR(p.open_due)}
                  </span>
                </button>
              ))}
            </div>
          )}
        </div>
      )}
      {error && <p id={`${id}-note`} className="mt-1 text-[12px] leading-4 text-rose-700">{error}</p>}
    </div>
  );
}
