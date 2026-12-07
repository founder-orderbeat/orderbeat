"use client";

import { AlertTriangle, RotateCw } from "lucide-react";

/**
 * Shown when a page could not load its data. Without it a failed request looks
 * exactly like an empty account ("No data", ₹0), which is misleading.
 */
export function LoadErrorBanner({ message, onRetry }: { message: string; onRetry?: () => void }) {
  if (!message) return null;
  return (
    <div
      role="alert"
      className="mb-4 flex items-start justify-between gap-3 rounded-xl border border-amber-300 bg-amber-50 px-4 py-3 text-sm text-amber-900"
    >
      <div className="flex items-start gap-2">
        <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" aria-hidden />
        <div>
          <div className="font-semibold">Some data could not be loaded</div>
          <div className="text-amber-800">{message} The numbers below may be incomplete.</div>
        </div>
      </div>
      {onRetry && (
        <button
          onClick={onRetry}
          className="flex shrink-0 items-center gap-1.5 rounded-lg border border-amber-400 bg-white px-3 py-1.5 text-xs font-semibold text-amber-900 hover:bg-amber-100"
        >
          <RotateCw className="h-3.5 w-3.5" aria-hidden /> Retry
        </button>
      )}
    </div>
  );
}

/** Returns a message for the first failed request in a Promise.allSettled result, or "". */
export function firstLoadError(results: PromiseSettledResult<unknown>[]): string {
  for (const r of results) {
    if (r.status === "rejected") {
      const reason = r.reason as { message?: string; status?: number } | undefined;
      // A 403 just means this role cannot see that panel; it is not a failure.
      if (reason && reason.status === 403) continue;
      return reason?.message || "The server did not respond.";
    }
  }
  return "";
}
