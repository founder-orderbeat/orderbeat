"use client";

import { useState } from "react";
import { X } from "lucide-react";
import { apiFetch, Party } from "@/lib/api";
import { Field, FieldSection, SelectField } from "@/components/ui/Field";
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
    <form onSubmit={submit} noValidate className="space-y-5 rounded-2xl border border-slate-200 bg-white p-4 shadow-sm">
      <div className="flex items-center justify-between">
        <h3 className="text-base font-semibold text-slate-900">Record payment</h3>
        <button type="button" onClick={onCancel} aria-label="Close" className="rounded p-1 text-slate-500 hover:bg-slate-100">
          <X className="h-4 w-4" />
        </button>
      </div>

      <FieldSection title="Payment" cols={4}>
        <SelectField
          label="Customer"
          required
          value={partyId}
          onChange={setPartyId}
          options={parties.length ? parties.map((p) => [p.id, p.name] as [string, string]) : [["", "No customers yet"]]}
          className="sm:col-span-2"
        />
        <Field
          label="Amount (₹)"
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

      <div className="flex flex-wrap items-center justify-end gap-2 border-t border-slate-200 pt-3">
        {error && <p role="alert" className="mr-auto text-sm text-rose-700">{error}</p>}
        <button type="button" onClick={onCancel} className="btn-secondary rounded-lg px-3 py-2 text-sm">
          Cancel
        </button>
        <button type="submit" disabled={busy} className="btn-primary rounded-lg px-4 py-2 text-sm">
          {busy ? "Saving…" : "Save payment"}
        </button>
      </div>
    </form>
  );
}
