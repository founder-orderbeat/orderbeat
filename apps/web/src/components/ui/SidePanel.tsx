"use client";

import { useEffect, useRef } from "react";
import { X } from "lucide-react";

// A panel that slides in from the right, for adding or editing one record while
// the list stays in view. Full screen on phones. It is a native <dialog>, so the
// browser keeps focus inside it and Esc closes it. Closing by Esc, the X or a
// click outside asks first when something was typed.

export function SidePanel({
  title,
  subtitle,
  onClose,
  children,
}: {
  title: string;
  subtitle?: string;
  onClose: () => void;
  children: React.ReactNode;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const typed = useRef(false);
  const pressedOutside = useRef(false);

  useEffect(() => {
    const d = ref.current;
    if (d && !d.open) d.showModal();
    // Start in the first box, except on touch screens, where it would open the keyboard.
    if (window.matchMedia("(pointer: fine)").matches) {
      d?.querySelector<HTMLElement>("form input, form select, form textarea")?.focus({ preventScroll: true });
    }
    const before = document.documentElement.style.overflow;
    document.documentElement.style.overflow = "hidden";
    return () => {
      document.documentElement.style.overflow = before;
      if (d?.open) d.close();
    };
  }, []);

  const askClose = () => {
    if (!typed.current || window.confirm("Close without saving? What you typed will be lost.")) onClose();
  };

  return (
    <dialog
      ref={ref}
      aria-label={title}
      className="side-panel no-print"
      onInput={() => {
        typed.current = true;
      }}
      onCancel={(e) => {
        e.preventDefault();
        askClose();
      }}
      // Only a press that starts and ends on the backdrop closes it, so
      // selecting text and letting go outside does not.
      onMouseDown={(e) => {
        pressedOutside.current = e.target === e.currentTarget;
      }}
      onClick={(e) => {
        if (pressedOutside.current && e.target === e.currentTarget) askClose();
      }}
    >
      <div className="flex h-full flex-col">
        <div className="flex items-start justify-between gap-3 border-b border-slate-200 px-5 py-4 sm:px-6">
          <div className="min-w-0">
            <h2 className="text-lg font-semibold text-slate-900">{title}</h2>
            {subtitle && <p className="mt-0.5 text-sm text-slate-500">{subtitle}</p>}
          </div>
          <button type="button" onClick={askClose} aria-label="Close" className="-mr-2 rounded-lg p-2 text-slate-500 hover:bg-slate-100">
            <X className="h-5 w-5" />
          </button>
        </div>
        {children}
      </div>
    </dialog>
  );
}

/** A form that fills a SidePanel: fields scroll, the buttons stay at the bottom. */
export function PanelForm({
  onSubmit,
  onCancel,
  error,
  submitLabel,
  submitDisabled,
  children,
}: {
  onSubmit: (e: React.FormEvent) => void;
  onCancel: () => void;
  error?: string;
  submitLabel: string;
  submitDisabled?: boolean;
  children: React.ReactNode;
}) {
  const form = useRef<HTMLFormElement>(null);
  return (
    <form
      ref={form}
      noValidate
      className="flex min-h-0 flex-1 flex-col"
      onSubmit={(e) => {
        onSubmit(e);
        // Take the person to the first field that needs fixing.
        setTimeout(() => form.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus(), 0);
      }}
    >
      <div className="min-h-0 flex-1 space-y-7 overflow-y-auto px-5 py-5 sm:px-6">{children}</div>
      <div className="border-t border-slate-200 bg-white px-5 py-3 sm:px-6">
        {error && (
          <p role="alert" className="mb-2 text-sm text-rose-700">
            {error}
          </p>
        )}
        <div className="flex justify-end gap-2">
          <button type="button" onClick={onCancel} className="btn-secondary h-10 rounded-lg px-4 text-sm">
            Cancel
          </button>
          <button type="submit" disabled={submitDisabled} className="btn-primary h-10 rounded-lg px-5 text-sm">
            {submitLabel}
          </button>
        </div>
      </div>
    </form>
  );
}
