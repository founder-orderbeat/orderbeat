"use client";

import { DirectoryPage } from "@/components/ops/DirectoryPage";

export default function OpsCustomersPage() {
  return <DirectoryPage title="Customers" subtitle="Your customers: dues, credit limits, last order and Tally status" tabs={["parties"]} />;
}
