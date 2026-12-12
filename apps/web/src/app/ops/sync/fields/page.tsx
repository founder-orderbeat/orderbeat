"use client";

import { useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { AppShell } from "@/components/AppShell";
import { LoadErrorBanner } from "@/components/LoadErrorBanner";
import { Section, btn, btnOutline, input } from "@/components/field/common";
import { useAuth } from "@/lib/auth-context";
import { API_BASE_URL, apiFetch } from "@/lib/api";

// Which fields this company exchanges with Tally.
// Server: backend/internal/httpapi/tally_fields.go

type Entity = "CUSTOMER" | "ITEM";
type Mode = "OFF" | "FROM_TALLY" | "TO_TALLY" | "BOTH";
type TallyField = {
  id: string;
  entity: Entity;
  custom: boolean;
  label: string;
  tally_name: string;
  target: string;
  mode: Mode;
  modes: Mode[];
  samples: string[];
  found_in_tally: boolean;
  native: boolean;
  kind: Kind;
  options: string[];
  required: boolean;
};
type Kind = "TEXT" | "NUMBER" | "DATE" | "YESNO" | "LIST";
const KIND_LABEL: Record<Kind, string> = { TEXT: "Text", NUMBER: "Number", DATE: "Date", YESNO: "Yes or no", LIST: "A list" };
type PageData = {
  core: Record<Entity, string[]>;
  fields: TallyField[];
  targets: Record<Entity, { key: string; label: string }[]>;
  addon: boolean;
  finding: boolean;
  found_at: string;
  found_count: number;
  rereading: Record<Entity, boolean>;
};
type Differences = { total: number; items: { name: string; orderbeat: string; tally: string }[] };

const MODE_LABEL: Record<Mode, string> = { OFF: "Off", FROM_TALLY: "From Tally", TO_TALLY: "To Tally", BOTH: "Both ways" };
const ENTITY_LABEL: Record<Entity, string> = { CUSTOMER: "Customers", ITEM: "Items" };

export default function TallyFieldsPage() {
  const router = useRouter();
  const { session, loading } = useAuth();
  const token = session?.access_token;
  const [data, setData] = useState<PageData | null>(null);
  const [loadError, setLoadError] = useState("");
  const [message, setMessage] = useState<{ text: string; bad?: boolean } | null>(null);
  const [busy, setBusy] = useState("");
  const [confirm, setConfirm] = useState<{ field: TallyField; mode: Mode; diff: Differences } | null>(null);

  const load = useCallback(async () => {
    if (!token) return;
    try {
      setData(await apiFetch<PageData>("/v1/tally/fields", {}, token));
      setLoadError("");
    } catch (e) {
      setLoadError(e instanceof Error ? e.message : "Could not load the Tally fields.");
    }
  }, [token]);

  useEffect(() => {
    if (!loading && !session) router.replace("/");
    else void load();
  }, [loading, session, router, load]);

  // While Tally is being read, look for the result.
  const waiting = Boolean(data && (data.finding || data.rereading.CUSTOMER || data.rereading.ITEM));
  useEffect(() => {
    if (!waiting) return;
    const t = setInterval(() => void load(), 5000);
    return () => clearInterval(t);
  }, [waiting, load]);

  const send = async (key: string, path: string, method: string, body: unknown, done: string) => {
    setBusy(key);
    setMessage(null);
    try {
      setData(await apiFetch<PageData>(path, { method, body: JSON.stringify(body) }, token));
      setMessage({ text: done });
      return true;
    } catch (e) {
      setMessage({ text: e instanceof Error ? e.message : "Could not save", bad: true });
      return false;
    } finally {
      setBusy("");
    }
  };

  const setMode = (f: TallyField, mode: Mode) =>
    send(f.id, `/v1/tally/fields/${f.id}`, "PUT", { mode }, mode === "OFF"
      ? `${f.label} is off. Nothing was deleted.`
      : `${f.label}: ${MODE_LABEL[mode]}. It applies on the next sync.`);

  const download = async () => {
    setMessage(null);
    try {
      const res = await fetch(`${API_BASE_URL}/v1/tally/fields/addon-file`, { headers: { Authorization: `Bearer ${token}` } });
      if (!res.ok) throw new Error(((await res.json()) as { error?: string }).error);
      const url = URL.createObjectURL(await res.blob());
      const a = document.createElement("a");
      a.href = url;
      a.download = "orderbeat_fields.tdl";
      a.click();
      URL.revokeObjectURL(url);
    } catch (e) {
      setMessage({ text: e instanceof Error && e.message ? e.message : "Could not download the file", bad: true });
    }
  };

  const chooseMode = async (f: TallyField, mode: Mode) => {
    const sends = (m: Mode) => m === "TO_TALLY" || m === "BOTH";
    if (!sends(mode) || sends(f.mode)) {
      await setMode(f, mode);
      return;
    }
    // About to start changing Tally: first show where the two differ.
    setBusy(f.id);
    setMessage(null);
    try {
      const diff = await apiFetch<Differences>(`/v1/tally/fields/${f.id}/differences`, {}, token);
      setConfirm({ field: f, mode, diff });
    } catch (e) {
      setMessage({ text: e instanceof Error ? e.message : "Could not compare with Tally", bad: true });
    } finally {
      setBusy("");
    }
  };

  return (
    <AppShell title="Tally fields" subtitle="Choose which details OrderBeat exchanges with your Tally. Change them at any time; nothing has to be installed.">
      <LoadErrorBanner message={loadError} onRetry={() => void load()} />
      <div aria-live="polite">
        {message && (
          <p className={`mb-4 rounded-xl border px-4 py-2.5 text-sm ${message.bad ? "border-rose-300 bg-rose-50 text-rose-800" : "border-emerald-300 bg-emerald-50 text-emerald-900"}`}>
            {message.text}
          </p>
        )}
      </div>
      {data && (
        <div className="space-y-4">
          <Section
            title="Your own Tally fields"
            hint={data.addon
              ? "Fields added to your Tally by a TDL. Add each by its TDL name and set it to From Tally. Then download the fields file and load it in Tally next to the OrderBeat add-on (F1 Help > TDLs & Add-ons). Download it again when you change these fields."
              : "Fields added to your Tally by a TDL. To find one, fill it in on a customer or item in Tally, then press Find custom fields."}
            actions={
              data.addon ? (
                <button type="button" className={btn} disabled={busy !== "" || !data.fields.some((f) => f.custom && f.mode !== "OFF")} onClick={() => void download()}>
                  Download fields file
                </button>
              ) : <button
                type="button"
                className={btn}
                disabled={data.finding || busy !== ""}
                onClick={() => void send("find", "/v1/tally/fields/discover", "POST", {}, "OrderBeat will look in Tally on the next sync.")}
              >
                {data.finding ? "Looking in Tally…" : "Find custom fields"}
              </button>
            }
          >
            <p className="text-xs text-slate-600">
              This page is for customers and items. Fields on orders, their items, invoices and payments are set up under{" "}
              <Link href="/ops/order-fields" className="font-semibold text-brand-navy underline">Order fields</Link>, which can read them from Tally too.
            </p>
            {data.found_at && !data.finding && (
              <p className="text-xs text-slate-600">
                {data.found_count === 0 ? "Last search found no custom fields." : `Last search found ${data.found_count} custom field${data.found_count === 1 ? "" : "s"}.`}
              </p>
            )}
            <AddField onAdd={(entity, tally_name) => send("add", "/v1/tally/fields", "POST", { entity, tally_name }, `${tally_name} added. It is off until you switch it on.`)} />
          </Section>

          {(["CUSTOMER", "ITEM"] as Entity[]).map((entity) => (
            <Section key={entity} title={ENTITY_LABEL[entity]} hint={`Always synced: ${data.core[entity].join(", ")}.`}>
              {data.rereading[entity] && (
                <p className="rounded-lg bg-sky-50 px-3 py-2 text-xs text-sky-900">All {ENTITY_LABEL[entity].toLowerCase()} will be read from Tally again on the next sync.</p>
              )}
              <ul className="divide-y divide-slate-100 rounded-xl border border-slate-200">
                {data.fields.filter((f) => f.entity === entity).map((f) => (
                  <li key={f.id} className="p-3" data-field={f.label}>
                    <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
                      <div className="min-w-0 flex-1 basis-48">
                        <div className="text-sm font-semibold text-slate-900">
                          {f.label}
                          {f.custom && !f.native && <span className="ml-2 rounded-full bg-violet-50 px-2 py-0.5 text-xs font-semibold text-violet-700">Custom</span>}
                          {f.native && <span className="ml-2 rounded-full bg-sky-50 px-2 py-0.5 text-xs font-semibold text-sky-800">Tally&apos;s own, read only</span>}
                        </div>
                        <div className="break-words text-xs text-slate-500">
                          In Tally: {f.tally_name}
                          {f.samples.length > 0 && <> · for example {f.samples.join(", ")}</>}
                          {f.custom && !f.found_in_tally && <> · not seen in Tally yet</>}
                        </div>
                      </div>
                      {f.custom && (
                        <select
                          aria-label={`Where ${f.label} goes in OrderBeat`}
                          className={input}
                          value={f.target}
                          disabled={busy !== ""}
                          onChange={(e) => void send(f.id, `/v1/tally/fields/${f.id}`, "PUT", { target: e.target.value }, `${f.label} saved.`)}
                        >
                          <option value="">New extra field</option>
                          {data.targets[entity].map((t) => <option key={t.key} value={t.key}>OrderBeat&apos;s {t.label}</option>)}
                        </select>
                      )}
                      <select
                        aria-label={`Sync ${f.label}`}
                        className={`${input} w-32 ${f.mode === "OFF" ? "text-slate-500" : "font-semibold text-slate-900"}`}
                        value={f.mode}
                        disabled={busy !== ""}
                        onChange={(e) => void chooseMode(f, e.target.value as Mode)}
                      >
                        {f.modes.map((m) => <option key={m} value={m}>{MODE_LABEL[m]}</option>)}
                      </select>
                    </div>
                    {f.custom && f.target === "" && f.mode !== "OFF" && (
                      <>
                        <RenameField key={f.label} label={f.label} onSave={(label) => send(f.id, `/v1/tally/fields/${f.id}`, "PUT", { label }, `Renamed to ${label}.`)} />
                        <FieldType key={`${f.kind}|${f.options.join("|")}|${f.required}`} field={f} busy={busy !== ""}
                          onSave={(change) => send(f.id, `/v1/tally/fields/${f.id}`, "PUT", change, `${f.label} saved.`)} />
                      </>
                    )}
                    {confirm?.field.id === f.id && (
                      <div role="alertdialog" aria-label={`Let OrderBeat change ${f.label} in Tally`} className="mt-3 rounded-xl border border-amber-300 bg-amber-50 p-3 text-xs text-amber-950">
                        <p className="font-semibold">Let OrderBeat change {f.label} in Tally?</p>
                        {confirm.diff.total === 0 ? (
                          <p className="mt-1">OrderBeat and Tally agree wherever both have a value.</p>
                        ) : (
                          <>
                            <p className="mt-1">
                              {confirm.diff.total} record{confirm.diff.total === 1 ? " differs" : "s differ"} from what OrderBeat last saw in Tally:
                            </p>
                            <ul className="mt-1 list-disc pl-5">
                              {confirm.diff.items.map((d) => (
                                <li key={d.name}>{d.name}: OrderBeat {d.orderbeat}, Tally {d.tally || "unknown or blank"}</li>
                              ))}
                            </ul>
                          </>
                        )}
                        <p className="mt-1">
                          {f.custom
                            ? "Existing Tally values stay as they are. From now on, a change made in OrderBeat goes to Tally."
                            : "When a customer is next edited in OrderBeat, its value here replaces the one in Tally."}
                        </p>
                        <div className="mt-2 flex gap-2">
                          <button type="button" className={btn} onClick={() => { const c = confirm; setConfirm(null); void setMode(c.field, c.mode); }}>Turn on</button>
                          <button type="button" className={btnOutline} onClick={() => setConfirm(null)}>Cancel</button>
                        </div>
                      </div>
                    )}
                  </li>
                ))}
              </ul>
            </Section>
          ))}
          <p className="text-xs text-slate-500">
            From Tally: Tally&apos;s value replaces OrderBeat&apos;s wherever Tally has one. Off: syncing stops and extra fields are hidden; values stay saved on both sides.
          </p>
        </div>
      )}
    </AppShell>
  );
}

/** Type, choices and "required" of a field kept in OrderBeat. */
function FieldType({ field, busy, onSave }: { field: TallyField; busy: boolean; onSave: (change: Record<string, unknown>) => Promise<boolean> }) {
  const [kind, setKind] = useState<Kind>(field.kind);
  const [options, setOptions] = useState(field.options.join(", "));
  const list = () => options.split(",").map((o) => o.trim()).filter(Boolean);
  return (
    <div className="mt-2 flex flex-wrap items-end gap-3 text-xs">
      <label className="flex flex-col gap-1 font-semibold text-slate-700">
        Type
        <select
          className={`${input} w-36`}
          value={kind}
          disabled={busy}
          onChange={(e) => {
            const k = e.target.value as Kind;
            setKind(k);
            if (k !== "LIST") void onSave({ kind: k });
          }}
        >
          {(Object.keys(KIND_LABEL) as Kind[]).map((k) => <option key={k} value={k}>{KIND_LABEL[k]}</option>)}
        </select>
      </label>
      {kind === "LIST" && (
        <>
          <label className="flex min-w-48 flex-1 flex-col gap-1 font-semibold text-slate-700">
            Choices, separated by commas
            <input className={input} value={options} maxLength={1000} onChange={(e) => setOptions(e.target.value)} />
          </label>
          <button type="button" className={btnOutline} disabled={busy || list().length === 0} onClick={() => void onSave({ kind, options: list() })}>
            Save choices
          </button>
        </>
      )}
      <label className="flex items-center gap-2 pb-2 font-semibold text-slate-700">
        <input type="checkbox" checked={field.required} disabled={busy} onChange={(e) => void onSave({ required: e.target.checked })} />
        Required when editing in OrderBeat
      </label>
    </div>
  );
}

function AddField({ onAdd }: { onAdd: (entity: Entity, name: string) => Promise<boolean> }) {
  const [entity, setEntity] = useState<Entity>("ITEM");
  const [name, setName] = useState("");
  return (
    <form
      className="flex flex-wrap items-center gap-2"
      onSubmit={async (e) => {
        e.preventDefault();
        if (name.trim() && (await onAdd(entity, name.trim()))) setName("");
      }}
    >
      <span className="text-xs text-slate-600">Or add one by its TDL name:</span>
      <select aria-label="Field is on" className={input} value={entity} onChange={(e) => setEntity(e.target.value as Entity)}>
        <option value="ITEM">Items</option>
        <option value="CUSTOMER">Customers</option>
      </select>
      <input aria-label="Name in Tally" className={input} value={name} onChange={(e) => setName(e.target.value)} placeholder="e.g. PrintedPrice" maxLength={60} />
      <button type="submit" className={btnOutline} disabled={!name.trim()}>Add</button>
    </form>
  );
}

function RenameField({ label, onSave }: { label: string; onSave: (v: string) => Promise<boolean> }) {
  const [v, setV] = useState(label);
  return (
    <form
      className="mt-2 flex flex-wrap items-center gap-2 text-xs text-slate-600"
      onSubmit={(e) => {
        e.preventDefault();
        void onSave(v.trim());
      }}
    >
      Shown in OrderBeat as
      <input aria-label={`Name shown for ${label}`} className={input} value={v} onChange={(e) => setV(e.target.value)} maxLength={60} />
      {v.trim() && v.trim() !== label && <button type="submit" className={btnOutline}>Rename</button>}
    </form>
  );
}
