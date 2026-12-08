"use client";

import { useEffect, useState } from "react";
import { MapPin, BarChart3, Pin, Trash2, ArrowUp, ArrowDown, X } from "lucide-react";
import { apiFetch, fmtINR, Party } from "@/lib/api";
import { RouteItem } from "./TeamAndFleetTab";

export interface TerritoryItem {
  id: string;
  city_name: string;
  area_name: string;
  assigned_rep_id: string;
  default_van_label: string;
}

interface RouteStop {
  party_id: string;
  name: string;
  area_name: string;
  days_since_order: number;
  open_due: number;
  priority_score: number;
}

interface AnalyticsSummary {
  committed_order_total: number;
  receipt_total: number;
  open_due_total: number;
  open_conflicts: number;
  dlq_count: number;
  committed_vouchers: number;
  draft_or_pending: number;
}

interface PinnedCard {
  id: string;
  title: string;
  chart_type: string;
  summary_text: string;
}

export function RoutesTab({
  token,
  routes,
  territories,
  parties = [],
  onRefresh,
  onToast,
}: {
  token: string;
  routes: RouteItem[];
  territories: TerritoryItem[];
  parties?: Party[];
  onRefresh: () => void;
  onToast: (m: string) => void;
}) {
  const [city, setCity] = useState("");
  const [newArea, setNewArea] = useState("");
  const [objective, setObjective] = useState<"RECENCY" | "HIGH_DUE">("RECENCY");
  const [stops, setStops] = useState<RouteStop[]>([]);
  const [routeId, setRouteId] = useState(routes[0]?.id || "");

  useEffect(() => {
    if (!routeId && routes[0]?.id) {
      setRouteId(routes[0].id);
    }
  }, [routeId, routes]);

  const cities = Array.from(
    new Set([
      ...territories.map((t) => t.city_name),
      ...parties.map((p) => p.city_name).filter(Boolean),
    ])
  );
  // Start on the first city the company has; no fixed cities.
  useEffect(() => {
    if (!city && cities.length > 0) setCity(cities[0]);
  }, [city, cities]);
  const cityAreas = territories.filter((t) => t.city_name === city);
  const cityParties = parties.filter((p) => p.city_name === city);
  const areaNames = Array.from(
    new Set([
      ...cityAreas.map((a) => a.area_name),
      ...cityParties.map((p) => p.area_name).filter(Boolean),
    ])
  );

  // Geo-plot bounds for SVG map
  const geoParties = cityParties.filter(
    (p) => typeof p.geo_lat === "number" && typeof p.geo_lng === "number" && p.geo_lat !== 0 && p.geo_lng !== 0
  );
  const lats = geoParties.map((p) => p.geo_lat as number);
  const lngs = geoParties.map((p) => p.geo_lng as number);
  const minLat = lats.length ? Math.min(...lats) : 12.9;
  const maxLat = lats.length ? Math.max(...lats) : 13.0;
  const minLng = lngs.length ? Math.min(...lngs) : 77.5;
  const maxLng = lngs.length ? Math.max(...lngs) : 77.7;
  const latSpan = Math.max(maxLat - minLat, 0.008);
  const lngSpan = Math.max(maxLng - minLng, 0.008);

  const projectPoint = (lat: number, lng: number) => {
    const x = 40 + ((lng - minLng) / lngSpan) * 320;
    const y = 175 - ((lat - minLat) / latSpan) * 140;
    return { x, y };
  };

  const stopOrderMap = new Map(stops.map((s, idx) => [s.party_id, idx + 1]));
  const orderedGeoPoints = stops
    .map((s) => geoParties.find((p) => p.id === s.party_id))
    .filter((p): p is Party => Boolean(p))
    .map((p) => projectPoint(p.geo_lat as number, p.geo_lng as number));

  async function addTerritoryNode(e: React.FormEvent) {
    e.preventDefault();
    if (!newArea.trim()) return;
    // "City / Area" adds a new city; otherwise the area goes under the selected city.
    const [c, a] = newArea.includes("/") ? newArea.split("/").map((x) => x.trim()) : [city, newArea.trim()];
    if (!c || !a) {
      onToast("Enter it as City / Area, e.g. Pune / Kothrud");
      return;
    }
    try {
      await apiFetch(
        "/v1/territories",
        { method: "POST", body: JSON.stringify({ city_name: c, area_name: a }) },
        token
      );
      setNewArea("");
      setCity(c);
      onToast(`Added ${c} -> ${a} to territories.`);
      onRefresh();
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Add territory failed");
    }
  }

  async function optimize() {
    try {
      const res = await apiFetch<{ stops: RouteStop[] }>(
        "/v1/routes/optimize",
        { method: "POST", body: JSON.stringify({ city_name: city, objective }) },
        token
      );
      setStops(res.stops || []);
      onToast(`Optimized ${res.stops?.length || 0} stops by ${objective}.`);
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Optimize failed");
    }
  }

  function moveStop(idx: number, dir: -1 | 1) {
    const nextIdx = idx + dir;
    if (nextIdx < 0 || nextIdx >= stops.length) return;
    const copy = [...stops];
    [copy[idx], copy[nextIdx]] = [copy[nextIdx], copy[idx]];
    setStops(copy);
  }

  async function pushToMobile() {
    const targetId = routeId || routes[0]?.id;
    if (!targetId || stops.length === 0) {
      onToast("Select/create a route and optimize stops first.");
      return;
    }
    try {
      await apiFetch(
        `/v1/routes/${targetId}/stops`,
        {
          method: "PUT",
          body: JSON.stringify({
            stops: stops.map((s, idx) => ({
              party_id: s.party_id,
              stop_sequence: idx + 1,
              priority_score: s.priority_score,
            })),
          }),
        },
        token
      );
      onToast(`Saved ${stops.length} stops & pushed to Field Mobile App.`);
      onRefresh();
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Save stops failed");
    }
  }

  return (
    <div className="space-y-4">
      <div className="rounded-xl border border-slate-200 bg-slate-50 p-4 text-xs">
        <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2 text-sm font-bold text-brand-navy">
            <MapPin className="h-4 w-4 text-teal-700" /> Territories (city &rarr; area &rarr; shops)
          </div>
          <form onSubmit={addTerritoryNode} className="flex gap-2">
            <input
              value={newArea}
              onChange={(e) => setNewArea(e.target.value)}
              placeholder={city ? `+ New area in ${city}` : "+ City / Area (e.g. Pune / Kothrud)"}
              className="w-48 rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 sm:w-56"
            />
            <button type="submit" className="rounded-lg bg-brand-navy px-3 py-1.5 font-semibold text-white">
              + Add Node
            </button>
          </form>
        </div>

        <div className="flex flex-wrap gap-2">
          {cities.length === 0 && (
            <p className="text-slate-500">No cities yet. They appear here from your customers' addresses, or add one above as City / Area.</p>
          )}
          {cities.map((c) => {
            const count = parties.filter((p) => p.city_name === c).length;
            return (
              <button
                key={c}
                onClick={() => setCity(c)}
                className={`rounded-lg px-3 py-1.5 font-semibold transition ${
                  city === c ? "bg-teal-700 text-white" : "border border-slate-300 bg-white text-slate-700 hover:bg-slate-100"
                }`}
              >
                {c} {count > 0 ? `(${count})` : ""}
              </button>
            );
          })}
        </div>

        <div className="mt-4 grid gap-4 lg:grid-cols-5">
          {/* Interactive City -> Area -> Stops Mind-Map Tree */}
          <div className="rounded-xl border border-slate-200 bg-white p-4 lg:col-span-3">
            <div className="mb-3 flex items-center justify-between">
              <span className="inline-flex items-center gap-1.5 rounded-lg bg-brand-navy px-3 py-1.5 font-bold text-white">
                {city}
              </span>
              <span className="text-xs text-slate-500">
                {areaNames.length} area(s) &middot; {cityParties.length} outlet(s)
              </span>
            </div>

            {areaNames.length === 0 ? (
              <div className="rounded-lg border border-dashed border-slate-300 bg-slate-50 p-4 text-center text-slate-500">
                No areas mapped in {city} yet. Use <strong>+ Add Node</strong> above to create an area.
              </div>
            ) : (
              <div className="space-y-3 border-l-2 border-teal-200 pl-4">
                {areaNames.map((areaName) => {
                  const ter = cityAreas.find((a) => a.area_name === areaName);
                  const areaOutlets = cityParties.filter((p) => p.area_name === areaName);
                  return (
                    <div key={areaName} className="relative rounded-xl border border-teal-200 bg-teal-50/40 p-3">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <div className="flex items-center gap-2 font-bold text-teal-900">
                          <span>{areaName}</span>
                          {ter?.default_van_label && (
                            <span className="rounded-full bg-white px-2 py-0.5 font-mono text-[12px] font-semibold text-teal-700 border border-teal-200">
                              {ter.default_van_label}
                            </span>
                          )}
                        </div>
                        <span className="font-mono text-xs text-teal-700">
                          {areaOutlets.length} stop(s)
                        </span>
                      </div>

                      {areaOutlets.length === 0 ? (
                        <div className="mt-2 text-xs text-slate-500">
                          No outlets assigned to {areaName} yet.
                        </div>
                      ) : (
                        <div className="mt-2.5 grid gap-2 border-l-2 border-teal-300 pl-3 sm:grid-cols-2">
                          {areaOutlets.map((p) => {
                            const seq = stopOrderMap.get(p.id);
                            return (
                              <div
                                key={p.id}
                                className="flex items-center justify-between gap-2 rounded-lg border border-slate-200 bg-white px-2.5 py-2"
                              >
                                <div className="min-w-0">
                                  <div className="truncate font-semibold text-brand-navy">{p.name}</div>
                                  <div className="font-mono text-[12px] text-slate-500">
                                    Recency: {p.days_since_order}d &middot; Due: {fmtINR(p.open_due)}
                                  </div>
                                </div>
                                {seq ? (
                                  <span className="shrink-0 rounded-full bg-teal-700 px-2 py-0.5 font-mono text-[12px] font-bold text-white">
                                    #{seq}
                                  </span>
                                ) : (
                                  <span className="shrink-0 rounded bg-slate-100 px-1.5 py-0.5 font-mono text-[12px] text-slate-500">
                                    150m
                                  </span>
                                )}
                              </div>
                            );
                          })}
                        </div>
                      )}
                    </div>
                  );
                })}
              </div>
            )}
          </div>

          {/* Geo Coordinate & Route Sequence Plot */}
          <div className="rounded-xl border border-slate-200 bg-white p-4 lg:col-span-2">
            <div className="mb-2 flex items-center justify-between">
              <div className="font-bold text-brand-navy">Outlet Geo &amp; Route Plot ({city})</div>
              <span className="font-mono text-[12px] text-slate-500">
                {geoParties.length} pinned
              </span>
            </div>
            {geoParties.length === 0 ? (
              <div className="flex h-48 items-center justify-center rounded-lg border border-dashed border-slate-200 bg-slate-50 text-center text-xs text-slate-500">
                No GPS coordinates for outlets in {city}.
              </div>
            ) : (
              <svg viewBox="0 0 400 210" className="h-48 w-full rounded-lg border border-slate-100 bg-slate-50">
                <line x1="20" y1="55" x2="380" y2="55" stroke="#e2e8f0" strokeDasharray="3 3" />
                <line x1="20" y1="105" x2="380" y2="105" stroke="#e2e8f0" strokeDasharray="3 3" />
                <line x1="20" y1="155" x2="380" y2="155" stroke="#e2e8f0" strokeDasharray="3 3" />
                <line x1="100" y1="15" x2="100" y2="195" stroke="#e2e8f0" strokeDasharray="3 3" />
                <line x1="200" y1="15" x2="200" y2="195" stroke="#e2e8f0" strokeDasharray="3 3" />
                <line x1="300" y1="15" x2="300" y2="195" stroke="#e2e8f0" strokeDasharray="3 3" />

                {orderedGeoPoints.length > 1 && (
                  <polyline
                    fill="none"
                    stroke="#0b6f53"
                    strokeWidth="2.5"
                    strokeDasharray="5 4"
                    points={orderedGeoPoints.map((pt) => `${pt.x},${pt.y}`).join(" ")}
                  />
                )}

                {geoParties.map((p) => {
                  const pt = projectPoint(p.geo_lat as number, p.geo_lng as number);
                  const seq = stopOrderMap.get(p.id);
                  return (
                    <g key={p.id}>
                      <circle
                        cx={pt.x}
                        cy={pt.y}
                        r={seq ? 9 : 7}
                        fill={seq ? "#0b6f53" : "#0f2744"}
                        stroke="#ffffff"
                        strokeWidth="2"
                      />
                      {seq && (
                        <text
                          x={pt.x}
                          y={pt.y + 3}
                          textAnchor="middle"
                          fontSize="9"
                          fontWeight="700"
                          fill="#ffffff"
                        >
                          {seq}
                        </text>
                      )}
                      <text
                        x={pt.x}
                        y={pt.y - 12}
                        textAnchor="middle"
                        fontSize="10"
                        fontWeight="600"
                        fill="#0f2744"
                      >
                        {p.name.length > 22 ? p.name.slice(0, 20) + "…" : p.name}
                      </text>
                    </g>
                  );
                })}
              </svg>
            )}
            <p className="mt-2 text-xs text-slate-500">
              Click <strong>Auto-Optimize Route</strong> below to sequence stops and trace the delivery path.
            </p>
          </div>
        </div>
      </div>

      <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-slate-200 bg-white p-3 text-xs">
        <select value={routeId || routes[0]?.id || ""} onChange={(e) => setRouteId(e.target.value)} className="rounded-lg border border-slate-300 px-2.5 py-1.5">
          {routes.length === 0 && <option value="">No route created</option>}
          {routes.map((rt) => <option key={rt.id} value={rt.id}>{rt.route_name}</option>)}
        </select>
        <div className="flex flex-wrap gap-2">
          <select value={objective} onChange={(e) => setObjective(e.target.value as "RECENCY" | "HIGH_DUE")} className="rounded-lg border border-slate-300 px-2.5 py-1.5">
            <option value="RECENCY">Order Recency + Due</option>
            <option value="HIGH_DUE">High Open Due First</option>
          </select>
          <button onClick={optimize} className="rounded-lg bg-brand-navy px-3 py-1.5 font-semibold text-white">Auto-Optimize Route</button>
          <button onClick={pushToMobile} className="rounded-lg bg-teal-700 px-3 py-1.5 font-semibold text-white">Save &amp; Push to Mobile</button>
        </div>
      </div>

      <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
        {stops.map((s, idx) => (
          <div key={s.party_id} className="rounded-xl border border-slate-200 bg-white p-3.5 text-xs shadow-xs">
            <div className="mb-1 flex items-center justify-between">
              <span className="rounded bg-teal-50 px-2 py-0.5 font-mono font-bold text-teal-700">Stop #{idx + 1}</span>
              <div className="flex gap-1">
                <button onClick={() => moveStop(idx, -1)} className="rounded border border-slate-200 p-0.5"><ArrowUp className="h-3 w-3" /></button>
                <button onClick={() => moveStop(idx, 1)} className="rounded border border-slate-200 p-0.5"><ArrowDown className="h-3 w-3" /></button>
                <button onClick={() => setStops(stops.filter((_, i) => i !== idx))} className="rounded border border-slate-200 p-0.5 text-rose-600"><X className="h-3 w-3" /></button>
              </div>
            </div>
            <div className="font-bold text-brand-navy">{s.name}</div>
            <div className="text-slate-500">{s.area_name}</div>
            <div className="mt-2 flex justify-between font-mono text-xs">
              <span>Recency: {s.days_since_order}d</span>
              <span className="text-amber-700">Due: {fmtINR(s.open_due)}</span>
            </div>
          </div>
        ))}
      </div>
    </div>
  );
}

const STUDIO_ROUTES: Record<string, { sales: number; collections: number; overdue: number }> = {
  "Indiranagar East": { sales: 920000, collections: 780000, overdue: 140000 },
  Koramangala: { sales: 840000, collections: 710000, overdue: 130000 },
  "Mysuru Zone": { sales: 540000, collections: 420000, overdue: 120000 },
};

export function AnalyticsTab({
  token,
  summary,
  pins,
  onRefresh,
  onToast,
}: {
  token: string;
  summary: AnalyticsSummary | null;
  pins: PinnedCard[];
  onRefresh: () => void;
  onToast: (m: string) => void;
}) {
  const [selectedRoutes, setSelectedRoutes] = useState<string[]>(["Indiranagar East", "Koramangala"]);
  const [metric, setMetric] = useState<"sales" | "collections" | "overdue">("sales");
  const [chartType, setChartType] = useState<"BAR" | "LINE" | "DONUT">("BAR");

  const series = selectedRoutes.map((r) => ({ label: r, value: STUDIO_ROUTES[r]?.[metric] || 0 }));
  const maxVal = Math.max(...series.map((s) => s.value), 1);

  async function pinStudioView() {
    const total = series.reduce((a, b) => a + b.value, 0);
    try {
      await apiFetch(
        "/v1/analytics/pins",
        {
          method: "POST",
          body: JSON.stringify({
            title: `${metric.toUpperCase()} (${selectedRoutes.join(" + ")})`,
            chart_type: chartType,
            summary_text: `Combined ${metric}: ${fmtINR(total)} across ${selectedRoutes.length} route(s)`,
          }),
        },
        token
      );
      onToast("Pinned Multi-Route chart to dashboard.");
      onRefresh();
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Pin failed");
    }
  }

  return (
    <div className="space-y-5">
      <div className="flex items-center justify-between">
        <div className="flex items-center gap-2 text-sm font-bold text-brand-navy">
          <BarChart3 className="h-4 w-4 text-teal-700" /> Multi-Route Analytics Studio &amp; Pinned Dashboard
        </div>
        <button onClick={pinStudioView} className="flex items-center gap-1 rounded-lg bg-teal-700 px-3 py-1.5 text-xs font-semibold text-white">
          <Pin className="h-3.5 w-3.5" /> Pin Current View to Dashboard
        </button>
      </div>

      {summary && (
        <div className="grid gap-3 sm:grid-cols-4">
          <div className="rounded-xl border border-slate-200 bg-white p-4">
            <div className="text-xs text-slate-500">Committed Orders</div>
            <div className="mt-1 font-mono text-xl font-bold text-brand-navy">{fmtINR(summary.committed_order_total)}</div>
            <div className="mt-1 text-xs text-slate-400">{summary.committed_vouchers} committed · {summary.draft_or_pending} draft excluded</div>
          </div>
          <div className="rounded-xl border border-slate-200 bg-white p-4">
            <div className="text-xs text-slate-500">Receipts Collected</div>
            <div className="mt-1 font-mono text-xl font-bold text-emerald-700">{fmtINR(summary.receipt_total)}</div>
          </div>
          <div className="rounded-xl border border-slate-200 bg-white p-4">
            <div className="text-xs text-slate-500">Open Receivables</div>
            <div className="mt-1 font-mono text-xl font-bold text-amber-700">{fmtINR(summary.open_due_total)}</div>
          </div>
          <div className="rounded-xl border border-slate-200 bg-white p-4">
            <div className="text-xs text-slate-500">Sync Attention</div>
            <div className="mt-1 font-mono text-xl font-bold text-rose-700">{summary.open_conflicts} mismatches · {summary.dlq_count} failed</div>
          </div>
        </div>
      )}

      <div className="rounded-xl border border-slate-200 bg-slate-50 p-4 text-xs">
        <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap gap-1.5">
            {Object.keys(STUDIO_ROUTES).map((r) => {
              const on = selectedRoutes.includes(r);
              return (
                <button
                  key={r}
                  onClick={() => setSelectedRoutes(on ? (selectedRoutes.length > 1 ? selectedRoutes.filter((x) => x !== r) : selectedRoutes) : [...selectedRoutes, r])}
                  className={`rounded-lg px-2.5 py-1 font-semibold ${on ? "bg-brand-navy text-white" : "border border-slate-300 bg-white text-slate-600"}`}
                >
                  {on ? "✓ " : "+ "}{r}
                </button>
              );
            })}
          </div>
          <div className="flex gap-2">
            <select value={metric} onChange={(e) => setMetric(e.target.value as typeof metric)} className="rounded-lg border border-slate-300 bg-white px-2.5 py-1">
              <option value="sales">Net Sales</option>
              <option value="collections">Collections</option>
              <option value="overdue">Overdue</option>
            </select>
            <select value={chartType} onChange={(e) => setChartType(e.target.value as typeof chartType)} className="rounded-lg border border-slate-300 bg-white px-2.5 py-1">
              <option value="BAR">SVG Bar</option>
              <option value="LINE">SVG Line</option>
              <option value="DONUT">SVG Donut</option>
            </select>
          </div>
        </div>

        <svg viewBox="0 0 460 120" className="h-32 w-full rounded-lg border border-slate-200 bg-white p-2">
          {chartType === "BAR" &&
            series.map((s, i) => {
              const h = Math.round((s.value / maxVal) * 75);
              const x = 40 + i * 130;
              return (
                <g key={s.label}>
                  <rect x={x} y={95 - h} width={60} height={h} rx={4} fill="#0b6f53" />
                  <text x={x} y={110} fontSize={10} fill="#475569">{s.label}</text>
                  <text x={x} y={90 - h} fontSize={10} fill="#0f2744">{fmtINR(s.value)}</text>
                </g>
              );
            })}
          {chartType === "LINE" && (
            <polyline
              fill="none"
              stroke="#0b6f53"
              strokeWidth={3}
              points={series.map((s, i) => `${60 + i * 140},${95 - Math.round((s.value / maxVal) * 70)}`).join(" ")}
            />
          )}
          {chartType === "DONUT" && (
            <g>
              <circle cx={90} cy={60} r={35} fill="none" stroke="#0b6f53" strokeWidth={16} strokeDasharray="140 220" />
              <circle cx={90} cy={60} r={35} fill="none" stroke="#0f2744" strokeWidth={16} strokeDasharray="80 220" strokeDashoffset={-140} />
              <text x={150} y={55} fontSize={11} fill="#0f2744">{series.map((s) => `${s.label}: ${fmtINR(s.value)}`).join(" | ")}</text>
            </g>
          )}
        </svg>
      </div>

      <div>
        <h3 className="mb-2 text-xs font-bold uppercase tracking-wide text-slate-500">Pinned Dashboard Cards ({pins.length})</h3>
        <div className="grid gap-3 sm:grid-cols-2">
          {pins.map((c) => (
            <div key={c.id} className="rounded-xl border border-slate-200 bg-white p-4 text-xs">
              <div className="mb-1 flex items-center justify-between">
                <strong className="text-brand-navy">{c.title}</strong>
                <div className="flex items-center gap-2">
                  <span className="rounded bg-teal-50 px-2 py-0.5 font-mono text-[12px] font-semibold text-teal-700">{c.chart_type}</span>
                  <button
                    onClick={async () => {
                      await apiFetch(`/v1/analytics/pins/${c.id}`, { method: "DELETE" }, token);
                      onToast("Unpinned card.");
                      onRefresh();
                    }}
                    className="text-slate-400 hover:text-rose-600"
                    title="Unpin"
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                  </button>
                </div>
              </div>
              <p className="font-mono text-slate-600">{c.summary_text}</p>
            </div>
          ))}
        </div>
      </div>
    </div>
  );
}
