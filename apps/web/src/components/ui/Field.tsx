"use client";

import { useId } from "react";

// One labelled form field: the label sits above the box, a short hint or the
// error sits below it, and the error is tied to the box for screen readers.

type InputProps = Omit<React.InputHTMLAttributes<HTMLInputElement>, "onChange" | "value"> & {
  label: string;
  value: string | number;
  onChange: (v: string) => void;
  hint?: string;
  error?: string;
  className?: string;
  /** Short text inside the box, before or after the value: "₹", "days". */
  prefix?: string;
  suffix?: string;
};

export function Field({ label, value, onChange, hint, error, required, className = "", prefix, suffix, ...rest }: InputProps) {
  const id = useId();
  const note = error || hint;
  return (
    <div className={className}>
      <label htmlFor={id} className="mb-1.5 block text-[13px] font-medium text-slate-700">
        {label}
        {required && <span className="ml-0.5 text-rose-600" aria-hidden="true">*</span>}
      </label>
      <div className="relative">
        {prefix && <span aria-hidden="true" className="pointer-events-none absolute inset-y-0 left-3 flex items-center text-sm text-slate-500">{prefix}</span>}
        <input
          id={id}
          value={value}
          required={required}
          aria-invalid={error ? true : undefined}
          aria-describedby={note ? `${id}-note` : undefined}
          onChange={(e) => onChange(e.target.value)}
          className="w-full"
          data-prefix={prefix}
          data-suffix={suffix}
          {...rest}
        />
        {suffix && <span aria-hidden="true" className="pointer-events-none absolute inset-y-0 right-3 flex items-center text-sm text-slate-500">{suffix}</span>}
      </div>
      {note && (
        <p id={`${id}-note`} className={`mt-1 text-[12px] leading-4 ${error ? "text-rose-700" : "text-slate-500"}`}>
          {note}
        </p>
      )}
    </div>
  );
}

type SelectProps = {
  label: string;
  value: string;
  onChange: (v: string) => void;
  options: [string, string][];
  hint?: string;
  error?: string;
  required?: boolean;
  disabled?: boolean;
  className?: string;
};

export function SelectField({ label, value, onChange, options, hint, error, required, disabled, className = "" }: SelectProps) {
  const id = useId();
  const note = error || hint;
  return (
    <div className={className}>
      <label htmlFor={id} className="mb-1.5 block text-[13px] font-medium text-slate-700">
        {label}
        {required && <span className="ml-0.5 text-rose-600" aria-hidden="true">*</span>}
      </label>
      <select
        id={id}
        value={value}
        required={required}
        disabled={disabled}
        aria-invalid={error ? true : undefined}
        aria-describedby={note ? `${id}-note` : undefined}
        onChange={(e) => onChange(e.target.value)}
        className="w-full"
      >
        {options.map(([v, l]) => (
          <option key={v} value={v}>
            {l}
          </option>
        ))}
      </select>
      {note && (
        <p id={`${id}-note`} className={`mt-1 text-[12px] leading-4 ${error ? "text-rose-700" : "text-slate-500"}`}>
          {note}
        </p>
      )}
    </div>
  );
}

/** A titled group of fields inside a form. */
export function FieldSection({ title, children, cols = 3 }: { title: string; children: React.ReactNode; cols?: 2 | 3 | 4 }) {
  const grid = cols === 2 ? "sm:grid-cols-2" : cols === 4 ? "sm:grid-cols-2 lg:grid-cols-4" : "sm:grid-cols-2 lg:grid-cols-3";
  return (
    <fieldset className="space-y-3">
      <legend className="mb-3 text-[15px] font-semibold text-slate-900">{title}</legend>
      <div className={`grid items-start gap-x-4 gap-y-4 ${grid}`}>{children}</div>
    </fieldset>
  );
}
