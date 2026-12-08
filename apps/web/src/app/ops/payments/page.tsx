"use client";

import { DirectoryPage } from "@/components/ops/DirectoryPage";

export default function OpsPaymentsPage() {
  return <DirectoryPage title="Payments" subtitle="Payments received and the invoices they pay off" tabs={["receipts"]} />;
}
