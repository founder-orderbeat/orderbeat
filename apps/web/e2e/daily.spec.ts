import { test, expect, type Locator, type Page } from "@playwright/test";
import { call } from "./api";
import { as, state, unique, useSession, watch } from "./helpers";

// The office's and the reps' daily work, done the way a person does it: by
// clicking and typing. Each test makes its own customer or item, so they can
// run in any order, and each fails if the page logs an error on the way.

async function open(page: Page, role: string, path: string) {
  await useSession(page, role);
  const problems = watch(page);
  await page.goto(path);
  await page.waitForLoadState("networkidle");
  return problems;
}

async function newCustomer(fields: Record<string, unknown> = {}) {
  const name = (fields.name as string) || unique("Store");
  const r = await call("POST", "/v1/parties", await as("ADMIN"), {
    name, city_name: "Pune", area_name: "Kothrud", state_code: "29", credit_limit: 100000, ...fields, // fields may override any of these
  });
  expect(r.status, JSON.stringify(r.data)).toBe(201);
  return { id: r.data.id as string, name };
}

/** Fills the new order page: 2 boxes of Playwright Tea (₹2,400 a box, 5% GST). */
async function fillOrder(page: Page, customer: string) {
  await page.locator("main").getByRole("link", { name: "New order" }).click();
  await expect(page.getByRole("heading", { name: "New order", level: 1 })).toBeVisible();
  await expect(page.getByRole("button", { name: "Place order" })).toBeDisabled();
  await page.getByLabel("Customer", { exact: true }).fill(customer);
  await page.getByRole("button", { name: new RegExp(customer) }).click();
  await page.getByLabel("Item", { exact: true }).fill("Playwright Tea");
  await page.getByRole("button", { name: /Playwright Tea/ }).click();
  await page.getByLabel("Quantity in Box").fill("2");
}

async function pickCustomer(panel: Locator, name: string) {
  await panel.getByLabel(/^Customer/).fill(name);
  await panel.getByRole("button", { name: new RegExp(name) }).click();
}

const row = (page: Page, text: string) => page.locator("main tbody tr").filter({ hasText: text });

test.describe("orders", () => {
  test("place an order, see it in the list and print it", async ({ page }) => {
    const c = await newCustomer();
    const problems = await open(page, "ADMIN", "/ops/orders");
    await fillOrder(page, c.name);
    // 2 x 2,400 = 4,800, plus 5% GST = 5,040.
    await expect(page.getByText("Estimated total").locator("..")).toContainText("5,040");
    await page.getByLabel("Customer's PO no.").fill("PO-77");
    await page.getByRole("button", { name: "Place order" }).click();
    await expect(page.getByText(/^Order SO\/\S+ placed · ₹5,040/)).toBeVisible();
    await expect(page).toHaveURL(/\/ops\/orders$/);
    const r = row(page, c.name);
    await expect(r).toContainText("COMMITTED");
    await expect(r).toContainText("5,040");
    await r.getByRole("button", { name: "Print" }).click();
    const sheet = page.locator(".max-w-3xl");
    await expect(sheet).toContainText("SALES ORDER");
    await expect(sheet).toContainText("PO-77");
    await expect(sheet.getByRole("columnheader", { name: "CGST" })).toBeVisible();
    await expect(sheet.getByRole("columnheader", { name: "IGST" })).toHaveCount(0);
    expect(problems).toEqual([]);
  });

  test("a customer in another state is charged IGST", async ({ page }) => {
    const c = await newCustomer({ state_code: "27" });
    const problems = await open(page, "ADMIN", "/ops/orders");
    await fillOrder(page, c.name);
    await page.getByRole("button", { name: "Place order" }).click();
    await expect(page.getByText(/^Order SO\/\S+ placed/)).toBeVisible();
    await row(page, c.name).getByRole("button", { name: "Print" }).click();
    const sheet = page.locator(".max-w-3xl");
    await expect(sheet.getByRole("columnheader", { name: "IGST" })).toBeVisible();
    await expect(sheet.getByRole("columnheader", { name: "CGST" })).toHaveCount(0);
    expect(problems).toEqual([]);
  });

  test("an order over the credit limit waits, and the manager approves it", async ({ browser }) => {
    const c = await newCustomer({ credit_limit: 1000 });
    const rep = await browser.newPage();
    const repProblems = await open(rep, "FIELD_REP", "/ops/orders");
    await fillOrder(rep, c.name);
    await expect(rep.getByText(/over their credit limit/)).toBeVisible();
    await rep.getByRole("button", { name: "Place order" }).click();
    await expect(rep.getByText(/saved and waiting for approval/)).toBeVisible();
    await expect(row(rep, c.name)).toContainText("PENDING_APPROVAL");
    expect(repProblems).toEqual([]);

    const mgr = await browser.newPage();
    const problems = await open(mgr, "SALES_MGR", "/ops/orders");
    await row(mgr, c.name).getByRole("button", { name: "Approve" }).click();
    await expect(mgr.getByText("Voucher approved & queued.")).toBeVisible();
    await expect(row(mgr, c.name)).toContainText("COMMITTED");
    expect(problems).toEqual([]);
    await rep.close();
    await mgr.close();
  });

  test("a rep cannot approve their own order", async ({ page }) => {
    const c = await newCustomer({ credit_limit: 1000 });
    await open(page, "FIELD_REP", "/ops/orders");
    await fillOrder(page, c.name);
    await page.getByRole("button", { name: "Place order" }).click();
    await expect(page.getByText(/saved and waiting for approval/)).toBeVisible();
    const approve = row(page, c.name).getByRole("button", { name: "Approve" });
    if (await approve.count()) await approve.click();
    await page.reload();
    await expect(row(page, c.name)).toContainText("PENDING_APPROVAL");
  });

  test("cancel an order before it reaches Tally", async ({ page }) => {
    const c = await newCustomer();
    const problems = await open(page, "ADMIN", "/ops/orders");
    await fillOrder(page, c.name);
    await page.getByRole("button", { name: "Place order" }).click();
    await expect(row(page, c.name)).toContainText("COMMITTED");
    page.once("dialog", (d) => void d.accept("Customer changed mind"));
    await row(page, c.name).getByRole("button", { name: "Cancel" }).click();
    await expect(page.getByText(/^Cancelled SO\//)).toBeVisible();
    await expect(row(page, c.name)).toContainText("CANCELLED");
    expect(problems).toEqual([]);
  });

  test("delivery staff are not offered new orders", async ({ page }) => {
    await open(page, "DELIVERY_EXEC", "/ops/orders");
    await expect(page.getByRole("link", { name: "New order" })).toHaveCount(0);
    await page.goto("/ops/orders/new");
    await expect(page).toHaveURL(/\/ops\/orders$/);
  });
});

test.describe("payments", () => {
  test("record a UPI payment", async ({ page }) => {
    const c = await newCustomer();
    const problems = await open(page, "ACCOUNTANT", "/ops/payments");
    await page.getByRole("button", { name: "Record payment" }).click();
    const panel = page.getByRole("dialog", { name: "Record payment" });
    await pickCustomer(panel, c.name);
    await panel.getByRole("button", { name: "Save payment" }).click();
    await expect(panel.getByText("Enter the amount received")).toBeVisible();
    await panel.getByLabel(/^Amount/).fill("1500");
    await panel.getByLabel(/UPI reference/).fill("123456789012");
    await panel.getByRole("button", { name: "Save payment" }).click();
    await expect(page.getByText(/^Payment RCT\S* recorded/)).toBeVisible();
    await expect(panel).toHaveCount(0);
    await expect(row(page, c.name)).toContainText("1,500");
    expect(problems).toEqual([]);
  });

  test("a cheque needs its number", async ({ page }) => {
    const c = await newCustomer();
    const problems = await open(page, "ACCOUNTANT", "/ops/payments");
    await page.getByRole("button", { name: "Record payment" }).click();
    const panel = page.getByRole("dialog", { name: "Record payment" });
    await pickCustomer(panel, c.name);
    await panel.getByLabel(/^Amount/).fill("900");
    await panel.getByLabel("Paid by").selectOption("CHEQUE");
    await panel.getByRole("button", { name: "Save payment" }).click();
    await expect(panel.getByText("Enter the cheque number")).toBeVisible();
    await panel.getByLabel(/^Cheque no/).fill("004512");
    await panel.getByRole("button", { name: "Save payment" }).click();
    await expect(page.getByText(/^Payment RCT\S* recorded/)).toBeVisible();
    expect(problems).toEqual([]);
  });
});

test.describe("items", () => {
  for (const rate of ["0", "40"]) {
    test(`add an item at ${rate}% GST`, async ({ page }) => {
      const name = unique("Item");
      const problems = await open(page, "ADMIN", "/ops/items");
      await page.getByRole("button", { name: "New item" }).click();
      const panel = page.getByRole("dialog", { name: "New item" });
      await panel.getByRole("button", { name: "Save item" }).click();
      await expect(panel.getByText("Enter the item name")).toBeVisible();
      await panel.getByLabel(/^Item name/).fill(name);
      await panel.getByLabel(/^Selling rate/).fill("120");
      await panel.getByLabel("GST rate").selectOption(rate);
      await panel.getByRole("button", { name: "Save item" }).click();
      await expect(page.getByText(new RegExp(`^Added ${name}`))).toBeVisible();
      const r = await call("GET", `/v1/items?q=${encodeURIComponent(name)}`, await as("ADMIN"));
      expect(r.data.items.find((i: any) => i.name === name)?.gst_rate).toBe(Number(rate));
      expect(problems).toEqual([]);
    });
  }
});

test.describe("customers", () => {
  test("edit a customer: a mistake is pointed out, a fix is kept", async ({ page }) => {
    const c = await newCustomer();
    const problems = await open(page, "ADMIN", `/ops/customers?q=${encodeURIComponent(c.name)}`);
    await row(page, c.name).first().click();
    const panel = page.getByRole("dialog", { name: new RegExp(c.name) });
    const save = panel.getByRole("button", { name: "Save changes" });
    await expect(save).toBeDisabled();
    await panel.getByLabel("PIN code").fill("4110");
    await save.click();
    await expect(panel.getByText("PIN code is 6 digits")).toBeVisible();
    await panel.getByLabel("PIN code").fill("411038");
    await panel.getByLabel("Contact person").fill("Ravi");
    await save.click();
    await expect(panel).toHaveCount(0);
    await expect(page.getByText(/^Saved/)).toBeVisible();
    await page.reload();
    await row(page, c.name).first().click();
    await expect(panel.getByLabel("PIN code")).toHaveValue("411038");
    await expect(panel.getByLabel("Contact person")).toHaveValue("Ravi");
    expect(problems).toEqual([]);
  });

  test("a rep does not see tax and credit fields", async ({ page }) => {
    const c = await newCustomer();
    await open(page, "FIELD_REP", `/ops/customers?q=${encodeURIComponent(c.name)}`);
    await row(page, c.name).first().click();
    const panel = page.getByRole("dialog", { name: new RegExp(c.name) });
    await expect(panel.getByLabel("Shop name")).toBeVisible();
    for (const label of ["GSTIN", "PAN", "Credit limit"]) await expect(panel.getByLabel(label)).toHaveCount(0);
  });

  test("closing a half-filled panel asks first", async ({ page }) => {
    const problems = await open(page, "ADMIN", "/ops/customers");
    await page.getByRole("button", { name: "New customer" }).click();
    const panel = page.getByRole("dialog", { name: "New customer" });
    await panel.getByLabel(/^Shop name/).fill("Half typed");
    page.once("dialog", (d) => void d.dismiss());
    await panel.getByRole("button", { name: "Close" }).click();
    await expect(panel.getByLabel(/^Shop name/)).toHaveValue("Half typed");
    page.once("dialog", (d) => void d.accept());
    await panel.getByRole("button", { name: "Close" }).click();
    await expect(panel).toHaveCount(0);
    // Nothing typed: closes without asking.
    await page.getByRole("button", { name: "New customer" }).click();
    await page.keyboard.press("Escape");
    await expect(panel).toHaveCount(0);
    expect(problems).toEqual([]);
  });

  test("the shop reorders from its WhatsApp link, without signing in", async ({ page }) => {
    const c = await newCustomer();
    const rep = await as("FIELD_REP");
    const o = await call("POST", "/v1/orders", rep, { party_id: c.id, lines: [{ sku: "PW-TEA", boxes: 1 }] });
    expect(o.status, JSON.stringify(o.data)).toBeLessThan(300);
    const link = await call("POST", `/v1/parties/${c.id}/reorder-link`, rep, {});
    const problems = watch(page);
    await page.goto(`/r/${link.data.token}`);
    await expect(page.getByRole("heading", { level: 1 })).toContainText(c.name);
    await page.getByRole("button", { name: "More Playwright Tea" }).click();
    await page.getByRole("button", { name: /Place order/ }).click();
    await expect(page.getByText(/Order SO\/\S+ (placed|received)/)).toBeVisible();
    expect(problems).toEqual([]);
  });
});

test.describe("live map", () => {
  test.beforeEach(async ({ page }) => {
    // No calls to OpenStreetMap from tests: every map tile is a blank picture.
    const blank = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==", "base64");
    await page.route(/tile\.openstreetmap\.org/, (r) => r.fulfill({ contentType: "image/png", body: blank }));
  });

  test("leaving while it zooms does not crash the page", async ({ page }) => {
    await newCustomer({ geo_lat: 18.5074, geo_lng: 73.8077 });
    const problems = await open(page, "ADMIN", "/ops/presence");
    for (let i = 0; i < 4; i++) {
      await expect(page.locator(".leaflet-overlay-pane path").first()).toBeAttached();
      // In one step in the page, so the app navigates while the zoom animation runs.
      const zooming = await page.evaluate(async () => {
        document.querySelector<HTMLElement>(".leaflet-control-zoom-out")!.click();
        let seen = false;
        for (let n = 0; n < 20 && !seen; n++) {
          await new Promise((r) => requestAnimationFrame(r));
          seen = !!document.querySelector(".leaflet-zoom-anim");
        }
        document.querySelector<HTMLElement>('aside a[href="/ops/payments"]')!.click();
        return seen;
      });
      expect(zooming, "the zoom was still running when the page was left").toBe(true);
      await expect(page).toHaveURL(/payments/);
      await page.waitForTimeout(600); // the animation's own timer is 250 ms
      await page.evaluate(() => document.querySelector<HTMLElement>('aside a[href="/ops/presence"]')!.click());
      await expect(page).toHaveURL(/presence/);
    }
    expect(problems).toEqual([]);
  });

  test("a switch hides and shows its pins and keeps the map", async ({ page }) => {
    await newCustomer({ geo_lat: 18.5074, geo_lng: 73.8077 });
    const problems = await open(page, "ADMIN", "/ops/presence");
    const pins = page.locator(".leaflet-overlay-pane path");
    await expect(pins.first()).toBeAttached();
    await page.locator(".leaflet-container").evaluate((n) => ((n as any).dataset.mark = "same"));
    await page.getByLabel("Outlets").uncheck();
    await expect(pins).toHaveCount(0);
    await page.getByLabel("Outlets").check();
    await expect(pins.first()).toBeAttached();
    await expect(page.locator('.leaflet-container[data-mark="same"]')).toHaveCount(1);
    expect(problems).toEqual([]);
  });

  test("a shop name with HTML in it is shown as text", async ({ page }) => {
    const evil = `<img src=x onerror="window.__hacked=1"> ${unique("Shop")}`;
    await newCustomer({ name: evil, geo_lat: 18.6, geo_lng: 73.9 });
    await open(page, "ADMIN", "/ops/presence");
    const pins = page.locator(".leaflet-overlay-pane path.leaflet-interactive");
    await expect(pins.first()).toBeAttached();
    const n = await pins.count();
    let shown = false;
    for (let i = 0; i < n && !shown; i++) {
      await pins.nth(i).dispatchEvent("click");
      const popup = page.locator(".leaflet-popup-content");
      if (await popup.count()) shown = ((await popup.last().textContent()) || "").includes("<img src=x");
    }
    expect(shown, "the name appears in a popup as plain text").toBe(true);
    expect(await page.evaluate(() => (window as any).__hacked)).toBeUndefined();
  });
});

test("a rep claims an expense and the manager approves it", async ({ browser }) => {
  const note = unique("Trip");
  const rep = await browser.newPage();
  const repProblems = await open(rep, "FIELD_REP", "/ops/expenses");
  await rep.getByPlaceholder("Amount ₹ *").fill("345");
  await rep.getByPlaceholder("Notes (route, bill ref)").fill(note);
  await rep.getByRole("button", { name: "Submit Claim" }).click();
  await expect(rep.getByText("Expense claim submitted")).toBeVisible();
  await expect(row(rep, note)).toContainText("PENDING_APPROVAL");
  expect(repProblems).toEqual([]);
  const list = await call("GET", "/v1/expenses", await as("SALES_MGR"));
  const pending = list.data.items.filter((e: any) => e.approval_state === "PENDING_APPROVAL").length;
  expect(pending).toBeGreaterThan(0);

  const mgr = await browser.newPage();
  const problems = await open(mgr, "SALES_MGR", "/ops/expenses");
  const approve = mgr.getByRole("button", { name: "Approve" });
  await expect(approve).toHaveCount(pending);
  await approve.first().click();
  await expect(mgr.getByText("Expense approved")).toBeVisible();
  await expect(approve).toHaveCount(pending - 1);
  expect(problems).toEqual([]);
  await rep.close();
  await mgr.close();
});

test("search finds a customer and opens it", async ({ page }) => {
  const c = await newCustomer();
  const problems = await open(page, "ADMIN", "/ops");
  await page.getByRole("button", { name: /Search customers/ }).click();
  const search = page.getByRole("dialog", { name: "Search" });
  await search.getByRole("textbox").fill(c.name);
  await search.getByRole("button", { name: new RegExp(c.name) }).click();
  await expect(page).toHaveURL(/\/ops\/customers/);
  await expect(row(page, c.name).first()).toBeVisible();
  expect(problems).toEqual([]);
});

test("search reaches past the first page, and a payment can be taken there", async ({ page }) => {
  const admin = await as("ADMIN");
  const c = await newCustomer({ name: unique("ZZ Last Store"), area_name: "Zebra Lane" });
  for (let i = 0; i < 26; i++) {
    const r = await call("POST", "/v1/parties", admin, { name: unique("AA Store"), city_name: "Pune", area_name: "Aundh", state_code: "29" });
    expect(r.status, JSON.stringify(r.data)).toBe(201);
  }
  const problems = await open(page, "ADMIN", "/ops/customers");
  await expect(row(page, c.name)).toHaveCount(0); // on a later page
  await page.getByLabel("Search", { exact: true }).fill("zebra lane");
  await expect(row(page, c.name)).toBeVisible();
  await page.getByLabel("Search", { exact: true }).fill("no such shop");
  await expect(page.getByText("Nothing found for “no such shop”.")).toBeVisible();

  await page.goto("/ops/payments");
  await page.getByRole("button", { name: "Record payment" }).click();
  const panel = page.getByRole("dialog", { name: "Record payment" });
  await panel.getByLabel(/^Amount/).fill("700");
  await panel.getByRole("button", { name: "Save payment" }).click();
  await expect(panel.getByText("Choose the customer")).toBeVisible();
  await pickCustomer(panel, c.name);
  await panel.getByRole("button", { name: "Save payment" }).click();
  await expect(page.getByText(/^Payment RCT\S* recorded/)).toBeVisible();
  await expect(row(page, c.name)).toContainText("700");
  expect(problems).toEqual([]);
});

test("a message in team chat reaches a colleague", async ({ browser }) => {
  const text = unique("Hello");
  const rep = await browser.newPage();
  await open(rep, "FIELD_REP", "/ops/chat");
  await rep.getByPlaceholder(/^Message #/).fill(text);
  await rep.getByRole("button", { name: "Send" }).click();
  await expect(rep.getByText(text)).toBeVisible();
  const mgr = await browser.newPage();
  const problems = await open(mgr, "SALES_MGR", "/ops/chat");
  await expect(mgr.getByText(text)).toBeVisible();
  expect(problems).toEqual([]);
  await rep.close();
  await mgr.close();
});

test("no company's name leaks into another's workspace", async ({ page }) => {
  const problems = await open(page, "ADMIN", "/ops/customers");
  await expect(page.getByText(state().legal).first()).toBeAttached();
  await expect(page.getByText("Sharma General Stores")).toHaveCount(0);
  expect(problems).toEqual([]);
});

test("invoices made in OrderBeat: part of an order, then the rest", async ({ page }) => {
  const admin = await as("ADMIN");
  const c = await newCustomer();
  try {
    const problems = await open(page, "ADMIN", "/ops/invoicing");
    await expect(page.getByLabel(/^In Tally/)).toBeChecked();
    await page.getByLabel(/^In OrderBeat/).check();
    await page.getByRole("button", { name: "Save", exact: true }).click();
    await expect(page.getByText("Saved.")).toBeVisible();

    await page.goto("/ops/orders");
    await fillOrder(page, c.name);
    await page.getByRole("button", { name: "Place order" }).click();
    await row(page, c.name).getByRole("button", { name: "Make invoice" }).click();
    const panel = page.getByRole("dialog");
    const box = panel.getByLabel(/^Bill Playwright Tea/);
    const all = Number(await box.inputValue());
    await box.fill(String(all + 1));
    await expect(panel.getByRole("button", { name: "Make invoice" })).toBeDisabled();
    await box.fill(String(all / 2));
    await panel.getByRole("button", { name: "Make invoice" }).click();
    await expect(page.getByText(/^Invoice OB\/\S+ made · ₹2,520/)).toBeVisible();
    await expect(row(page, c.name)).toContainText("Part billed");
    await expect(row(page, c.name).getByRole("button", { name: "Cancel" })).toHaveCount(0);

    await row(page, c.name).getByRole("button", { name: "Make invoice" }).click();
    await page.getByRole("dialog").getByRole("button", { name: "Make invoice" }).click();
    await expect(row(page, c.name)).toContainText("Billed");
    await expect(row(page, c.name).getByRole("button", { name: "Make invoice" })).toHaveCount(0);

    await page.getByRole("button", { name: /^Invoices \(/ }).click();
    const bill = row(page, c.name).first();
    await bill.getByRole("button", { name: "Print" }).click();
    const sheet = page.locator(".max-w-3xl");
    await expect(sheet).toContainText("TAX INVOICE");
    await expect(sheet).toContainText("2,520.00");
    await expect(sheet).toContainText(/Order: SO\//);
    await sheet.getByRole("button", { name: "Close" }).click();

    // Its e-invoice: not connected yet, and the customer has no GSTIN.
    await bill.getByRole("button", { name: /^OB\// }).click();
    const opened = page.getByRole("dialog");
    await expect(opened.getByRole("heading", { name: "E-invoice" })).toBeVisible();
    await opened.getByRole("button", { name: "Download file for GST portal" }).click();
    await expect(opened.getByText(/has no GSTIN/)).toBeVisible();
    // The refusal above is expected: the browser logs it as an error.
    expect(problems.splice(0).filter((p) => !p.includes("422"))).toEqual([]);
    await opened.getByRole("button", { name: "Close" }).click();

    page.once("dialog", (d) => void d.accept("Wrong quantity"));
    await bill.getByRole("button", { name: "Cancel" }).click();
    await expect(page.getByText(/^Cancelled OB\//)).toBeVisible();
    await page.getByRole("button", { name: /^Orders \(/ }).click();
    await expect(row(page, c.name)).toContainText("Part billed");
    expect(problems).toEqual([]);
  } finally {
    await call("PUT", "/v1/invoicing", admin, { place: "TALLY" });
  }
});

test("conflicting edits and order fields pages", async ({ page }) => {
  const problems = await open(page, "ADMIN", "/ops/sync/conflicts");
  await expect(page.getByText("Nothing to settle.")).toBeVisible();
  await page.goto("/ops/order-fields");
  await page.getByRole("button", { name: "Add field" }).click();
  await page.getByLabel("Keep in Tally too?").selectOption("FROM_TALLY");
  await expect(page.getByLabel(/^Field name in Tally/)).toBeVisible();
  expect(problems).toEqual([]);
});

test.describe("Tally fields", () => {
  test("switch a field on and off, and add the company's own", async ({ page }) => {
    const problems = await open(page, "ADMIN", "/ops/sync/fields");
    const mrp = page.getByLabel("Sync MRP", { exact: true });
    await expect(mrp).toHaveValue("OFF");
    await mrp.selectOption("FROM_TALLY");
    await expect(page.getByText("MRP: From Tally. It applies on the next sync.")).toBeVisible();
    await mrp.selectOption("OFF");
    await expect(page.getByText("MRP is off. Nothing was deleted.")).toBeVisible();

    const name = unique("Rack").replace(/ /g, "");
    await page.getByLabel("Name in Tally").fill(name);
    await page.getByRole("button", { name: "Add", exact: true }).click();
    const sync = page.getByLabel(`Sync ${name}`, { exact: true });
    await expect(sync).toHaveValue("OFF");
    await sync.selectOption("FROM_TALLY");
    await expect(page.getByText(`${name}: From Tally.`)).toBeVisible();
    // It shows on the item, where the office can fill it in.
    await page.goto("/ops/items");
    await row(page, "PW-TEA").click();
    const panel = page.getByRole("dialog");
    await panel.getByLabel(name, { exact: true }).fill("A1");
    await panel.getByRole("button", { name: "Save changes" }).click();
    await expect(panel).toBeHidden();
    await row(page, "PW-TEA").click();
    await expect(page.getByRole("dialog").getByLabel(name, { exact: true })).toHaveValue("A1");
    // Off: gone from the item.
    await page.goto("/ops/sync/fields");
    await page.getByLabel(`Sync ${name}`, { exact: true }).selectOption("OFF");
    await expect(page.getByText(`${name} is off.`)).toBeVisible();
    await page.goto("/ops/items");
    await row(page, "PW-TEA").click();
    await expect(page.getByRole("dialog").getByLabel("Brand")).toBeVisible();
    await expect(page.getByRole("dialog").getByLabel(name, { exact: true })).toHaveCount(0);
    expect(problems).toEqual([]);
  });

  test("shows the differences before changing Tally", async ({ page }) => {
    // Sent by default, so switch it off first.
    const token = await as("ADMIN");
    await call("PUT", "/v1/tally/fields/std.CUSTOMER.pincode", token, { mode: "OFF" });
    const c = await newCustomer({ pincode: "560001" });
    const problems = await open(page, "ADMIN", "/ops/sync/fields");
    await page.getByLabel("Sync PIN code", { exact: true }).selectOption("TO_TALLY");
    const ask = page.getByRole("alertdialog");
    await expect(ask).toContainText(c.name);
    await ask.getByRole("button", { name: "Cancel" }).click();
    await expect(page.getByLabel("Sync PIN code", { exact: true })).toHaveValue("OFF");
    await page.getByLabel("Sync PIN code", { exact: true }).selectOption("TO_TALLY");
    await ask.getByRole("button", { name: "Turn on" }).click();
    await expect(page.getByLabel("Sync PIN code", { exact: true })).toHaveValue("TO_TALLY");
    expect(problems).toEqual([]);
  });
});
