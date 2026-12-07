import type { Metadata } from "next";
import "./globals.css";

export const metadata: Metadata = {
  title: "OrderBeat — Tally-Native B2B Distribution, Field Sales & AI Operations",
  description:
    "Connect TallyPrime with field sales, 150m geofenced order capture, 72-hour offline mobile sync, FEFO batch allocation, Delivery POD, and AI operations.",
};

export default function RootLayout({ children }: { children: React.ReactNode }) {
  return (
    <html lang="en">
      <body className="min-h-screen antialiased">{children}</body>
    </html>
  );
}
