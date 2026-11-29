import { CachedSlab } from "./masterCache";

export interface CartPreviewLine {
  sku: string;
  name: string;
  boxes: number;
  unitRate: number;
  gstRate: number;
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
  creditWarning: boolean;
}

const r2 = (v: number) => Math.round(v * 100) / 100;

export function computeOrderPreview(params: {
  lines: CartPreviewLine[];
  slabs: CachedSlab[];
  companyStateCode: string;
  partyStateCode: string;
  creditLimit: number;
  openDue: number;
}): OrderPreview {
  let subtotal = 0;
  let cgst = 0;
  let sgst = 0;
  let igst = 0;
  let freeBoxesTotal = 0;
  const schemeHints: string[] = [];

  const isIntra =
    !params.companyStateCode ||
    !params.partyStateCode ||
    params.companyStateCode === params.partyStateCode;

  for (const l of params.lines) {
    const lineSub = r2(l.boxes * l.unitRate);
    const lineTax = r2((lineSub * l.gstRate) / 100);
    subtotal = r2(subtotal + lineSub);
    if (isIntra) {
      const half = r2(lineTax / 2);
      cgst = r2(cgst + half);
      sgst = r2(sgst + r2(lineTax - half));
    } else {
      igst = r2(igst + lineTax);
    }

    const matching = params.slabs
      .filter((s) => s.sku === l.sku && l.boxes >= s.min_boxes)
      .sort((a, b) => b.min_boxes - a.min_boxes)[0];
    if (matching) {
      freeBoxesTotal += matching.free_boxes;
      schemeHints.push(`${matching.scheme_code}: +${matching.free_boxes} Box free on ${l.name}`);
    }
  }

  const totalTax = r2(cgst + sgst + igst);
  const grandTotal = r2(subtotal + totalTax);
  const creditWarning =
    params.creditLimit > 0 && params.openDue + grandTotal > params.creditLimit;

  return {
    subtotal,
    cgst,
    sgst,
    igst,
    totalTax,
    grandTotal,
    freeBoxesTotal,
    schemeHints,
    creditWarning,
  };
}
