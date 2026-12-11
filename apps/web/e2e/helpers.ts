import fs from "node:fs";
import type { Page } from "@playwright/test";
import { signIn } from "./api";
import { STATE } from "./global-setup";

export const state = () => JSON.parse(fs.readFileSync(STATE, "utf8")) as { workspace: string; legal: string; people: Record<string, { phone: string; id?: string }> };

// Puts a signed-in session where the app keeps it, as the sign-in page does.
export async function useSession(page: Page, role: string) {
  const s = state();
  const auth = await signIn(s.workspace, s.people[role].phone);
  const session = { ...auth, workspace_code: s.workspace, legal_name: s.legal };
  await page.addInitScript((v) => localStorage.setItem("orderbeat_web_session_v2", v), JSON.stringify(session));
}

// Watches a page for what a person would call broken.
export function watch(page: Page) {
  const problems: string[] = [];
  page.on("pageerror", (e) => problems.push("script error: " + e.message));
  page.on("console", (m) => {
    if (m.type() === "error" && !/favicon|Download the React DevTools|net::ERR_ABORTED/.test(m.text())) problems.push("console: " + m.text());
  });
  page.on("response", (r) => {
    if (r.url().includes("/v1/") && r.status() >= 500) problems.push(`server error ${r.status()} on ${new URL(r.url()).pathname}`);
  });
  return problems;
}

/** Signs a person in for calls to the API (to set things up). */
export const as = async (role: string) => {
  const s = state();
  return (await signIn(s.workspace, s.people[role].phone)).access_token;
};

/** A name no other test run uses. */
export const unique = (name: string) => `${name} ${Date.now().toString(36)}${Math.floor(Math.random() * 1296).toString(36)}`.toUpperCase();
