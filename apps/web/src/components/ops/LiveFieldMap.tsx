"use client";

import { useEffect, useRef, useState } from "react";
import "leaflet/dist/leaflet.css";

export interface MapRepPin {
  user_id: string;
  full_name: string;
  role: string;
  city_name: string;
  area_name: string;
  status: string;
  lat: number | null;
  lng: number | null;
  last_ping_at: string;
  gps_enabled: boolean;
  mock_location_detected: boolean;
  battery_pct: number | null;
  app_version: string;
  compliance_issue: string;
}

export interface MapOutletPin {
  id: string;
  name: string;
  city_name: string;
  area_name: string;
  open_due: number;
  lat: number | null;
  lng: number | null;
  visited_today: boolean;
}

export interface MapTrailPoint {
  user_id: string;
  rep_name: string;
  party_name: string;
  outcome: string;
  lat: number;
  lng: number;
  visited_at: string;
}

/** Names come from people and Tally; popups take HTML, so escape them. */
const esc = (v: string) =>
  (v || "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c] as string);

export function LiveFieldMap({
  reps,
  outlets,
  trail,
}: {
  reps: MapRepPin[];
  outlets: MapOutletPin[];
  trail: MapTrailPoint[];
}) {
  const containerRef = useRef<HTMLDivElement | null>(null);
  // The map, once Leaflet has loaded. It is made once and kept: a refresh only
  // redraws the pins, so it keeps the place and zoom the person chose.
  const [live, setLive] = useState<{ L: any; map: any; pins: any } | null>(null);
  const fitted = useRef(false);
  const [showReps, setShowReps] = useState(true);
  const [showOutlets, setShowOutlets] = useState(true);
  const [showGeofence, setShowGeofence] = useState(true);
  const [showTrail, setShowTrail] = useState(true);

  useEffect(() => {
    let cancelled = false;
    let map: any = null;
    void import("leaflet").then(({ default: L }) => {
      if (cancelled || !containerRef.current) return;
      map = L.map(containerRef.current).setView([12.9716, 77.5946], 12);
      L.tileLayer("https://{s}.tile.openstreetmap.org/{z}/{x}/{y}.png", {
        attribution: "&copy; OpenStreetMap contributors",
        maxZoom: 19,
      }).addTo(map);
      fitted.current = false;
      setLive({ L, map, pins: L.layerGroup().addTo(map) });
    });
    return () => {
      cancelled = true;
      setLive(null);
      if (map) {
        map.remove();
        // Leaflet does not cancel a zoom animation when a map is removed. Its
        // timer would then fail on the missing map ("_leaflet_pos").
        map._animatingZoom = false;
      }
    };
  }, []);

  useEffect(() => {
    if (!live) return;
    const { L, map, pins } = live;
    pins.clearLayers();

    const bounds: [number, number][] = [];

    if (showOutlets) {
      for (const o of outlets) {
        if (o.lat == null || o.lng == null) continue;
        bounds.push([o.lat, o.lng]);
        const color = o.visited_today ? "#10b981" : "#64748b";
        L.circleMarker([o.lat, o.lng], {
          radius: 6,
          color,
          fillColor: color,
          fillOpacity: 0.85,
          weight: 2,
        })
          .bindPopup(
            `<strong>${esc(o.name)}</strong><br/>${esc(o.area_name)}, ${esc(o.city_name)}<br/>Status: ${
              o.visited_today ? "Visited Today" : "Pending Visit"
            }<br/>Open Due: ₹${Number(o.open_due || 0).toLocaleString("en-IN")}`
          )
          .addTo(pins);

        if (showGeofence) {
          L.circle([o.lat, o.lng], {
            radius: 150,
            color: "#0b6f53",
            fillColor: "#11a57b",
            fillOpacity: 0.08,
            weight: 1,
            dashArray: "4 4",
          }).addTo(pins);
        }
      }
    }

    if (showTrail && trail.length > 1) {
      const byRep = new Map<string, [number, number][]>();
      for (const pt of trail) {
        bounds.push([pt.lat, pt.lng]);
        const arr = byRep.get(pt.user_id) || [];
        arr.push([pt.lat, pt.lng]);
        byRep.set(pt.user_id, arr);
      }
      for (const pts of byRep.values()) {
        if (pts.length > 1) {
          L.polyline(pts, {
            color: "#2563eb",
            weight: 3,
            opacity: 0.75,
            dashArray: "6 6",
          }).addTo(pins);
        }
      }
    }

    if (showReps) {
      for (const r of reps) {
        if (r.lat == null || r.lng == null) continue;
        bounds.push([r.lat, r.lng]);
        const hasIssue = Boolean(r.compliance_issue || !r.gps_enabled || r.mock_location_detected);
        const color = hasIssue ? "#dc2626" : r.status === "SHIFT_ACTIVE" ? "#0f2744" : "#64748b";
        L.circleMarker([r.lat, r.lng], {
          radius: 9,
          color: "#ffffff",
          fillColor: color,
          fillOpacity: 1,
          weight: 2.5,
        })
          .bindPopup(
            `<strong>${esc(r.full_name)}</strong> (${esc(r.role)})<br/>${esc(r.area_name)}, ${esc(r.city_name)}<br/>Shift: ${
              r.status
            }<br/>GPS: ${r.gps_enabled ? "ON" : "OFF"}${
              r.mock_location_detected ? " · MOCK DETECTED" : ""
            }${r.battery_pct != null ? ` · Battery ${r.battery_pct}%` : ""}`
          )
          .addTo(pins);
      }
    }

    // Zoom to the pins the first time there are any.
    if (bounds.length > 0 && !fitted.current) {
      fitted.current = true;
      map.fitBounds(bounds, { padding: [36, 36], maxZoom: 15, animate: false });
    }
  }, [live, reps, outlets, trail, showReps, showOutlets, showGeofence, showTrail]);

  const mappedReps = reps.filter((r) => r.lat != null && r.lng != null).length;
  const mappedOutlets = outlets.filter((o) => o.lat != null && o.lng != null).length;

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h3 className="text-base font-semibold text-slate-900">Live Field &amp; Outlet Map (OpenStreetMap)</h3>
          <p className="text-xs text-slate-500">
            Showing {mappedReps} rep pin(s), {mappedOutlets} outlet pin(s) with 150m geofence, and {trail.length} visit point(s) today.
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-3 text-xs text-slate-700">
          <label className="inline-flex items-center gap-1.5">
            <input type="checkbox" checked={showReps} onChange={(e) => setShowReps(e.target.checked)} />
            Reps &amp; Drivers
          </label>
          <label className="inline-flex items-center gap-1.5">
            <input type="checkbox" checked={showOutlets} onChange={(e) => setShowOutlets(e.target.checked)} />
            Outlets
          </label>
          <label className="inline-flex items-center gap-1.5">
            <input type="checkbox" checked={showGeofence} onChange={(e) => setShowGeofence(e.target.checked)} />
            150m Geofence
          </label>
          <label className="inline-flex items-center gap-1.5">
            <input type="checkbox" checked={showTrail} onChange={(e) => setShowTrail(e.target.checked)} />
            Visit Trail
          </label>
        </div>
      </div>

      <div
        ref={containerRef}
        className="isolate h-[380px] w-full overflow-hidden rounded-xl border border-slate-200 bg-slate-100"
      />
    </div>
  );
}
