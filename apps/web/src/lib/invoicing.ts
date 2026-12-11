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
