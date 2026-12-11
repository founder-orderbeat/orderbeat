"use client";

import { useState } from "react";
import { apiFetch, Party } from "@/lib/api";
import { Field, FieldSection, SelectField } from "@/components/ui/Field";
import { PanelForm, SidePanel } from "@/components/ui/SidePanel";
import { digits } from "@/lib/gst";

// Record a payment from a customer. A cheque needs its number (and usually the
// date and bank); UPI and bank transfers take the reference so it can be matched
// to the bank statement. These details go to Tally in the voucher narration.

const MODES: [string, string][] = [
  ["UPI", "UPI"],
  ["CASH", "Cash"],
  ["CHEQUE", "Cheque"],
  ["NEFT", "Bank transfer (NEFT / RTGS / IMPS)"],
];

export function PaymentForm({
  token,
  parties,
  onDone,
  onCancel,
}: {
  token: string;
  parties: Party[];
  onDone: (msg: string) => void;
  onCancel: () => void;
}) {
  const [partyId, setPartyId] = useState(parties[0]?.id || "");
  const [amount, setAmount] = useState("");
  const [mode, setMode] = useState("UPI");
  const [agst, setAgst] = useState("");
  const [chequeNo, setChequeNo] = useState("");
  const [chequeDate, setChequeDate] = useState("");
  const [bank, setBank] = useState("");
  const [ref, setRef] = useState("");
  const [busy, setBusy] = useState(false);
  const [touched, setTouched] = useState(false);
  const [error, setError] = useState("");

  const errors = {
    party: partyId ? "" : "Choose the customer",
    amount: Number(amount) > 0 ? "" : "Enter the amount received",
    cheque: mode === "CHEQUE" && !chequeNo ? "Enter the cheque number" : "",
  };

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setTouched(true);
    if (Object.values(errors).some(Boolean)) return;
    setBusy(true);
    setError("");
    try {
      const res = await apiFetch<{ voucher_number: string }>(
        "/v1/receipts",
        {
          method: "POST",
          body: JSON.stringify({
            party_id: partyId,
            amount: Number(amount),
            payment_mode: mode,
            agst_ref_number: agst.trim() || "ON_ACCOUNT",
            instrument_no: mode === "CHEQUE" ? chequeNo : "",
            instrument_date: mode === "CHEQUE" ? chequeDate : "",
            bank_name: mode === "CHEQUE" ? bank : "",
            payment_ref: mode === "UPI" || mode === "NEFT" ? ref : "",
          }),
        },
        token
      );
      onDone(`Payment ${res.voucher_number} recorded.`);
    } catch (err) {
      setError(err instanceof Error ? err.message : "The payment could not be saved");
    } finally {
      setBusy(false);
    }
  }

  return (
    <SidePanel title="Record payment" subtitle="Goes to Tally as a receipt." onClose={onCancel}>
    <PanelForm onSubmit={submit} onCancel={onCancel} error={error} submitDisabled={busy} submitLabel={busy ? "Saving…" : "Save payment"}>
      <FieldSection title="Payment" cols={2}>
        <SelectField
          label="Customer"
          required
          value={partyId}
          onChange={setPartyId}
          options={parties.length ? parties.map((p) => [p.id, p.name] as [string, string]) : [["", "No customers yet"]]}
          className="sm:col-span-2"
        />
        <Field
          label="Amount" prefix="₹"
          required
          inputMode="decimal"
          value={amount}
          onChange={(x) => setAmount(x.replace(/[^0-9.]/g, ""))}
          error={touched ? errors.amount : ""}
        />
        <SelectField label="Paid by" value={mode} onChange={setMode} options={MODES} />
        <Field
          label="Against invoice no."
          value={agst}
          onChange={setAgst}
          autoCapitalize="characters"
          spellCheck={false}
          hint="Leave empty to keep it on account"
          className="sm:col-span-2"
        />
        {mode === "CHEQUE" && (
          <>
            <Field
              label="Cheque no."
              required
              inputMode="numeric"
              value={chequeNo}
              onChange={(x) => setChequeNo(digits(x).slice(0, 10))}
              error={touched ? errors.cheque : ""}
            />
            <Field label="Cheque date" type="date" value={chequeDate} onChange={setChequeDate} />
            <Field label="Bank" value={bank} onChange={setBank} maxLength={60} hint="Bank the cheque is drawn on" className="sm:col-span-2" />
          </>
        )}
        {(mode === "UPI" || mode === "NEFT") && (
          <Field
            label={mode === "UPI" ? "UPI reference (UTR)" : "Transfer reference (UTR)"}
            value={ref}
            onChange={(x) => setRef(x.trim().slice(0, 40))}
            spellCheck={false}
            hint="12-digit number on the payment message"
            className="sm:col-span-2"
          />
        )}
      </FieldSection>
    </PanelForm>
    </SidePanel>
  );
}
