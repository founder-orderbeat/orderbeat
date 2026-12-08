"use client";

import { DirectoryPage } from "@/components/ops/DirectoryPage";
import { OutletHealthSection } from "@/components/field/V2Sections";
import { DataQualitySection } from "@/components/field/V3Sections";

const ANALYSTS = ["ADMIN", "SALES_MGR", "ACCOUNTANT"];

export default function OpsCustomersPage() {
  return (
    <DirectoryPage
      title="Customers"
      subtitle="Your customers: dues, credit limits, last order, health and Tally status"
      tabs={["parties"]}
      extras={(p) =>
        ANALYSTS.includes(p.role) && (
          <>
            <OutletHealthSection {...p} />
            <DataQualitySection {...p} />
          </>
        )
      }
    />
  );
}
