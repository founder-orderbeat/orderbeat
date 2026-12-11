"use client";

import { useEffect, useMemo, useRef, useState } from "react";
import { useRouter } from "next/navigation";
import { ArrowRight, Package, Search, Store } from "lucide-react";
import { apiFetch } from "@/lib/api";
import { useAuth } from "@/lib/auth-context";

interface Result {
  key: string;
  label: string;
  hint: string;
  href: string;
  kind: "page" | "customer" | "item";
}

// Ctrl/⌘-K: jump to a page, customer or item. Opened from the top bar too.
export function CommandPalette({ pages }: { pages: { href: string; label: string }[] }) {
  const router = useRouter();
  const { session } = useAuth();
  const [open, setOpen] = useState(false);
  const [q, setQ] = useState("");
  const [found, setFound] = useState<Result[]>([]);
  const [cursor, setCursor] = useState(0);
  const inputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setOpen((v) => !v);
      } else if (e.key === "Escape") {
        setOpen(false);
      }
    };
    const onOpen = () => setOpen(true);
    window.addEventListener("keydown", onKey);
    window.addEventListener("orderbeat:open-search", onOpen);
    return () => {
      window.removeEventListener("keydown", onKey);
      window.removeEventListener("orderbeat:open-search", onOpen);
    };
  }, []);

  useEffect(() => {
    if (open) {
      setQ("");
      setFound([]);
      setCursor(0);
      setTimeout(() => inputRef.current?.focus(), 0);
    }
  }, [open]);

  // Customers and items from the server, a moment after typing stops.
  useEffect(() => {
    if (!open || !session || q.trim().length < 2) {
      setFound([]);
      return;
    }
    const term = q.trim();
    const t = setTimeout(async () => {
      const tk = session.access_token;
      const [ps, is] = await Promise.allSettled([
        apiFetch<{ items: { id: string; name: string; area_name: string; city_name: string }[] }>(
          `/v1/parties?q=${encodeURIComponent(term)}&limit=5`, {}, tk),
        apiFetch<{ items: { id: string; sku: string; name: string }[] }>(
          `/v1/items?q=${encodeURIComponent(term)}&limit=5`, {}, tk),
      ]);
      const out: Result[] = [];
      if (ps.status === "fulfilled") {
        for (const p of ps.value.items || []) {
          out.push({ key: "c" + p.id, kind: "customer", label: p.name, hint: [p.area_name, p.city_name].filter(Boolean).join(", "),
            href: `/ops/customers?q=${encodeURIComponent(p.name)}` });
        }
      }
      if (is.status === "fulfilled") {
        for (const it of is.value.items || []) {
          out.push({ key: "i" + it.id, kind: "item", label: it.name, hint: it.sku, href: `/ops/items?q=${encodeURIComponent(it.sku)}` });
        }
      }
      setFound(out);
    }, 200);
    return () => clearTimeout(t);
  }, [q, open, session]);

  const results = useMemo(() => {
    const term = q.trim().toLowerCase();
    const pageHits: Result[] = pages
      .filter((p) => !term || p.label.toLowerCase().includes(term))
      .slice(0, term ? 5 : 8)
      .map((p) => ({ key: "p" + p.href + p.label, kind: "page", label: p.label, hint: "Page", href: p.href }));
    return [...pageHits, ...found];
  }, [q, pages, found]);

  if (!open) return null;

  const go = (r: Result | undefined) => {
    if (!r) return;
    setOpen(false);
    router.push(r.href);
  };

  return (
    <div className="no-print fixed inset-0 z-50 flex items-start justify-center bg-slate-950/40 px-4 pt-[12vh]" onClick={() => setOpen(false)}>
      <div
        role="dialog"
        aria-label="Search"
        className="w-full max-w-lg overflow-hidden rounded-2xl border border-slate-200 bg-white shadow-2xl"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-center gap-3 border-b border-slate-200 px-4 py-3">
          <Search className="h-4 w-4 text-slate-400" aria-hidden />
          <input
            ref={inputRef}
            value={q}
            onChange={(e) => {
              setQ(e.target.value);
              setCursor(0);
            }}
            onKeyDown={(e) => {
              if (e.key === "ArrowDown") {
                e.preventDefault();
                setCursor((c) => Math.min(c + 1, results.length - 1));
              } else if (e.key === "ArrowUp") {
                e.preventDefault();
                setCursor((c) => Math.max(c - 1, 0));
              } else if (e.key === "Enter") {
                e.preventDefault();
                go(results[cursor]);
              }
            }}
            placeholder="Search customers, items, pages…"
            aria-label="Search"
            className="flex-1 bg-transparent text-base outline-none placeholder:text-slate-400"
          />
          <kbd className="rounded border border-slate-200 px-1.5 text-[11px] text-slate-500">Esc</kbd>
        </div>
        <ul className="max-h-[50vh] overflow-y-auto py-2">
          {results.length === 0 && <li className="px-4 py-6 text-center text-sm text-slate-500">Nothing found</li>}
          {results.map((r, i) => {
            const Icon = r.kind === "customer" ? Store : r.kind === "item" ? Package : ArrowRight;
            return (
              <li key={r.key}>
                <button
                  onMouseEnter={() => setCursor(i)}
                  onClick={() => go(r)}
                  className={`flex w-full items-center gap-3 px-4 py-2.5 text-left text-sm ${i === cursor ? "bg-teal-50" : ""}`}
                >
                  <Icon className={`h-4 w-4 shrink-0 ${i === cursor ? "text-teal-700" : "text-slate-400"}`} aria-hidden />
                  <span className="min-w-0 flex-1 truncate font-medium text-slate-800">{r.label}</span>
                  <span className="shrink-0 text-[12px] text-slate-500">{r.hint}</span>
                </button>
              </li>
            );
          })}
        </ul>
      </div>
    </div>
  );
}
