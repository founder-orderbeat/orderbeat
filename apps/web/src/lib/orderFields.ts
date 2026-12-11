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
}
