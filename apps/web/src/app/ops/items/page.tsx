"use client";

import { DirectoryPage } from "@/components/ops/DirectoryPage";
import { PriceListSection } from "@/components/field/V1Sections";
import { StockingSection } from "@/components/field/V3Sections";

const ANALYSTS = ["ADMIN", "SALES_MGR", "ACCOUNTANT"];

export default function OpsItemsPage() {
  return (
    <DirectoryPage
      title="Items"
      subtitle="Items with units, rates, GST, stock, price lists and stocking advice"
      tabs={["items"]}
      extras={(p) =>
        ANALYSTS.includes(p.role) && (
          <>
            <PriceListSection {...p} />
            <StockingSection {...p} />
          </>
        )
      }
    />
  );
}
