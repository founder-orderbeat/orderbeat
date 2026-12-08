"use client";

import { DirectoryPage } from "@/components/ops/DirectoryPage";

export default function OpsItemsPage() {
  return <DirectoryPage title="Items" subtitle="Items with units, rates, GST, stock and batches" tabs={["items"]} />;
}
