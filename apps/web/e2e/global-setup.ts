import fs from "node:fs";
import path from "node:path";
import { call, signIn } from "./api";

// Creates one company with a person in every role, a customer, an item and an
// order, and saves who is who to .state.json for the tests.
export const STATE = path.join(__dirname, ".state.json");
export const ROLES = ["ADMIN", "SALES_MGR", "ACCOUNTANT", "FIELD_REP", "DELIVERY_EXEC", "WAREHOUSE"];

export default async function globalSetup() {
  const run = Date.now().toString(36).toUpperCase().slice(-6);
  const ws = "PW" + run;
  const sa = await signIn("QS-PLATFORM", "+91-90000-00001");
  const phone = (n: number) => `+91-76000-${String(n).padStart(5, "0")}`;
  let r = await call("POST", "/v1/super-admin/tenants", sa.access_token, {
    workspace_code: ws, legal_name: "Playwright Traders " + run, admin_name: "PW Admin", admin_phone: phone(1), state_code: "29",
  });
  if (r.status !== 201) throw new Error("onboard: " + JSON.stringify(r.data));
  const admin = await signIn(ws, phone(1));
  const flags = await call("GET", "/v1/admin/feature-flags", admin.access_token);
  for (const [k, on] of Object.entries((flags.data?.flags || {}) as Record<string, boolean>)) {
    if (!on) await call("PUT", "/v1/admin/feature-flags", admin.access_token, { flag_key: k, enabled: true });
  }
  const people: Record<string, { phone: string; id?: string }> = { ADMIN: { phone: phone(1) } };
  for (let i = 1; i < ROLES.length; i++) {
    r = await call("POST", "/v1/admin/users", admin.access_token, { full_name: "PW " + ROLES[i].replace("_", " "), phone_e164: phone(i + 1), role: ROLES[i] });
    if (r.status !== 201) throw new Error("user: " + JSON.stringify(r.data));
    people[ROLES[i]] = { phone: phone(i + 1), id: r.data?.user_id };
  }
  r = await call("POST", "/v1/parties", admin.access_token, { party_code: "PW-C1", name: "Playwright Stores", city_name: "Pune", area_name: "Kothrud", state_code: "29", credit_limit: 100000 });
  const partyId = r.data?.id;
  await call("POST", "/v1/items", admin.access_token, { sku: "PW-TEA", name: "Playwright Tea", stock_group: "Beverages", gst_rate: 5, box_qty: 24, wholesale_rate: 2400, opening_boxes: 50 });
  // The rep is on the sales manager's team: managers see and approve only their own team.
  r = await call("POST", "/v1/admin/users/assign-manager", admin.access_token, { manager_user_id: people.SALES_MGR.id, user_ids: [people.FIELD_REP.id] });
  if (r.status !== 200) throw new Error("team: " + JSON.stringify(r.data));
  const rep = await signIn(ws, people.FIELD_REP.phone);
  await call("POST", "/v1/orders", rep.access_token, { party_id: partyId, lines: [{ sku: "PW-TEA", boxes: 2 }] });
  fs.writeFileSync(STATE, JSON.stringify({ workspace: ws, legal: "Playwright Traders " + run, people }, null, 2));
}
