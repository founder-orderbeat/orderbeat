"use client";

import { useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { Truck } from "lucide-react";
import { AppShell } from "@/components/AppShell";
import { LoadErrorBanner } from "@/components/LoadErrorBanner";
import { useAuth } from "@/lib/auth-context";
import { apiFetch } from "@/lib/api";

interface Van {
  id: string;
  van_label: string;
  vehicle_number: string;
  tally_godown_name: string;
  driver_user_id: string;
  status: string;
}

// Read-only view for delivery staff: the van they drive and the godown it loads
// from. Vans and routes are set up by admins and sales managers.
export default function MyVanPage() {
  const router = useRouter();
  const { session, loading } = useAuth();
  const [vans, setVans] = useState<Van[] | null>(null);
  const [error, setError] = useState("");

  const load = useCallback(async () => {
    if (!session) return;
    try {
      const res = await apiFetch<{ items: Van[] }>("/v1/vans", {}, session.access_token);
      setVans(res.items || []);
      setError("");
    } catch (e) {
      setError(e instanceof Error ? e.message : "Could not load vans");
    }
  }, [session]);

  useEffect(() => {
    if (!loading && !session) router.replace("/");
    else void load();
  }, [loading, session, router, load]);

  const mine = (vans || []).filter((v) => v.driver_user_id === session?.user_id);

  return (
    <AppShell title="My van" subtitle="The van you drive and where it loads from">
      <LoadErrorBanner message={error} onRetry={() => void load()} />
      {vans === null ? (
        <p className="text-sm text-slate-500">Loading…</p>
      ) : mine.length === 0 ? (
        <div className="rounded-2xl border border-slate-200 bg-white p-6 text-sm text-slate-600">
          No van is assigned to you yet. Your admin or sales manager assigns vans on the Routes page.
        </div>
      ) : (
        <div className="grid gap-4 sm:grid-cols-2">
          {mine.map((v) => (
            <div key={v.id} className="rounded-2xl border border-slate-200 bg-white p-5">
              <div className="flex items-center gap-2 text-base font-bold text-brand-navy">
                <Truck className="h-5 w-5 text-teal-700" /> {v.van_label}
              </div>
              <dl className="mt-3 grid grid-cols-2 gap-y-2 text-sm">
                <dt className="text-slate-500">Vehicle</dt>
                <dd className="font-semibold text-slate-800">{v.vehicle_number || "—"}</dd>
                <dt className="text-slate-500">Loads from</dt>
                <dd className="font-semibold text-slate-800">{v.tally_godown_name || "—"}</dd>
                <dt className="text-slate-500">Status</dt>
                <dd className="font-semibold text-slate-800">{v.status}</dd>
              </dl>
            </div>
          ))}
        </div>
      )}
      <p className="mt-6 text-sm text-slate-600">
        Today&apos;s drops are on the <Link href="/ops/orders" className="font-semibold text-teal-700 underline">Orders</Link> page.
      </p>
    </AppShell>
  );
}
