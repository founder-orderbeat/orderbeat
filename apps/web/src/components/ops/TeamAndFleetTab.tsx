"use client";

import { useEffect, useState } from "react";
import { Truck, Users, ArrowRightLeft } from "lucide-react";
import { apiFetch } from "@/lib/api";

export interface VanItem {
  id: string;
  van_label: string;
  vehicle_number: string;
  tally_godown_name: string;
  status: string;
}

export interface RouteItem {
  id: string;
  route_name: string;
  rep_user_id: string;
  rep_name: string;
  van_id: string;
  van_label: string;
  optimization_mode: string;
  stop_count: number;
}

export interface TeamUser {
  id: string;
  full_name: string;
  role: string;
  status: string;
}

export function TeamAndFleetTab({
  token,
  users,
  vans,
  routes,
  onRefresh,
  onToast,
}: {
  token: string;
  users: TeamUser[];
  vans: VanItem[];
  routes: RouteItem[];
  onRefresh: () => void;
  onToast: (m: string) => void;
}) {
  const [vanLabel, setVanLabel] = useState("");
  const [vehicleNum, setVehicleNum] = useState("");
  const [godownName, setGodownName] = useState("");

  const [routeName, setRouteName] = useState("");
  const [selRouteId, setSelRouteId] = useState(routes[0]?.id || "");
  const [selRepId, setSelRepId] = useState(users[0]?.id || "");
  const [selVanId, setSelVanId] = useState(vans[0]?.id || "");

  useEffect(() => {
    if (!selRouteId && routes[0]?.id) setSelRouteId(routes[0].id);
  }, [selRouteId, routes]);

  useEffect(() => {
    if (!selRepId && users[0]?.id) setSelRepId(users[0].id);
  }, [selRepId, users]);

  useEffect(() => {
    if (!selVanId && vans[0]?.id) setSelVanId(vans[0].id);
  }, [selVanId, vans]);

  async function addVan(e: React.FormEvent) {
    e.preventDefault();
    try {
      await apiFetch(
        "/v1/vans",
        {
          method: "POST",
          body: JSON.stringify({
            van_label: vanLabel,
            vehicle_number: vehicleNum,
            tally_godown_name: godownName,
          }),
        },
        token
      );
      setVanLabel("");
      setVehicleNum("");
      setGodownName("");
      onToast("Added delivery van & mapped Tally godown.");
      onRefresh();
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Failed to add van");
    }
  }

  async function addRoute(e: React.FormEvent) {
    e.preventDefault();
    try {
      await apiFetch(
        "/v1/routes",
        {
          method: "POST",
          body: JSON.stringify({
            route_name: routeName,
            rep_user_id: selRepId || users[0]?.id || "",
            van_id: selVanId || vans[0]?.id || "",
          }),
        },
        token
      );
      setRouteName("");
      onToast("Created planned route.");
      onRefresh();
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Failed to create route");
    }
  }

  async function reassignRoute(e: React.FormEvent) {
    e.preventDefault();
    const rId = selRouteId || routes[0]?.id;
    if (!rId) {
      onToast("Create a route first.");
      return;
    }
    try {
      await apiFetch(
        "/v1/routes/reassign",
        {
          method: "POST",
          body: JSON.stringify({
            route_id: rId,
            rep_user_id: selRepId || users[0]?.id || "",
            van_id: selVanId || vans[0]?.id || "",
          }),
        },
        token
      );
      onToast("Reassigned route & pushed update to Field Mobile.");
      onRefresh();
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Reassign failed");
    }
  }

  return (
    <div className="space-y-5 text-xs">
      <div className="grid gap-4 md:grid-cols-2">
        <form onSubmit={addVan} className="space-y-3 rounded-xl border border-slate-200 bg-slate-50 p-4">
          <div className="flex items-center gap-2 font-bold text-[#0f2744]">
            <Truck className="h-4 w-4 text-teal-700" /> Add Delivery Van &amp; Tally Godown
          </div>
          <div className="grid gap-2 sm:grid-cols-3">
            <input
              value={vanLabel}
              onChange={(e) => setVanLabel(e.target.value)}
              placeholder="Van 01"
              required
              className="rounded-lg border border-slate-300 bg-white px-2.5 py-1.5"
            />
            <input
              value={vehicleNum}
              onChange={(e) => setVehicleNum(e.target.value)}
              placeholder="KA-01-MG-4412"
              required
              className="rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 font-mono"
            />
            <input
              value={godownName}
              onChange={(e) => setGodownName(e.target.value)}
              placeholder="Van 01 Godown"
              className="rounded-lg border border-slate-300 bg-white px-2.5 py-1.5"
            />
          </div>
          <button type="submit" className="rounded-lg bg-[#0f2744] px-3 py-1.5 font-semibold text-white">
            + Save Van &amp; Map Godown
          </button>
        </form>

        <form onSubmit={addRoute} className="space-y-3 rounded-xl border border-slate-200 bg-slate-50 p-4">
          <div className="flex items-center gap-2 font-bold text-[#0f2744]">
            <Users className="h-4 w-4 text-teal-700" /> Create Beat Route
          </div>
          <div className="flex gap-2">
            <input
              value={routeName}
              onChange={(e) => setRouteName(e.target.value)}
              placeholder="e.g. Indiranagar Morning Beat"
              required
              className="flex-1 rounded-lg border border-slate-300 bg-white px-2.5 py-1.5"
            />
            <button type="submit" className="rounded-lg bg-teal-700 px-3 py-1.5 font-semibold text-white">
              + Create Route
            </button>
          </div>
        </form>
      </div>

      <form onSubmit={reassignRoute} className="grid gap-3 rounded-xl border border-teal-200 bg-teal-50/40 p-4 sm:grid-cols-4">
        <select
          value={selRouteId || routes[0]?.id || ""}
          onChange={(e) => setSelRouteId(e.target.value)}
          className="rounded-lg border border-slate-300 bg-white px-2.5 py-1.5"
        >
          {routes.length === 0 && <option value="">No routes yet</option>}
          {routes.map((rt) => (
            <option key={rt.id} value={rt.id}>
              {rt.route_name} ({rt.rep_name})
            </option>
          ))}
        </select>
        <select
          value={selRepId || users[0]?.id || ""}
          onChange={(e) => setSelRepId(e.target.value)}
          className="rounded-lg border border-slate-300 bg-white px-2.5 py-1.5"
        >
          {users.map((u) => (
            <option key={u.id} value={u.id}>
              {u.full_name} ({u.role})
            </option>
          ))}
        </select>
        <select
          value={selVanId || vans[0]?.id || ""}
          onChange={(e) => setSelVanId(e.target.value)}
          className="rounded-lg border border-slate-300 bg-white px-2.5 py-1.5"
        >
          <option value="">Keep Current Van</option>
          {vans.map((v) => (
            <option key={v.id} value={v.id}>
              {v.van_label} ({v.vehicle_number})
            </option>
          ))}
        </select>
        <button type="submit" className="inline-flex items-center justify-center gap-1 rounded-lg bg-[#0f2744] px-3 py-1.5 font-semibold text-white">
          <ArrowRightLeft className="h-3.5 w-3.5" /> Reassign &amp; Push
        </button>
      </form>

      <div className="grid gap-4 md:grid-cols-2">
        <div className="rounded-xl border border-slate-200 bg-white p-4">
          <h4 className="mb-2 font-bold text-[#0f2744]">Active Routes ({routes.length})</h4>
          <div className="space-y-2">
            {routes.map((rt) => (
              <div key={rt.id} className="flex justify-between rounded-lg border border-slate-100 bg-slate-50 p-2.5">
                <div>
                  <div className="font-semibold">{rt.route_name}</div>
                  <div className="text-[11px] text-slate-500">
                    Rep: {rt.rep_name} · Van: {rt.van_label}
                  </div>
                </div>
                <span className="font-mono text-[11px] text-teal-700">{rt.stop_count} {rt.stop_count === 1 ? "stop" : "stops"}</span>
              </div>
            ))}
          </div>
        </div>
        <div className="rounded-xl border border-slate-200 bg-white p-4">
          <h4 className="mb-2 font-bold text-[#0f2744]">Delivery Vans &amp; Tally Godowns ({vans.length})</h4>
          <div className="space-y-2">
            {vans.map((v) => (
              <div key={v.id} className="flex justify-between rounded-lg border border-slate-100 bg-slate-50 p-2.5">
                <div>
                  <div className="font-semibold">{v.van_label} · {v.vehicle_number}</div>
                  <div className="text-[11px] text-slate-500">Godown: {v.tally_godown_name}</div>
                </div>
                <span className="font-mono text-[11px] text-emerald-700">{v.status}</span>
              </div>
            ))}
          </div>
        </div>
      </div>
    </div>
  );
}
