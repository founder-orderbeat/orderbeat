import { redirect } from "next/navigation";

// The old combined page is now Orders, Payments, Customers and Items.
export default function OpsDirectoryPage() {
  redirect("/ops/orders");
}
