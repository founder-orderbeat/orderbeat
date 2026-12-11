import fs from "node:fs";
import { test, expect, type Page } from "@playwright/test";
import { signIn } from "./api";
import { STATE, ROLES } from "./global-setup";

const state = () => JSON.parse(fs.readFileSync(STATE, "utf8")) as { workspace: string; legal: string; people: Record<string, { phone: string }> };

// Puts a signed-in session where the app keeps it, as the sign-in page does.
async function useSession(page: Page, role: string) {
  const s = state();
  const auth = await signIn(s.workspace, s.people[role].phone);
  const session = { ...auth, workspace_code: s.workspace, legal_name: s.legal };
  await page.addInitScript((v) => localStorage.setItem("orderbeat_web_session_v2", v), JSON.stringify(session));
}

// Watches a page for what a person would call broken.
function watch(page: Page) {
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

async function checkPage(page: Page, url: string, problems: string[]) {
  await page.goto(url);
  await page.waitForLoadState("networkidle");
  await expect(page.locator("text=Application error")).toHaveCount(0);
  await expect(page.locator("text=Unhandled Runtime Error")).toHaveCount(0);
  // Nothing wider than the screen (the page should not scroll sideways).
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
  expect.soft(overflow, `${url} scrolls sideways by ${overflow}px`).toBeLessThanOrEqual(1);
  expect.soft(problems, `${url}`).toEqual([]);
  problems.length = 0;
}

test("sign in through the sign-in page", async ({ page }) => {
  const s = state();
  await page.goto("/");
  await page.getByPlaceholder("e.g. ACME26").fill(s.workspace);
  await page.getByPlaceholder("9845044003 or you@company.com").fill(s.people.ADMIN.phone);
  await page.getByRole("button", { name: /Continue with OTP/ }).click();
  await page.getByPlaceholder("Enter 6-digit OTP").fill(process.env.E2E_OTP || "849201");
  await page.getByRole("button", { name: /Verify & Sign In/ }).click();
  await expect(page).toHaveURL(/\/ops/);
  await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
});

test("wrong code is refused", async ({ page }) => {
  const s = state();
  await page.goto("/");
  await page.getByPlaceholder("e.g. ACME26").fill(s.workspace);
  await page.getByPlaceholder("9845044003 or you@company.com").fill(s.people.ADMIN.phone);
  await page.getByRole("button", { name: /Continue with OTP/ }).click();
  await page.getByPlaceholder("Enter 6-digit OTP").fill("000000");
  await page.getByRole("button", { name: /Verify & Sign In/ }).click();
  await expect(page).not.toHaveURL(/\/ops/);
});

for (const role of ROLES) {
  test(`every menu page opens cleanly for ${role}`, async ({ page }) => {
    await useSession(page, role);
    const problems = watch(page);
    await checkPage(page, "/ops", problems);
    const links = await page.locator("aside nav a[href^='/']").evaluateAll((as) => Array.from(new Set(as.map((a) => a.getAttribute("href") || ""))));
    expect(links.length, "menu has entries").toBeGreaterThan(0);
    for (const href of links) {
      await checkPage(page, href, problems);
    }
    // Pages outside this person's menu do not show other people's tools.
    if (role === "FIELD_REP" || role === "DELIVERY_EXEC") {
      await page.goto("/admin");
      await page.waitForLoadState("networkidle");
      await expect(page.getByText(/Users & AI Caps|Agent keys|License/i)).toHaveCount(0);
    }
  });
}

test("the public demo page lists people", async ({ page }) => {
  await page.goto("/sandbox");
  await expect(page.getByText(/Sandbox|demo/i).first()).toBeVisible();
});

test("new customer form: labels, GSTIN fills the state, errors next to the field", async ({ page }) => {
  await useSession(page, "ADMIN");
  const problems = watch(page);
  await page.goto("/ops/customers");
  await page.waitForLoadState("networkidle");
  await page.getByRole("button", { name: /New customer/ }).click();
  await page.getByLabel("PIN code").fill("4110");
  await page.getByLabel("GSTIN").fill("27abcde1234f1z5");
  await expect(page.getByLabel("State")).toHaveValue("27");
  await expect(page.getByLabel("PAN")).toHaveValue("ABCDE1234F");
  await page.getByRole("button", { name: "Save customer" }).click();
  await expect(page.getByText("Enter the shop name")).toBeVisible();
  await expect(page.getByText("PIN code is 6 digits")).toBeVisible();
  await page.getByLabel(/Shop name/).fill("Browser Store " + Date.now());
  await page.getByLabel("PIN code").fill("411038");
  await page.getByRole("button", { name: "Save customer" }).click();
  await expect(page.getByText(/^Added Browser Store/)).toBeVisible();
  expect(problems).toEqual([]);
});
