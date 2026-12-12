"use client";

import type { OrderField } from "@/lib/orderFields";
import { Field, SelectField } from "@/components/ui/Field";

/** One of the company's own fields, as an input of its kind. */
export function OrderFieldInput({ f, label, value, onChange, className }: { f: OrderField; label?: string; value: string; onChange: (v: string) => void; className?: string }) {
  if (f.kind === "YESNO" || f.kind === "LIST") {
    const choices = f.kind === "YESNO" ? ["Yes", "No"] : f.options;
    return <SelectField label={label ?? f.label} required={f.required} value={value} onChange={onChange} className={className} options={[["", "Choose…"], ...choices.map((c): [string, string] => [c, c])]} />;
  }
  return (
    <Field
      label={label ?? f.label}
      required={f.required}
      type={f.kind === "NUMBER" ? "number" : f.kind === "DATE" ? "date" : "text"}
      step="any"
      maxLength={200}
      value={value}
      onChange={onChange}
      className={className}
    />
  );
}

/** Fields filled in on kind: ORDER, LINE or PAYMENT. */
export const fieldsOn = (all: OrderField[], kind: "ORDER" | "LINE" | "PAYMENT") => all.filter((f) => (f.applies_to || "ORDER") === kind);
