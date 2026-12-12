// Where this company makes its invoices. Server: backend/internal/httpapi/invoicing.go
export interface Invoicing {
  place: string;
  places: { key: string; label: string }[];
  prefix: string;
  tally_type: string;
  credit_note_type: string;
  /** Read stock by godown and batch, and choose them on invoices. */
  track_batches: boolean;
  default_godown: string;
  /** Reps may make invoices. */
  direct: boolean;
  /** The first number of this year's series, as an example. */
  next_number: string;
  /** The person signed in may make invoices here. */
  can_bill: boolean;
}

export const BILLING_LABEL: Record<string, string> = { PART: "Part billed", BILLED: "Billed", CLOSED: "Billing closed" };

/** A sales or tax ledger as Tally has it, reported by the connector. */
export interface AccountLedger {
  name: string;
  kind: "SALES" | "TAX";
  /** CGST, SGST/UTGST, IGST; blank when the ledger does not say. */
  duty_head: string;
  /** The ledger's own rate: 2.5 for the CGST of a 5% item. */
  rate: number;
}

/** Which ledger sales and GST post to. Server: backend/internal/httpapi/ledger_map.go */
export interface LedgerMap {
  /** "sales_ledger", "cgst_ledger"... and per GST rate "cgst_ledger_5". */
  mappings: Record<string, string>;
  /** GST rates the company's items use. */
  rates: number[];
  ledgers: AccountLedger[];
  /** When the connector last reported Tally's ledgers; blank if never. */
  read_at: string;
}

export const LEDGER_COLUMNS = [
  { key: "sales_ledger", label: "Sales", fallback: "Sales - GST" },
  { key: "cgst_ledger", label: "CGST", fallback: "Output CGST" },
  { key: "sgst_ledger", label: "SGST", fallback: "Output SGST" },
  { key: "igst_ledger", label: "IGST", fallback: "Output IGST" },
] as const;

/** How a GST rate is written in a mapping key, as the server does: 5, 18, 0.25. */
export function rateKey(rate: number): string {
  return String(Math.round(rate * 100) / 100);
}

function namesRate(name: string, rate: number): boolean {
  const n = name.replace(/,/g, ".");
  const re = new RegExp(`(^|[^0-9.])${String(rate).replace(".", "\\.")}(\\.0+)?\\s*%`);
  return re.test(n);
}

/** How well a Tally ledger fits a column for a GST rate; 0 means it does not. */
export function ledgerFit(l: AccountLedger, column: string, rate: number): number {
  const name = l.name.toLowerCase();
  if (column === "sales_ledger") {
    if (l.kind !== "SALES") return 0;
    return rate === 0 ? (/exempt|nil/.test(name) ? 2 : 0) : namesRate(l.name, rate) ? 2 : 0;
  }
  if (l.kind !== "TAX" || /input/.test(name)) return 0;
  const head = column === "cgst_ledger" ? "cgst" : column === "sgst_ledger" ? "sgst" : "igst";
  const own = column === "igst_ledger" ? rate : rate / 2;
  const isHead = l.duty_head.toLowerCase().startsWith(head) || name.includes(head) || (head === "sgst" && name.includes("utgst"));
  if (!isHead) return 0;
  const rateOk = Math.abs(l.rate - own) < 0.001 || namesRate(l.name, own);
  if (!rateOk) return 0;
  return 2 + (/output/.test(name) ? 1 : 0) + (l.duty_head ? 1 : 0);
}
