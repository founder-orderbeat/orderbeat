"use client";

import { useState } from "react";
import { apiFetch } from "@/lib/api";
import { Field, FieldSection, SelectField } from "@/components/ui/Field";
import { PanelForm, SidePanel } from "@/components/ui/SidePanel";
import { GST_STATES, REG_TYPES, check, code, digits, stateName } from "@/lib/gst";

// New customer, in three short groups. Only the name is required; everything
// else can be filled in later. GSTIN fills in the state and PAN on its own.

const empty = {
  name: "",
  contact_person: "",
  phone: "",
  alt_phone: "",
  email: "",
  address_line1: "",
  address_line2: "",
  area_name: "",
  city_name: "",
  state_code: "",
  pincode: "",
  gstin: "",
  gst_registration_type: "",
  pan: "",
  credit_limit: "",
  credit_days: "15",
};

export function CustomerForm({ token, onDone, onCancel }: { token: string; onDone: (msg: string) => void; onCancel: () => void }) {
  const [v, setV] = useState(empty);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [touched, setTouched] = useState(false);
  const set = (k: keyof typeof empty) => (x: string) => setV((s) => ({ ...s, [k]: x }));

  // A GSTIN carries the state (first 2) and the PAN (next 10).
  const setGstin = (x: string) => {
    const g = code(x).slice(0, 15);
    setV((s) => ({
      ...s,
      gstin: g,
      state_code: g.length >= 2 && GST_STATES.some(([c]) => c === g.slice(0, 2)) ? g.slice(0, 2) : s.state_code,
      pan: g.length === 15 && !s.pan ? g.slice(2, 12) : s.pan,
    }));
  };

  const errors = {
    phone: check.phone(v.phone),
    alt_phone: check.phone(v.alt_phone),
    email: check.email(v.email),
    pincode: check.pincode(v.pincode),
    gstin: check.gstin(v.gstin, v.state_code),
    pan: check.pan(v.pan),
    reg: v.gst_registration_type && v.gst_registration_type !== "UNREGISTERED" && !v.gstin ? "Needs a GSTIN" : "",
  };
  const show = (k: keyof typeof errors) => (touched || (k in v && (v as Record<string, string>)[k] !== "") ? errors[k] : "");

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setTouched(true);
    if (Object.values(errors).some(Boolean)) return;
    setBusy(true);
    setError("");
    try {
      const res = await apiFetch<{ party_code: string; name: string }>(
        "/v1/parties",
        {
          method: "POST",
          body: JSON.stringify({
            ...v,
            credit_limit: Number(v.credit_limit) || 0,
            credit_days: v.credit_days === "" ? undefined : Number(v.credit_days),
          }),
        },
        token
      );
      onDone(`Added ${res.name} (${res.party_code}).`);
    } catch (err) {
      setError(err instanceof Error ? err.message : "The customer could not be saved");
    } finally {
      setBusy(false);
    }
  }

  return (
    <SidePanel title="New customer" subtitle="Only the shop name is needed. The rest can be added later." onClose={onCancel}>
    <PanelForm onSubmit={submit} onCancel={onCancel} error={error} submitDisabled={busy} submitLabel={busy ? "Saving…" : "Save customer"}>
      <FieldSection title="Shop and contact" cols={2}>
        <Field label="Shop name" required className="sm:col-span-2" value={v.name} onChange={set("name")} autoComplete="organization" maxLength={120} error={touched && !v.name.trim() ? "Enter the shop name" : ""} />
        <Field label="Contact person" value={v.contact_person} onChange={set("contact_person")} autoComplete="name" maxLength={80} />
        <Field label="Mobile" type="tel" inputMode="tel" autoComplete="tel" value={v.phone} onChange={set("phone")} maxLength={15} error={show("phone")} />
        <Field label="Second phone" type="tel" inputMode="tel" value={v.alt_phone} onChange={set("alt_phone")} maxLength={15} error={show("alt_phone")} />
        <Field label="Email" type="email" inputMode="email" autoComplete="email" value={v.email} onChange={(x) => set("email")(x.trim())} error={show("email")} hint="For sending invoices and statements" />
      </FieldSection>

      <FieldSection title="Address" cols={2}>
        <Field label="Address line 1" value={v.address_line1} onChange={set("address_line1")} autoComplete="address-line1" maxLength={120} hint="Shop no., building, street" className="sm:col-span-2" />
        <Field label="Address line 2" value={v.address_line2} onChange={set("address_line2")} autoComplete="address-line2" maxLength={120} hint="Landmark" className="sm:col-span-2" />
        <Field label="Area / beat" value={v.area_name} onChange={set("area_name")} maxLength={80} hint="Used for route plans" />
        <Field label="City" value={v.city_name} onChange={set("city_name")} autoComplete="address-level2" maxLength={80} />
        <Field label="PIN code" inputMode="numeric" autoComplete="postal-code" value={v.pincode} onChange={(x) => set("pincode")(digits(x).slice(0, 6))} error={show("pincode")} />
        <SelectField
          label="State"
          value={v.state_code}
          onChange={set("state_code")}
          options={[["", "Same as your business"], ...GST_STATES.map(([c, n]) => [c, `${n} (${c})`] as [string, string])]}
          hint="Decides CGST + SGST or IGST on orders"
        />
      </FieldSection>

      <FieldSection title="GST and credit" cols={2}>
        <Field
          label="GSTIN"
          value={v.gstin}
          onChange={setGstin}
          autoCapitalize="characters"
          spellCheck={false}
          placeholder="27ABCDE1234F1Z5"
          error={show("gstin")}
          hint={v.gstin.length === 15 && !errors.gstin ? `Registered in ${stateName(v.gstin.slice(0, 2))}` : "Leave empty for an unregistered shop"}
        />
        <SelectField
          label="GST registration"
          value={v.gst_registration_type || (v.gstin ? "REGULAR" : "UNREGISTERED")}
          onChange={set("gst_registration_type")}
          options={REG_TYPES}
          error={errors.reg}
          hint="Composition dealers cannot claim input credit"
        />
        <Field label="PAN" value={v.pan} onChange={(x) => set("pan")(code(x).slice(0, 10))} autoCapitalize="characters" spellCheck={false} error={show("pan")} />
        <Field label="Credit limit" prefix="₹" inputMode="decimal" value={v.credit_limit} onChange={(x) => set("credit_limit")(x.replace(/[^0-9.]/g, ""))} hint="0 means no limit" />
        <Field label="Credit days" suffix="days" inputMode="numeric" value={v.credit_days} onChange={(x) => set("credit_days")(digits(x).slice(0, 3))} hint="Days to pay an invoice" />
      </FieldSection>
    </PanelForm>
    </SidePanel>
  );
}
