"use client";

import { useEffect } from "react";
import { useRouter } from "next/navigation";
import { AppShell } from "@/components/AppShell";
import { OrderForm } from "@/components/ops/OrderForm";
import { useAuth } from "@/lib/auth-context";

const CAN_ORDER = ["ADMIN", "SALES_MGR", "ACCOUNTANT", "FIELD_REP"];

export default function NewOrderPage() {
  const router = useRouter();
  const { session, loading } = useAuth();
  const allowed = session && CAN_ORDER.includes(session.role);

  useEffect(() => {
    if (loading) return;
    if (!session) router.replace("/");
    else if (!allowed) router.replace("/ops/orders");
  }, [loading, session, allowed, router]);

  return (
    <AppShell title="New order" subtitle="Choose the customer, add items and place the order">
      {session && allowed && (
        <OrderForm
          token={session.access_token}
          onCancel={() => router.push("/ops/orders")}
          onDone={(msg) => {
            sessionStorage.setItem("orderbeat_flash", msg);
            router.push("/ops/orders");
          }}
        />
      )}
    </AppShell>
  );
}
