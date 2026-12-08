"use client";

import { DirectoryPage } from "@/components/ops/DirectoryPage";

export default function OpsOrdersPage() {
  return <DirectoryPage title="Orders" subtitle="Orders and invoices: create orders, approve held ones, print and track them to Tally" tabs={["orders", "invoices"]} />;
}
