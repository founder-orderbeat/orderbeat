// Item units on the device, mirroring backend/internal/units. Quantities are
// added up in the item's base (smallest) unit; prices are per rateUnit.

export interface ItemUnit {
  name: string;
  factor: number; // size in base units
}

export interface UnitInfo {
  baseUnit: string;
  rateUnit: string;
  saleUnit: string;
  units: ItemUnit[]; // largest first
}

/** Builds an item's units, falling back to Pcs + Box of box_qty for older servers. */
export function unitInfoOf(item: {
  box_qty: number;
  base_unit?: string;
  rate_unit?: string;
  sale_unit?: string;
  units?: ItemUnit[];
}): UnitInfo {
  let units = (item.units || []).filter((u) => u.name && u.factor > 0);
  let baseUnit = item.base_unit || "";
  if (!baseUnit || units.length === 0) {
    const boxQty = item.box_qty > 1 ? item.box_qty : 1;
    units = boxQty > 1 ? [{ name: "Box", factor: boxQty }, { name: "Pcs", factor: 1 }] : [{ name: "Box", factor: 1 }];
    baseUnit = units[units.length - 1].name;
  }
  units = [...units].sort((a, b) => b.factor - a.factor);
  const has = (n?: string) => !!n && units.some((u) => u.name === n);
  return {
    baseUnit,
    rateUnit: has(item.rate_unit) ? item.rate_unit! : units[0].name,
    saleUnit: has(item.sale_unit) ? item.sale_unit! : baseUnit,
    units,
  };
}

export function factorOf(info: UnitInfo, unit: string): number {
  return info.units.find((u) => u.name === unit)?.factor ?? 0;
}

/** Total of a per-unit quantity map, in base units (4 decimals like Tally). */
export function toBase(info: UnitInfo, qty: Record<string, number>): number {
  let total = 0;
  for (const [unit, q] of Object.entries(qty)) {
    total += (q || 0) * factorOf(info, unit);
  }
  return Math.round(total * 10000) / 10000;
}

/** "2 Case 3 Box" for a per-unit quantity map, largest unit first. */
export function formatQty(info: UnitInfo, qty: Record<string, number>): string {
  const parts = info.units.filter((u) => (qty[u.name] || 0) > 0).map((u) => `${qty[u.name]} ${u.name}`);
  return parts.length ? parts.join(" ") : "0";
}

/** Server-style quantities array for the order API. */
export function toQuantities(qty: Record<string, number>): { unit: string; qty: number }[] {
  return Object.entries(qty)
    .filter(([, q]) => q > 0)
    .map(([unit, q]) => ({ unit, qty: q }));
}

/** Maps a typed word ("peti", "dabba") to one of the item's units, or "". */
export function resolveUnit(info: UnitInfo, word: string, aliases: Record<string, string> = {}): string {
  const w = word.trim().toLowerCase();
  const own = info.units.find((u) => u.name.toLowerCase() === w);
  if (own) return own.name;
  const canon = aliases[w];
  const hit = canon ? info.units.find((u) => u.name.toLowerCase() === canon.toLowerCase()) : undefined;
  return hit ? hit.name : "";
}

/** Splits a base quantity into whole units, largest first (rest in the base unit). */
export function breakdown(info: UnitInfo, base: number): Record<string, number> {
  const out: Record<string, number> = {};
  let rest = Math.round(base * 10000) / 10000;
  for (const u of info.units) {
    if (u.name === info.baseUnit) continue;
    const n = Math.floor(rest / u.factor + 1e-9);
    if (n > 0) {
      out[u.name] = n;
      rest = Math.round((rest - n * u.factor) * 10000) / 10000;
    }
  }
  if (rest > 0) out[info.baseUnit] = rest;
  return out;
}
