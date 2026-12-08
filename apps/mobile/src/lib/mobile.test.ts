import { describe, expect, it } from "vitest";
import { checkPerimeter } from "./geofence";
import { computeOrderPreview } from "./pricing";
import { MemoryWalStorage, WalQueue } from "./wal";

describe("Mobile Geofence Perimeter Gate", () => {
  it("allows inside 150m and blocks outside 150m", () => {
    const inside = checkPerimeter(12.978369, 77.640836, 12.9784, 77.64085, 150);
    expect(inside.allowed).toBe(true);
    expect(inside.reasonCode).toBe("GEOFENCE_INSIDE_PERIMETER");

    const outside = checkPerimeter(12.982, 77.640836, 12.978369, 77.640836, 150);
    expect(outside.allowed).toBe(false);
    expect(outside.distanceM).toBeGreaterThan(150);
    expect(outside.reasonCode).toBe("GEOFENCE_OUTSIDE_PERIMETER");
  });
});

describe("Mobile Deterministic Order Preview", () => {
  it("computes intra-state GST, B10G1 free box, and credit warning", () => {
    const res = computeOrderPreview({
      lines: [{ sku: "SKU-TEA-500", name: "Premium Tea 500g", boxes: 10, unitRate: 1200, gstRate: 18 }],
      slabs: [{ sku: "SKU-TEA-500", scheme_code: "B10G1-TEA", min_boxes: 10, free_boxes: 1 }],
      companyStateCode: "29",
      partyStateCode: "29",
      creditLimit: 50000,
      openDue: 40000,
    });
    expect(res.subtotal).toBe(12000);
    expect(res.cgst).toBe(1080);
    expect(res.sgst).toBe(1080);
    expect(res.igst).toBe(0);
    expect(res.grandTotal).toBe(14160);
    expect(res.freeBoxesTotal).toBe(1);
    expect(res.creditWarning).toBe(true);
  });
});

describe("Mobile 72h Offline WAL Queue", () => {
  it("queues offline mutations, enforces 72h TTL, and flushes idempotently", async () => {
    const storage = new MemoryWalStorage();
    const wal = new WalQueue(storage);
    const t0 = 1_700_000_000_000;

    await wal.enqueue({
      opType: "ORDER",
      endpoint: "/v1/orders",
      summary: "Order Tea x10",
      payload: { party_id: "p1", lines: [{ sku: "SKU-TEA-500", boxes: 10 }] },
      appSyncTxnId: "mob-test-1",
      nowMs: t0,
    });
    expect(await wal.pendingCount()).toBe(1);

    const seenHeaders: string[] = [];
    const mockFetch: typeof fetch = async (_url, init) => {
      const hdrs = (init?.headers || {}) as Record<string, string>;
      seenHeaders.push(hdrs["Idempotency-Key"] || "");
      return new Response(JSON.stringify({ voucher_number: "SO/1" }), { status: 201 });
    };

    const res = await wal.flush("http://127.0.0.1:8080", "tok", mockFetch, t0 + 1000);
    expect(res.synced).toBe(1);
    expect(res.remaining).toBe(0);
    expect(seenHeaders[0]).toBe("mob-test-1");
  });

  it("never deletes unsynced work, even after 72 hours offline", async () => {
    const storage = new MemoryWalStorage();
    const wal = new WalQueue(storage);
    const t0 = 1_700_000_000_000;

    await wal.enqueue({ opType: "VISIT", endpoint: "/v1/visits", summary: "Old visit", payload: {}, appSyncTxnId: "old-1", nowMs: t0 });
    const after73h = t0 + 73 * 60 * 60 * 1000;
    const offline: typeof fetch = async () => {
      throw new TypeError("Network request failed");
    };
    const res = await wal.flush("http://127.0.0.1:8080", "tok", offline, after73h);
    expect(res.remaining).toBe(1);
    expect((await wal.needsAttention(after73h)).map((e) => e.appSyncTxnId)).toEqual(["old-1"]);
  });

  it("cleans up synced history after 72 hours", async () => {
    const storage = new MemoryWalStorage();
    const wal = new WalQueue(storage);
    const t0 = 1_700_000_000_000;
    await wal.enqueue({ opType: "ORDER", endpoint: "/v1/orders", summary: "Done", payload: {}, appSyncTxnId: "done-1", nowMs: t0 });
    const ok: typeof fetch = async () => new Response("{}", { status: 201 });
    await wal.flush("http://127.0.0.1:8080", "tok", ok, t0 + 1000);
    expect((await wal.list()).length).toBe(1);
    await wal.flush("http://127.0.0.1:8080", "tok", ok, t0 + 73 * 60 * 60 * 1000);
    expect((await wal.list()).length).toBe(0);
  });

  it("refreshes an expired token once and keeps work queued if refresh fails", async () => {
    const t0 = 1_700_000_000_000;
    const seen: string[] = [];
    const server: typeof fetch = async (_url, init) => {
      const auth = ((init?.headers || {}) as Record<string, string>)["Authorization"];
      seen.push(auth);
      return new Response("{}", { status: auth === "Bearer fresh" ? 201 : 401 });
    };

    const ok = new WalQueue(new MemoryWalStorage());
    await ok.enqueue({ opType: "ORDER", endpoint: "/v1/orders", summary: "A", payload: {}, appSyncTxnId: "a", nowMs: t0 });
    const res = await ok.flush("http://x", { getToken: () => "stale", refresh: async () => "fresh" }, server, t0);
    expect(res.synced).toBe(1);
    expect(seen).toEqual(["Bearer stale", "Bearer fresh"]);

    const stuck = new WalQueue(new MemoryWalStorage());
    await stuck.enqueue({ opType: "ORDER", endpoint: "/v1/orders", summary: "B", payload: {}, appSyncTxnId: "b", nowMs: t0 });
    const res2 = await stuck.flush("http://x", { getToken: () => "stale", refresh: async () => null }, server, t0);
    expect(res2.authRequired).toBe(true);
    expect(res2.failed).toBe(0);
    expect(res2.remaining).toBe(1);
  });

  it("marks server-rejected items FAILED and lets the user retry them", async () => {
    const t0 = 1_700_000_000_000;
    const wal = new WalQueue(new MemoryWalStorage());
    await wal.enqueue({ opType: "ORDER", endpoint: "/v1/orders", summary: "Bad", payload: {}, appSyncTxnId: "bad", nowMs: t0 });
    const reject: typeof fetch = async () => new Response('{"error":"credit limit"}', { status: 422 });
    const res = await wal.flush("http://x", "tok", reject, t0);
    expect(res.failed).toBe(1);
    expect((await wal.needsAttention(t0)).length).toBe(1);
    await wal.retry("bad");
    expect(await wal.pendingCount()).toBe(1);
  });
});

describe("Order preview money", () => {
  it("splits odd-paise tax exactly and does not drift across many lines", () => {
    // ₹5.61 at 18% = ₹1.0098 -> ₹1.01 tax, split 0.51 + 0.50
    const one = computeOrderPreview({
      lines: [{ sku: "A", name: "A", boxes: 1, unitRate: 5.61, gstRate: 18 }],
      slabs: [], companyStateCode: "29", partyStateCode: "29", creditLimit: 0, openDue: 0,
    });
    expect(one.totalTax).toBe(1.01);
    expect(one.cgst + one.sgst).toBeCloseTo(one.totalTax, 10);
    expect(one.cgst).toBe(0.51);

    const many = computeOrderPreview({
      lines: Array.from({ length: 100 }, (_, i) => ({ sku: `S${i}`, name: "x", boxes: 3, unitRate: 0.1, gstRate: 5 })),
      slabs: [], companyStateCode: "29", partyStateCode: "27", creditLimit: 0, openDue: 0,
    });
    expect(many.subtotal).toBe(30);
    expect(many.grandTotal).toBe(many.subtotal + many.totalTax);
  });
});

import { formatQty, resolveUnit, toBase, toQuantities, unitInfoOf } from "./units";

describe("Mobile item units", () => {
  const item = {
    box_qty: 12,
    base_unit: "Pcs",
    rate_unit: "Box",
    units: [
      { name: "Pcs", factor: 1 },
      { name: "Case", factor: 144 },
      { name: "Box", factor: 12 },
    ],
  };

  it("adds mixed units in base units and formats largest first", () => {
    const info = unitInfoOf(item);
    expect(info.units.map((u) => u.name)).toEqual(["Case", "Box", "Pcs"]);
    const qty = { Box: 3, Case: 2, Pcs: 5 };
    expect(toBase(info, qty)).toBe(2 * 144 + 36 + 5);
    expect(formatQty(info, qty)).toBe("2 Case 3 Box 5 Pcs");
    expect(toQuantities({ Box: 0, Case: 1 })).toEqual([{ unit: "Case", qty: 1 }]);
  });

  it("falls back to Pcs/Box for older servers and resolves trade words", () => {
    const legacy = unitInfoOf({ box_qty: 24 });
    expect(legacy.rateUnit).toBe("Box");
    expect(legacy.baseUnit).toBe("Pcs");
    expect(resolveUnit(legacy, "dabba", { dabba: "Box" })).toBe("Box");
    expect(resolveUnit(legacy, "peti", { peti: "Case" })).toBe("");
  });

  it("prices loose pieces by base units, same as the server", () => {
    const res = computeOrderPreview({
      lines: [{ sku: "T", name: "Tea", boxes: 0, unitRate: 1200, gstRate: 18, qtyBase: 18, rateFactor: 12 }],
      slabs: [{ sku: "T", scheme_code: "B1G1", min_boxes: 2, free_boxes: 1 }],
      companyStateCode: "29",
      partyStateCode: "29",
      creditLimit: 0,
      openDue: 0,
    });
    expect(res.subtotal).toBe(1800); // 1.5 Box
    expect(res.freeBoxesTotal).toBe(0); // only 1 whole Box
    expect(res.nudges).toEqual([]); // 1 of 2 Box is not yet within reach (70%)
    const near = computeOrderPreview({
      lines: [{ sku: "T", name: "Tea", boxes: 0, unitRate: 1200, gstRate: 18, qtyBase: 96, rateFactor: 12 }],
      slabs: [{ sku: "T", scheme_code: "B10G1", min_boxes: 10, free_boxes: 1 }],
      companyStateCode: "29",
      partyStateCode: "29",
      creditLimit: 0,
      openDue: 0,
    });
    expect(near.nudges).toEqual(["Add 2 Box of Tea for 1 Box free (B10G1)"]);
  });
});

import { rank } from "./search";
import { breakdown } from "./units";
import { t } from "./i18n";

describe("Offline search, cart fill and Hindi", () => {
  const docs = [
    { id: "tata500", names: ["Tata Tea Premium 500g", "TT500"] },
    { id: "tata1k", names: ["Tata Tea Premium 1kg"] },
    { id: "parleg", names: ["Parle-G Biscuit 100g", "parle g"] },
    { id: "oil", names: ["Fortune Sunflower Oil 1L"] },
    { id: "redlabel", names: ["Red Label Tea 500g"] },
  ];
  const first = (q: string) => rank(q, docs, (d) => d.names)[0]?.id;

  it("matches the same queries as the server search", () => {
    expect(first("tata tea 500")).toBe("tata500");
    expect(first("parle g")).toBe("parleg");
    expect(first("prale g")).toBe("parleg");
    expect(first("sunflwr oil")).toBe("oil");
    expect(first("fortu")).toBe("oil");
    expect(first("red lable")).toBe("redlabel");
    expect(first("tea 1kg")).toBe("tata1k");
    expect(first("redlabel 500")).toBe("redlabel");
    expect(first("tata tee 500")).toBe("tata500");
    expect(rank("xyz", docs, (d) => d.names)).toHaveLength(0);
  });

  it("splits a suggested quantity into whole units", () => {
    const info = unitInfoOf({ box_qty: 12, base_unit: "Pcs", units: [{ name: "Pcs", factor: 1 }, { name: "Box", factor: 12 }, { name: "Case", factor: 144 }] });
    expect(breakdown(info, 162)).toEqual({ Case: 1, Box: 1, Pcs: 6 });
    expect(breakdown(info, 24)).toEqual({ Box: 2 });
  });

  it("applies the price-list discount before GST, like the server", () => {
    const res = computeOrderPreview({
      lines: [{ sku: "T", name: "Tea", boxes: 0, unitRate: 1000, gstRate: 18, qtyBase: 24, rateFactor: 12, discountPct: 5 }],
      slabs: [],
      companyStateCode: "29",
      partyStateCode: "29",
      creditLimit: 0,
      openDue: 0,
    });
    expect(res.subtotal).toBe(1900);
    expect(res.totalTax).toBe(342);
  });

  it("has Hindi text for rep screens", () => {
    expect(t("hi", "todaysPlan")).toBe("आज का प्लान");
    expect(t("en", "useSuggested")).toBe("Use suggested cart");
  });
});
