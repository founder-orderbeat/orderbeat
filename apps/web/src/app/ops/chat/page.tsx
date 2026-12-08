"use client";

import { useCallback, useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { Send } from "lucide-react";
import { AppShell } from "@/components/AppShell";
import { useAuth } from "@/lib/auth-context";
import { apiFetch } from "@/lib/api";

const CHANNELS = ["GENERAL", "SALES", "DISPATCH"] as const;

export default function OpsChatPage() {
  const router = useRouter();
  const { session, loading } = useAuth();
  const [channel, setChannel] = useState<(typeof CHANNELS)[number]>("GENERAL");
  const [messages, setMessages] = useState<any[]>([]);
  const [body, setBody] = useState("");

  const load = useCallback(async () => {
    if (!session) return;
    try {
      const res = await apiFetch<{ items: any[] }>(`/v1/chat/messages?channel=${channel}`, {}, session.access_token);
      setMessages(res.items || []);
    } catch { /* ignore */ }
  }, [session, channel]);

  useEffect(() => {
    if (!loading && !session) router.replace("/");
    else void load();
  }, [loading, session, router, load]);

  useEffect(() => {
    if (loading || !session) return;
    const id = window.setInterval(() => {
      if (document.visibilityState === "visible") void load();
    }, 8000);
    return () => window.clearInterval(id);
  }, [loading, session, load]);

  return (
    <AppShell
      title="Internal Team Chat"
      subtitle="Coordinate dispatch, beat updates, and stock availability with your field & warehouse teams"
    >
      {session && (
        <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs">
          <div className="mb-4 flex flex-wrap gap-2 border-b border-slate-200 pb-3">
            {CHANNELS.map((ch) => (
              <button
                key={ch}
                type="button"
                onClick={() => setChannel(ch)}
                className={`rounded-lg px-3 py-1.5 text-xs font-semibold ${
                  channel === ch ? "bg-brand-navy text-white" : "bg-slate-100 text-slate-700 hover:bg-slate-200"
                }`}
              >
                # {ch}
              </button>
            ))}
          </div>

          <div className="mb-4 h-[360px] space-y-2.5 overflow-y-auto rounded-xl border border-slate-200 bg-slate-50 p-4">
            {messages.length === 0 ? (
              <div className="text-center text-xs text-slate-400">No messages in #{channel} yet. Start the conversation!</div>
            ) : (
              messages.map((m) => (
                <div
                  key={m.id}
                  className={`rounded-xl border px-3.5 py-2.5 text-xs ${
                    m.sender_id === session.user_id
                      ? "ml-auto max-w-lg border-teal-200 bg-teal-50"
                      : "max-w-lg border-slate-200 bg-white"
                  }`}
                >
                  <div className="flex items-center justify-between gap-3">
                    <span className="font-bold text-brand-navy">
                      {m.sender_name} <span className="font-mono text-[12px] text-slate-400">({m.sender_role})</span>
                    </span>
                    <span className="font-mono text-[12px] text-slate-400">
                      {String(m.created_at).slice(11, 16)}
                    </span>
                  </div>
                  <div className="mt-1 text-slate-800">{m.body}</div>
                </div>
              ))
            )}
          </div>

          <form
            onSubmit={async (e) => {
              e.preventDefault();
              if (!body.trim()) return;
              await apiFetch(
                "/v1/chat/messages",
                { method: "POST", body: JSON.stringify({ channel, body: body.trim() }) },
                session.access_token
              );
              setBody("");
              void load();
            }}
            className="flex gap-2"
          >
            <input
              value={body}
              onChange={(e) => setBody(e.target.value)}
              placeholder={`Message #${channel}...`}
              className="flex-1 rounded-xl border border-slate-300 px-3.5 py-2.5 text-xs"
            />
            <button
              type="submit"
              className="inline-flex items-center gap-1.5 rounded-xl bg-brand-navy px-4 py-2.5 text-xs font-semibold text-white hover:bg-slate-800"
            >
              <Send className="h-3.5 w-3.5" /> Send
            </button>
          </form>
        </div>
      )}
    </AppShell>
  );
}
