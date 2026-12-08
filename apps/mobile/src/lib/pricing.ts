import { CachedSlab } from "./masterCache";

export interface CartPreviewLine {
  sku: string;
  name: string;
  /** Quantity in the rate unit. Ignored when qtyBase and rateFactor are given. */
  boxes: number;
  unitRate: number; // per rate unit
  gstRate: number;
  /** Quantity in base units and the rate unit's size in base units. */
  qtyBase?: number;
  rateFactor?: number;
  /** Price-list discount, taken off the line before GST (as on the server). */
  discountPct?: number;
  /** Cost per rate unit, for the margin shown to the rep (item 30). */
  costRate?: number;
}

export interface OrderPreview {
  subtotal: number;
  cgst: number;
  sgst: number;
  igst: number;
  totalTax: number;
  grandTotal: number;
  freeBoxesTotal: number;
  schemeHints: string[];
  /** Upsell (item 26): slabs within reach, shown beside the cart, never added to it. */
  nudges: string[];
  /** Margin on the order before GST, or null when an item has no cost price. */
  marginPct: number | null;
  creditWarning: boolean;
}

// Money is computed in integer paise (1 rupee = 100 paise), matching the server's
// rounding exactly, then converted to rupees for display.
const toPaise = (rupees: number) => Math.round(rupees * 100);
const fromPaise = (paise: number) => paise / 100;
/** Rounds half away from zero, the convention for tax amounts. */
const divRound = (n: number, d: number) => Math.sign(n) * Math.round(Math.abs(n) / d);
const percentOf = (paise: number, pct: number) => divRound(paise * Math.round(pct * 100), 10000);

export function computeOrderPreview(params: {
  lines: CartPreviewLine[];
  slabs: CachedSlab[];
  companyStateCode: string;
  partyStateCode: string;
  creditLimit: number;
  openDue: number;
}): OrderPreview {
  let subtotalP = 0;
  let cgstP = 0;
  let sgstP = 0;
  let igstP = 0;
  let freeBoxesTotal = 0;
  const schemeHints: string[] = [];
  const nudges: string[] = [];
  let costP = 0;
  let costed = true;

  const isIntra =
    !params.companyStateCode ||
    !params.partyStateCode ||
    params.companyStateCode === params.partyStateCode;

  for (const l of params.lines) {
    // Same as the server: rate × base qty ÷ rate-unit size, rounded once.
    const byUnits = l.qtyBase !== undefined && !!l.rateFactor && l.rateFactor > 0;
    const lineSubP = byUnits
      ? Math.round((toPaise(l.unitRate) * l.qtyBase!) / l.rateFactor!)
      : toPaise(l.unitRate) * l.boxes;
    const discountedP = l.discountPct ? lineSubP - percentOf(lineSubP, l.discountPct) : lineSubP;
    if (l.costRate && l.costRate > 0 && byUnits) costP += Math.round((toPaise(l.costRate) * l.qtyBase!) / l.rateFactor!);
    else costed = false;
    // Schemes count whole rate units ("boxes").
    const schemeBoxes = byUnits ? Math.floor(l.qtyBase! / l.rateFactor! + 1e-9) : l.boxes;
    const lineTaxP = percentOf(discountedP, l.gstRate);
    subtotalP += discountedP;
    if (isIntra) {
      const half = divRound(lineTaxP, 2);
      cgstP += half;
      sgstP += lineTaxP - half; // CGST + SGST always equals the line tax
    } else {
      igstP += lineTaxP;
    }

    const matching = params.slabs
      .filter((s) => s.sku === l.sku && schemeBoxes >= s.min_boxes)
      .sort((a, b) => b.min_boxes - a.min_boxes)[0];
    if (matching) {
      freeBoxesTotal += matching.free_boxes;
      schemeHints.push(`${matching.scheme_code}: +${matching.free_boxes} Box free on ${l.name}`);
    }
    const next = params.slabs
      .filter((s) => s.sku === l.sku && s.min_boxes > schemeBoxes && schemeBoxes >= 0.7 * s.min_boxes)
      .sort((a, b) => a.min_boxes - b.min_boxes)[0];
    if (next) {
      nudges.push(`Add ${next.min_boxes - schemeBoxes} Box of ${l.name} for ${next.free_boxes} Box free (${next.scheme_code})`);
    }
  }

  const totalTaxP = cgstP + sgstP + igstP;
  const grandTotalP = subtotalP + totalTaxP;
  const subtotal = fromPaise(subtotalP);
  const cgst = fromPaise(cgstP);
  const sgst = fromPaise(sgstP);
  const igst = fromPaise(igstP);
  const totalTax = fromPaise(totalTaxP);
  const grandTotal = fromPaise(grandTotalP);
  const creditWarning =
    params.creditLimit > 0 && toPaise(params.openDue) + grandTotalP > toPaise(params.creditLimit);

  return {
    subtotal,
    cgst,
    sgst,
    igst,
    totalTax,
    grandTotal,
    freeBoxesTotal,
    schemeHints,
    nudges,
    marginPct: costed && subtotalP > 0 ? Math.round(((subtotalP - costP) / subtotalP) * 1000) / 10 : null,
    creditWarning,
  };
}
