// Fields a company adds to its orders. Server: backend/internal/httpapi/order_fields.go
export interface OrderField {
  id: string;
  label: string;
  kind: string;
  options: string[];
  required: boolean;
  office_only: boolean;
  on_print: boolean;
  rule_op: string;
  rule_value: string;
  rule_action: string;
  /** Its name in Tally, and OFF | FROM_TALLY | TO_TALLY | BOTH. */
  tally_name: string;
  tally_mode: string;
  /** Where it is filled in: ORDER, LINE (each line), PAYMENT or INVOICE. Fixed once made. */
  applies_to: "ORDER" | "LINE" | "PAYMENT" | "INVOICE";
}
