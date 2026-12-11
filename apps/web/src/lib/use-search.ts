"use client";

import { useEffect, useState } from "react";
import { apiFetch } from "@/lib/api";

/** Asks the server for the rows matching what was typed, a moment after typing stops. */
export function useSearch<T>(path: string, token: string, q: string): T[] {
  const [rows, setRows] = useState<T[]>([]);
  useEffect(() => {
    let current = true; // an answer to an earlier search must not replace a later one
    const t = setTimeout(() => {
      const qs = new URLSearchParams({ limit: "20" });
      if (q.trim()) qs.set("q", q.trim());
      apiFetch<{ items: T[] }>(`${path}?${qs}`, {}, token)
        .then((r) => current && setRows(r.items || []))
        .catch(() => current && setRows([]));
    }, 250);
    return () => {
      current = false;
      clearTimeout(t);
    };
  }, [path, token, q]);
  return rows;
}
