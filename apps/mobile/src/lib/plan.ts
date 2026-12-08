// Types of the rep's day as sent by GET /v1/plan and the bootstrap.

export interface PlanLine {
  item_id: string;
  item_name: string;
  qty_base: number;
  qty_text: string;
  reason: string;
  source: "USUAL" | "NEARBY" | "EXPIRY" | "LAUNCH" | string;
  in_stock: boolean;
}

export interface PartyPlan {
  party_id: string;
  name: string;
  area: string;
  route?: string;
  sequence?: number;
  open_due: number;
  credit_limit: number;
  stats: { orders: number; days_since_order: number; usual_cycle_days: number; due_in_days: number };
  cart: PlanLine[];
  cart_label: string;
  scheme_hints: { item_id: string; text: string }[] | null;
  recent_returns: { item_name: string; qty_text: string; reason: string }[] | null;
  pending_deliveries: string[] | null;
  missed_regular: string[] | null;
  brief: string[] | null;
  priority: number;
  flags?: string[] | null;
}

export interface RepPlan {
  user_id: string;
  plan_date: string;
  generated_at: string;
  covering_for?: string[] | null;
  shops: PartyPlan[];
  worth_a_visit_off_beat: PartyPlan[] | null;
  kpis_month_to_date?: Record<string, number> | null;
  kpi_order?: string[] | null;
}
