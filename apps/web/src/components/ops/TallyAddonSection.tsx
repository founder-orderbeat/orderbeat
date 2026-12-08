"use client";

import { useCallback, useEffect, useState } from "react";
import { apiFetch, API_BASE_URL } from "@/lib/api";
import { Section, Table, btn, btnOutline, input } from "@/components/field/common";

// Tally add-on (.tcp) sync: connection details, settings the add-on pulls,
// and every run with each record's result. Server: backend/internal/httpapi/tdl_sync.go

type AddonSettings = {
  auto_sync: boolean;
  interval_minutes: number;
  push_to_tally: boolean;
  pull_from_tally: boolean;
  order_voucher_type: string;
  receipt_voucher_type: string;
  updated_at?: string;
};

type AddonClient = {
  tdl_version: string;
  tally_company: string;
  last_alter_id: number;
  blocked_reason: string;
  required_version: string;
  last_seen_at: string;
};

type AddonRun = {
  id: string;
  trigger: string;
  tdl_version: string;
  status: string;
  ok_count: number;
  failed_count: number;
  inbound_count: number;
  message: string;
  started_at: string;
  finished_at: string;
};

type AddonEvent = { kind: string; ref: string; name: string; status: string; error: string; at: string };

type Overview = { client: AddonClient | null; settings: AddonSettings; latest_version: string; runs: AddonRun[] };

const statusTone: Record<string, string> = {
  OK: "bg-emerald-50 text-emerald-700",
  PARTIAL: "bg-amber-50 text-amber-700",
  FAILED: "bg-rose-50 text-rose-700",
  RUNNING: "bg-sky-50 text-sky-700",
  ABANDONED: "bg-slate-100 text-slate-600",
  SYNCED: "bg-emerald-50 text-emerald-700",
  SKIPPED: "bg-slate-100 text-slate-600",
};

function Pill({ s }: { s: string }) {
  return <span className={`rounded-full px-2 py-0.5 text-[11px] font-semibold ${statusTone[s] || "bg-slate-100 text-slate-600"}`}>{s}</span>;
}

function when(ts: string) {
  if (!ts) return "—";
  const d = new Date(ts.replace(" ", "T"));
  return isNaN(d.getTime()) ? ts : d.toLocaleString();
}

function minutesAgo(ts: string) {
  const d = new Date(ts.replace(" ", "T"));
  if (isNaN(d.getTime())) return Infinity;
  return (Date.now() - d.getTime()) / 60000;
}

export function TallyAddonSection({ token, workspaceCode, onToast }: { token: string; workspaceCode: string; onToast: (m: string) => void }) {
  const [data, setData] = useState<Overview | null>(null);
  const [form, setForm] = useState<AddonSettings | null>(null);
  const [saving, setSaving] = useState(false);
  const [openRun, setOpenRun] = useState<string>("");
  const [events, setEvents] = useState<AddonEvent[]>([]);
  const [error, setError] = useState("");

  const load = useCallback(async () => {
    try {
      const o = await apiFetch<Overview>("/v1/tdl/overview", {}, token);
      setData(o);
      setForm((cur) => cur ?? o.settings);
      setError("");
    } catch (e) {
      setError(e instanceof Error ? e.message : "Could not load the Tally add-on status");
    }
  }, [token]);

  useEffect(() => {
    void load();
    const t = setInterval(() => void load(), 30000);
    return () => clearInterval(t);
  }, [load]);

  const showRun = async (id: string) => {
    if (openRun === id) {
      setOpenRun("");
      return;
    }
    setOpenRun(id);
    setEvents([]);
    try {
      const r = await apiFetch<{ events: AddonEvent[] }>(`/v1/tdl/runs/${id}/events`, {}, token);
      setEvents(r.events || []);
    } catch (e) {
      onToast(e instanceof Error ? e.message : "Could not load that run");
    }
  };

  const save = async () => {
    if (!form) return;
    setSaving(true);
    try {
      await apiFetch("/v1/tdl/settings", { method: "PUT", body: JSON.stringify(form) }, token);
      onToast("Saved. Tally picks this up within a minute.");
      await load();
    } catch (e) {
      onToast(e instanceof Error ? e.message : "Could not save");
    } finally {
      setSaving(false);
    }
  };

  const client = data?.client;
  const online = client ? minutesAgo(client.last_seen_at) < 3 : false;

  return (
    <div className="space-y-4">
      <Section
        title="Tally add-on (.tcp)"
        hint="For Tally hosted in the cloud: the add-on runs inside Tally and syncs with OrderBeat over HTTPS, without the LAN agent."
        actions={
          <button className={btnOutline} onClick={() => void load()}>
            Refresh
          </button>
        }
      >
        {error && <p className="rounded-lg bg-rose-50 px-3 py-2 text-xs text-rose-700">{error}</p>}
        {client?.blocked_reason && (
          <p className="rounded-lg border border-rose-200 bg-rose-50 px-3 py-2 text-xs font-semibold text-rose-700">
            Sync is paused in Tally: {client.blocked_reason}
          </p>
        )}
        <div className="grid gap-3 text-xs sm:grid-cols-2 lg:grid-cols-4">
          <div>
            <p className="text-slate-500">Status</p>
            <p className="font-semibold">
              {!client ? "Not connected yet" : online ? "Online" : `Last seen ${when(client.last_seen_at)}`}
            </p>
          </div>
          <div>
            <p className="text-slate-500">Tally company</p>
            <p className="font-semibold">{client?.tally_company || "—"}</p>
          </div>
          <div>
            <p className="text-slate-500">Installed add-on</p>
            <p className="font-semibold">{client?.tdl_version ? `v${client.tdl_version}` : "—"}</p>
          </div>
          <div>
            <p className="text-slate-500">Latest assigned</p>
            <p className="font-semibold">{data?.latest_version ? `v${data.latest_version}` : "None assigned"}</p>
          </div>
        </div>
        <div className="rounded-xl bg-slate-50 p-3 text-xs text-slate-600">
          <p className="mb-1 font-semibold text-slate-700">To connect a Tally company</p>
          <p>
            In Tally: Gateway of Tally → OrderBeat → OrderBeat Settings (Alt+S), and enter
          </p>
          <ul className="mt-1 list-disc pl-5">
            <li>
              OrderBeat URL: <code className="rounded bg-white px-1">{API_BASE_URL}</code>
            </li>
            <li>
              Workspace code: <code className="rounded bg-white px-1">{workspaceCode}</code>
            </li>
            <li>Agent token: Admin → Companies & FY → Generate Agent Key</li>
          </ul>
        </div>
      </Section>

      {form && (
        <Section title="What the add-on does" hint="Tally checks these every minute and applies changes straight away.">
          <div className="grid gap-3 text-xs sm:grid-cols-2">
            <label className="flex items-center gap-2">
              <input type="checkbox" checked={form.auto_sync} onChange={(e) => setForm({ ...form, auto_sync: e.target.checked })} />
              Sync automatically every
              <input
                className={`${input} w-16`}
                type="number"
                min={1}
                max={1440}
                value={form.interval_minutes}
                onChange={(e) => setForm({ ...form, interval_minutes: Number(e.target.value) || 1 })}
              />
              minutes
            </label>
            <div className="flex flex-wrap gap-4">
              <label className="flex items-center gap-2">
                <input type="checkbox" checked={form.push_to_tally} onChange={(e) => setForm({ ...form, push_to_tally: e.target.checked })} />
                Send OrderBeat changes to Tally
              </label>
              <label className="flex items-center gap-2">
                <input type="checkbox" checked={form.pull_from_tally} onChange={(e) => setForm({ ...form, pull_from_tally: e.target.checked })} />
                Read Tally changes into OrderBeat
              </label>
            </div>
            <label className="flex items-center gap-2">
              Orders go into Tally as
              <input className={input} value={form.order_voucher_type} onChange={(e) => setForm({ ...form, order_voucher_type: e.target.value })} />
            </label>
            <label className="flex items-center gap-2">
              Receipts go into Tally as
              <input className={input} value={form.receipt_voucher_type} onChange={(e) => setForm({ ...form, receipt_voucher_type: e.target.value })} />
            </label>
          </div>
          <div className="flex items-center gap-3">
            <button className={btn} disabled={saving} onClick={() => void save()}>
              {saving ? "Saving…" : "Save"}
            </button>
            <p className="text-xs text-slate-500">Ledger names and groups to include come from the Tally mapping settings above.</p>
          </div>
        </Section>
      )}

      <Section title="Sync runs" hint="Each run and what Tally said about every record. Click a run to see its records.">
        <Table
          head={["Started", "How", "Add-on", "Result", "To Tally", "From Tally", "Failed", "Note"]}
          empty="No runs yet. They appear once the add-on syncs."
          rows={(data?.runs || []).map((r) => [
            <button key="b" className="text-left font-semibold text-[#0f2744] underline-offset-2 hover:underline" onClick={() => void showRun(r.id)}>
              {when(r.started_at)}
            </button>,
            r.trigger === "MANUAL" ? "Sync Now" : "Automatic",
            r.tdl_version ? `v${r.tdl_version}` : "—",
            <Pill key="p" s={r.status} />,
            r.ok_count,
            r.inbound_count,
            r.failed_count,
            r.message,
          ])}
        />
        {openRun && (
          <Table
            head={["Time", "Record", "Name", "Result", "Tally said"]}
            empty="Nothing was sent in this run."
            rows={events.map((e) => [when(e.at), e.kind.replace("_", " ").toLowerCase(), e.name || e.ref, <Pill key="p" s={e.status} />, e.error || "—"])}
          />
        )}
      </Section>
    </div>
  );
}
