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

  it("prunes entries expired beyond 72 hours", async () => {
    const storage = new MemoryWalStorage();
    const wal = new WalQueue(storage);
    const t0 = 1_700_000_000_000;

    await wal.enqueue({
      opType: "VISIT",
      endpoint: "/v1/visits",
      summary: "Stale visit",
      payload: {},
      nowMs: t0,
    });

    const after73h = t0 + 73 * 60 * 60 * 1000;
    const res = await wal.flush("http://127.0.0.1:8080", "tok", fetch, after73h);
    expect(res.remaining).toBe(0);
  });
});
