import React, { useEffect, useState } from "react";
import {
  View,
  Text,
  TextInput,
  TouchableOpacity,
  ScrollView,
  StyleSheet,
  Alert,
  RefreshControl,
  Linking,
} from "react-native";
import * as Location from "expo-location";
import * as ImagePicker from "expo-image-picker";
import { fmtINR, mobileFetch, MobileSession, uploadPhotoBinary } from "../lib/api";
import { checkPerimeter } from "../lib/geofence";
import { BootstrapBundle, CachedItem, CachedParty, CachedSlab, SQLiteMasterCache } from "../lib/masterCache";
import { computeOrderPreview } from "../lib/pricing";
import { breakdown, factorOf, formatQty, toBase, toQuantities, UnitInfo, unitInfoOf } from "../lib/units";
import * as SecureStore from "expo-secure-store";
import { Lang, t } from "../lib/i18n";
import { PartyPlan, PlanLine, RepPlan } from "../lib/plan";
import { rank } from "../lib/search";
import { PlanPanel } from "../components/PlanPanel";
import { OrderField, OrderFields, orderFieldProblem } from "../components/OrderFields";
import { ReturnForm } from "../components/ReturnForm";
import { CompanyLogo } from "../components/CompanyLogo";
import { TokenSource, WAL_TTL_MS, WalEntry, WalQueue } from "../lib/wal";

const IS_DEV = typeof __DEV__ !== "undefined" ? __DEV__ : process.env.NODE_ENV !== "production";


const WAL_STATUS_LABELS: Record<WalEntry["status"], string> = {
  WAL_QUEUED: "Waiting to send",
  SYNCED: "Sent",
  FAILED: "Needs attention",
};

/** Turns a stored server response into one readable line. */
function friendlyError(raw: string): string {
  try {
    const parsed = JSON.parse(raw) as { error?: string; message?: string };
    return parsed.error || parsed.message || "rejected by server";
  } catch {
    return raw.slice(0, 80) || "rejected by server";
  }
}

/** A line read by POST /v1/ai/parse-order. */
interface ParsedLine {
  text: string;
  item_id?: string;
  qty_base: number;
  unclear: boolean;
  why?: string;
  candidates?: { id: string; name: string }[] | null;
}

interface CartLine {
  sku: string;
  name: string;
  rate: number; // per info.rateUnit (from the shop's price list when on it)
  discountPct?: number;
  gstRate: number;
  info: UnitInfo;
  qty: Record<string, number>; // per unit, e.g. { Case: 2, Box: 3 }
}

type ZeroReason = "" | "SHOP_CLOSED" | "STOCK_AVAILABLE" | "OVERDUE_BLOCK" | "STOCK_FULL" | "CASH_PROBLEM" | "COMPETITOR" | "OWNER_ABSENT";
// No-order reasons (item 35) feed the day summary and the no-order report.
const ZERO_REASONS: { key: ZeroReason; label: string }[] = [
  { key: "", label: "Take Order" },
  { key: "SHOP_CLOSED", label: "Shop Closed (Photo)" },
  { key: "STOCK_FULL", label: "Stock full" },
  { key: "CASH_PROBLEM", label: "Cash problem" },
  { key: "COMPETITOR", label: "Buying from competitor" },
  { key: "OWNER_ABSENT", label: "Owner not there" },
  { key: "STOCK_AVAILABLE", label: "Stock Available" },
  { key: "OVERDUE_BLOCK", label: "Overdue Block" },
];

export function FieldRepScreen({
  session,
  wal,
  masterCache,
  tokenSource,
  networkOffline,
  onLogout,
}: {
  session: MobileSession;
  wal: WalQueue;
  masterCache: SQLiteMasterCache;
  tokenSource: TokenSource;
  networkOffline: boolean;
  onLogout: (pendingWal: number, force: boolean) => Promise<void>;
}) {
  const [tab, setTab] = useState<"beat" | "order" | "expense" | "wal">("beat");
  const [devOfflineOverride, setDevOfflineOverride] = useState(false);
  const [showDevTools, setShowDevTools] = useState(false);
  const offline = networkOffline || devOfflineOverride;

  const [companyStateCode, setCompanyStateCode] = useState("29");
  const [defaultRadiusM, setDefaultRadiusM] = useState(150);
  const [parties, setParties] = useState<CachedParty[]>([]);
  const [items, setItems] = useState<CachedItem[]>([]);
  const [slabs, setSlabs] = useState<CachedSlab[]>([]);
  const [plan, setPlan] = useState<RepPlan | null>(null);
  const [orderFields, setOrderFields] = useState<OrderField[]>([]);
  const [fieldValues, setFieldValues] = useState<Record<string, string>>({});
  const [canBill, setCanBill] = useState(false);
  const [placing, setPlacing] = useState(false);
  const [priceLists, setPriceLists] = useState<BootstrapBundle["price_lists"]>({});
  const [lang, setLang] = useState<Lang>("en");
  const [showReturn, setShowReturn] = useState(false);
  useEffect(() => {
    SecureStore.getItemAsync("ob_lang")
      .then((v) => v === "hi" && setLang("hi"))
      .catch(() => undefined);
  }, []);
  function toggleLang() {
    const next: Lang = lang === "en" ? "hi" : "en";
    setLang(next);
    void SecureStore.setItemAsync("ob_lang", next).catch(() => undefined);
  }
  const [refreshing, setRefreshing] = useState(false);

  const [selectedPartyId, setSelectedPartyId] = useState("");
  const [repCoords, setRepCoords] = useState<{ lat: number; lng: number } | null>(null);
  const [photoUri, setPhotoUri] = useState("");
  const [zeroReason, setZeroReason] = useState<ZeroReason>("");

  const [showKyc, setShowKyc] = useState(false);
  const [kycName, setKycName] = useState("");
  const [kycGstin, setKycGstin] = useState("");
  const [kycContact, setKycContact] = useState("");
  const [kycPhone, setKycPhone] = useState("");
  const [kycAddress, setKycAddress] = useState("");
  const [kycArea, setKycArea] = useState("");
  const [kycCity, setKycCity] = useState("");
  const [kycPin, setKycPin] = useState("");
  const [kycErr, setKycErr] = useState("");

  const [showReceipt, setShowReceipt] = useState(false);
  const [rcpAmount, setRcpAmount] = useState("");
  const [rcpAgst, setRcpAgst] = useState("");
  const [rcpMode, setRcpMode] = useState<"UPI" | "CASH" | "CHEQUE">("UPI");
  const [rcpChequeNo, setRcpChequeNo] = useState("");
  const [rcpBank, setRcpBank] = useState("");
  const [rcpRef, setRcpRef] = useState("");
  const [rcpErr, setRcpErr] = useState("");

  const [itemSearch, setItemSearch] = useState("");
  const [aiPrompt, setAiPrompt] = useState("");
  const [unclearLines, setUnclearLines] = useState<ParsedLine[]>([]);
  const [cart, setCart] = useState<CartLine[]>([]);

  const [expAmt, setExpAmt] = useState("");
  const [expNote, setExpNote] = useState("Petrol");
  const [walRows, setWalRows] = useState<WalEntry[]>([]);
  const [statusMsg, setStatusMsg] = useState("");

  const activeParty = parties.find((p) => p.id === selectedPartyId);
  const shopLat = activeParty?.geo_lat ?? 12.978369;
  const shopLng = activeParty?.geo_lng ?? 77.640836;
  const shopRadius = activeParty?.geo_radius_m || defaultRadiusM;
  const effectiveCoords = repCoords ?? { lat: shopLat, lng: shopLng };
  const geo = checkPerimeter(effectiveCoords.lat, effectiveCoords.lng, shopLat, shopLng, shopRadius);

  async function refreshWal() {
    setWalRows(await wal.list());
  }

  function applyBundle(b: BootstrapBundle) {
    setCompanyStateCode(b.company_state_code || "29");
    setDefaultRadiusM(b.geofence_radius_m || 150);
    setParties(b.parties || []);
    setItems(b.items || []);
    setSlabs(b.scheme_slabs || []);
    setPlan(b.plan || null);
    setOrderFields(b.order_fields || []);
    setCanBill(Boolean(b.can_bill));
    setPriceLists(b.price_lists || {});
    if (b.parties?.[0] && !selectedPartyId) {
      setSelectedPartyId(b.parties[0].id);
    }
  }

  async function syncMasters() {
    setRefreshing(true);
    try {
      const cached = await masterCache.load(session.companyId);
      if (cached) applyBundle(cached);
    } catch {
      // ignore sqlite warm-up error
    }
    if (!offline) {
      try {
        const fresh = await mobileFetch<BootstrapBundle>(
          session.serverUrl,
          "/v1/sync/bootstrap",
          {},
          session.accessToken
        );
        applyBundle(fresh);
        await masterCache.save(session.companyId, fresh);
      } catch {
        // retain cached SQLite masters when offline
      }
    }
    setRefreshing(false);
  }

  useEffect(() => {
    void refreshWal();
    void syncMasters();
  }, [session]);

  // Item 38: tell the server what this phone still has to send, and warn if
  // another phone signed in as this rep is holding unsent work.
  useEffect(() => {
    if (offline) return;
    const queued = walRows.filter((w) => w.status === "WAL_QUEUED");
    const oldest = queued.reduce((m, w) => Math.min(m, w.createdAtMs), Date.now());
    mobileFetch<{ warning?: string }>(
      session.serverUrl,
      "/v1/devices/heartbeat",
      {
        method: "POST",
        body: JSON.stringify({ pending_items: queued.length, oldest_pending_at: queued.length ? new Date(oldest).toISOString() : "" }),
      },
      session.accessToken
    )
      .then((res) => {
        if (res.warning) Alert.alert("Unsent work on another phone", res.warning);
      })
      .catch(() => undefined);
  }, [walRows.length, offline]);

  async function readDeviceGPS() {
    const perm = await Location.requestForegroundPermissionsAsync();
    if (perm.status !== "granted") {
      setStatusMsg("Location permission is required to verify outlet perimeter.");
      return;
    }
    const pos = await Location.getCurrentPositionAsync({ accuracy: Location.Accuracy.High });
    setRepCoords({ lat: pos.coords.latitude, lng: pos.coords.longitude });
  }

  async function captureShopClosedPhoto() {
    const perm = await ImagePicker.requestCameraPermissionsAsync();
    if (perm.status !== "granted") {
      setStatusMsg("Camera permission is required for Shop Closed photo proof.");
      return;
    }
    const res = await ImagePicker.launchCameraAsync({ quality: 0.6 });
    if (!res.canceled && res.assets[0]) {
      setPhotoUri(res.assets[0].uri);
      setStatusMsg("Shop Closed photo captured.");
    }
  }

  /** Adds delta of one unit (rate unit when omitted) to an item's cart line. */
  function addCartQty(
    item: { sku: string; name: string; rate: number; gstRate: number; info: UnitInfo },
    delta: number,
    unit?: string
  ) {
    const u = unit || item.info.rateUnit;
    setCart((prev) => {
      const idx = prev.findIndex((c) => c.sku === item.sku);
      if (idx === -1) {
        return delta > 0 ? [...prev, { ...item, qty: { [u]: delta } }] : prev;
      }
      const line = prev[idx];
      const nextQty = { ...line.qty, [u]: Math.max(0, (line.qty[u] || 0) + delta) };
      if (toBase(line.info, nextQty) <= 0) return prev.filter((c) => c.sku !== item.sku);
      return prev.map((c) => (c.sku === item.sku ? { ...c, qty: nextQty } : c));
    });
  }

  /** Cart entry for an item at the selected shop's price (its price list when the item is on it). */
  function cartItemFor(it: CachedItem) {
    const pl = activeParty?.price_list ? priceLists?.[activeParty.price_list]?.[it.sku] : undefined;
    return {
      sku: it.sku,
      name: it.name,
      rate: pl ? pl.rate : it.wholesale_rate,
      discountPct: pl ? pl.discount_pct : 0,
      gstRate: it.gst_rate,
      info: unitInfoOf(it),
    };
  }

  /** Fills the cart with a shop's suggested lines (rep can still +/- each). */
  function applySuggestedCart(shop: PartyPlan) {
    setSelectedPartyId(shop.party_id);
    const lines: CartLine[] = [];
    for (const l of shop.cart) {
      const it = items.find((i) => i.id === l.item_id);
      if (!it || !l.in_stock) continue;
      const base = cartItemFor(it);
      lines.push({ ...base, qty: breakdown(base.info, l.qty_base) });
    }
    setCart(lines);
    setTab("order");
    setStatusMsg(`${shop.name}: ${lines.length} suggested lines added. Adjust with + / −.`);
  }

  /** "Not relevant" on a suggestion; queued when offline (item 18). */
  async function markNotRelevant(shop: PartyPlan, line: PlanLine) {
    const payload = { party_id: shop.party_id, item_id: line.item_id, plan_date: plan?.plan_date, source: line.source, not_relevant: true };
    if (offline) {
      await wal.enqueue({ opType: "FEEDBACK", endpoint: "/v1/suggestions/feedback", summary: `Not relevant: ${line.item_name}`, payload });
      await refreshWal();
    } else {
      try {
        await mobileFetch(session.serverUrl, "/v1/suggestions/feedback", { method: "POST", body: JSON.stringify(payload) }, session.accessToken);
      } catch {
        // feedback is best-effort
      }
    }
    setPlan((p) =>
      p
        ? {
            ...p,
            shops: p.shops.map((s) =>
              s.party_id === shop.party_id ? { ...s, cart: s.cart.filter((c) => c.item_id !== line.item_id) } : s
            ),
          }
        : p
    );
  }

  /**
   * Voice ordering (item 22): reps tap the microphone on their keyboard and
   * speak (Hindi/Hinglish works with Google voice typing), or type. The server
   * reads it against the catalogue; clear lines go into the cart, unclear ones
   * wait for the rep to pick — never guessed.
   */
  async function readSpokenOrder() {
    if (!aiPrompt.trim()) return;
    if (offline) {
      setStatusMsg(t(lang, "readNeedsNet"));
      return;
    }
    try {
      const res = await mobileFetch<{
        lines: ParsedLine[];
      }>(
        session.serverUrl,
        "/v1/ai/parse-order",
        { method: "POST", body: JSON.stringify({ text: aiPrompt, party_id: selectedPartyId, use_model: true }) },
        session.accessToken
      );
      let added = 0;
      const unclear: ParsedLine[] = [];
      for (const l of res.lines || []) {
        if (l.unclear) {
          unclear.push(l);
          continue;
        }
        if (addParsedLine(l.item_id || "", l.qty_base)) added++;
      }
      setUnclearLines(unclear);
      setAiPrompt(unclear.length ? aiPrompt : "");
      setStatusMsg(`${added} ${t(lang, "linesAdded")}${unclear.length ? ` · ${unclear.length} ${t(lang, "toPick")}` : ""}`);
    } catch (err) {
      setStatusMsg(err instanceof Error ? err.message : "Could not read the order");
    }
  }

  /** Adds a parsed line to the cart (quantity split into whole units). */
  function addParsedLine(itemId: string, qtyBase: number): boolean {
    const it = items.find((i) => i.id === itemId);
    if (!it) return false;
    const base = cartItemFor(it);
    const add = breakdown(base.info, qtyBase > 0 ? qtyBase : factorOf(base.info, base.info.rateUnit));
    setCart((prev) => {
      const existing = prev.find((c) => c.sku === it.sku);
      if (!existing) return [...prev, { ...base, qty: add }];
      const qty = { ...existing.qty };
      for (const [u, n] of Object.entries(add)) qty[u] = (qty[u] || 0) + n;
      return prev.map((c) => (c.sku === it.sku ? { ...c, qty } : c));
    });
    return true;
  }

  /** The rep picked the right item: add it and teach the reader these words. */
  async function pickCandidate(line: ParsedLine, itemId: string) {
    addParsedLine(itemId, line.qty_base);
    setUnclearLines((u) => u.filter((x) => x !== line));
    try {
      await mobileFetch(session.serverUrl, "/v1/ai/corrections", { method: "POST", body: JSON.stringify({ text: line.text, item_id: itemId }) }, session.accessToken);
    } catch {
      // learning is best-effort
    }
  }

  /** Item 19: WhatsApp the shop a link to repeat its usual order between visits. */
  async function shareReorderLink() {
    if (!selectedPartyId || offline) {
      setStatusMsg(offline ? t(lang, "needsNet") : "Select a shop first.");
      return;
    }
    try {
      const res = await mobileFetch<{ whatsapp_url: string }>(
        session.serverUrl,
        `/v1/parties/${selectedPartyId}/reorder-link`,
        { method: "POST" },
        session.accessToken
      );
      await Linking.openURL(res.whatsapp_url);
    } catch (err) {
      setStatusMsg(err instanceof Error ? err.message : "Could not create the link");
    }
  }

  /** Item 24: the rep's end-of-day summary, ready to send on WhatsApp. */
  async function shareMyDay() {
    if (offline) {
      setStatusMsg(t(lang, "needsNet"));
      return;
    }
    try {
      const res = await mobileFetch<{ reps: { user_id: string; text: string }[] }>(session.serverUrl, "/v1/reports/day", {}, session.accessToken);
      const mine = res.reps.find((r) => r.text) || res.reps[0];
      if (!mine) return;
      await Linking.openURL(`https://wa.me/?text=${encodeURIComponent(mine.text)}`);
    } catch (err) {
      setStatusMsg(err instanceof Error ? err.message : "Could not build the summary");
    }
  }

  /** Item 34: photo of the shelf -> products that look low or empty (2 AI credits). */
  async function shelfPhoto() {
    if (offline) {
      setStatusMsg(t(lang, "needsNet"));
      return;
    }
    const perm = await ImagePicker.requestCameraPermissionsAsync();
    if (perm.status !== "granted") return;
    const shot = await ImagePicker.launchCameraAsync({ quality: 0.6 });
    if (shot.canceled || !shot.assets[0]) return;
    try {
      setStatusMsg(t(lang, "readingShelf"));
      const key = await uploadPhotoBinary(session.serverUrl, session.accessToken, shot.assets[0].uri);
      const res = await mobileFetch<{ items: { item_id?: string; item_name?: string; seen_as: string; level: string; matched: boolean }[] }>(
        session.serverUrl,
        "/v1/ai/shelf-photo",
        { method: "POST", body: JSON.stringify({ party_id: selectedPartyId, photo_key: key }) },
        session.accessToken
      );
      const low = res.items.filter((i) => i.matched && i.level !== "ok");
      for (const i of low) addParsedLine(i.item_id || "", 0);
      setStatusMsg(
        low.length
          ? `${t(lang, "shelfLow")}: ${low.map((i) => `${i.item_name} (${i.level})`).join(", ")}`
          : t(lang, "shelfNothing")
      );
    } catch (err) {
      setStatusMsg(err instanceof Error ? err.message : "Could not read the shelf photo");
    }
  }

  async function submitReturn(r: { sku: string; quantities: { unit: string; qty: number }[]; reason: string }) {
    if (!selectedPartyId) return;
    const payload = { party_id: selectedPartyId, ...r };
    if (offline) {
      await wal.enqueue({ opType: "RETURN", endpoint: "/v1/returns", summary: `Return ${r.sku} (${r.reason})`, payload });
      await refreshWal();
      setStatusMsg("Return saved; it will send when online.");
    } else {
      try {
        await mobileFetch(session.serverUrl, "/v1/returns", { method: "POST", body: JSON.stringify(payload) }, session.accessToken);
        setStatusMsg("Return recorded.");
      } catch (err) {
        setStatusMsg(err instanceof Error ? err.message : "Return failed");
        return;
      }
    }
    setShowReturn(false);
  }

  async function submitZeroOrderVisit() {
    if (!selectedPartyId) return;
    if (zeroReason === "SHOP_CLOSED" && !photoUri) {
      setStatusMsg("Shop Closed requires a location photo proof.");
      return;
    }
    let photoKey = photoUri;
    if (photoUri && !offline && photoUri.startsWith("file:")) {
      try {
        photoKey = await uploadPhotoBinary(session.serverUrl, session.accessToken, photoUri);
      } catch {
        // fallback to local URI if upload fails
      }
    }
    const payload = {
      party_id: selectedPartyId,
      geo_lat: effectiveCoords.lat,
      geo_lng: effectiveCoords.lng,
      outcome: zeroReason || "STOCK_AVAILABLE",
      photo_object_key: photoKey,
    };
    if (offline) {
      await wal.enqueue({ opType: "VISIT", endpoint: "/v1/visits", summary: `Zero-order (${payload.outcome})`, payload });
      await refreshWal();
      setStatusMsg("Saved offline to 72h WAL.");
      return;
    }
    try {
      await mobileFetch(session.serverUrl, "/v1/visits", { method: "POST", body: JSON.stringify(payload) }, session.accessToken);
      setPhotoUri("");
      setStatusMsg(`Logged visit (${payload.outcome}).`);
    } catch (err) {
      setStatusMsg(err instanceof Error ? err.message : "Visit log failed");
    }
  }

  async function submitReceipt() {
    if (!selectedPartyId) return;
    if (!(Number(rcpAmount) > 0)) return setRcpErr("Enter the amount received");
    if (rcpMode === "CHEQUE" && !rcpChequeNo.trim()) return setRcpErr("Enter the cheque number");
    setRcpErr("");
    const payload = {
      party_id: selectedPartyId,
      amount: Number(rcpAmount),
      payment_mode: rcpMode,
      agst_ref_number: rcpAgst.trim() || "ON_ACCOUNT",
      instrument_no: rcpMode === "CHEQUE" ? rcpChequeNo.trim() : "",
      bank_name: rcpMode === "CHEQUE" ? rcpBank.trim() : "",
      payment_ref: rcpMode === "UPI" ? rcpRef.trim() : "",
    };
    if (offline) {
      await wal.enqueue({ opType: "ORDER", endpoint: "/v1/receipts", summary: `Receipt ${fmtINR(payload.amount)}`, payload });
      await refreshWal();
      setShowReceipt(false);
      setStatusMsg("Receipt queued to 72h WAL.");
      return;
    }
    try {
      const res = await mobileFetch<{ voucher_number: string }>(session.serverUrl, "/v1/receipts", { method: "POST", body: JSON.stringify(payload) }, session.accessToken);
      setShowReceipt(false);
      setStatusMsg(`Posted receipt ${res.voucher_number}.`);
      void syncMasters();
    } catch (err) {
      setStatusMsg(err instanceof Error ? err.message : "Receipt failed");
    }
  }

  async function confirmOrder(bill = false) {
    if (placing) return;
    if (!selectedPartyId) {
      setStatusMsg("Select a customer stop first.");
      return;
    }
    if (!geo.allowed) {
      setStatusMsg(`Outside ${shopRadius}m perimeter (${geo.distanceM}m). Move closer to outlet.`);
      return;
    }
    if (cart.length === 0) {
      setStatusMsg(t(lang, "cartEmpty"));
      return;
    }
    const problem = orderFieldProblem(orderFields, fieldValues);
    if (problem) {
      setStatusMsg(problem);
      return;
    }
    const payload = {
      party_id: selectedPartyId,
      fields: orderFields.length ? Object.fromEntries(orderFields.map((f) => [f.id, (fieldValues[f.id] || "").trim()])) : undefined,
      rep_lat: effectiveCoords.lat,
      rep_lng: effectiveCoords.lng,
      origin_mode: "MANUAL",
      lines: cart.map((c) => ({ sku: c.sku, quantities: toQuantities(c.qty) })),
    };
    if (offline) {
      await wal.enqueue({
        opType: "ORDER",
        endpoint: "/v1/orders",
        summary: `Order (${cart.map((c) => `${c.sku} ${formatQty(c.info, c.qty)}`).join(", ")})`,
        payload,
      });
      await refreshWal();
      setCart([]);
      setFieldValues({});
      setStatusMsg(t(lang, "orderQueued"));
      return;
    }
    setPlacing(true);
    try {
      const res = await mobileFetch<{ voucher_number: string; workflow_state: string; invoice_number?: string; invoice_error?: string }>(
        session.serverUrl,
        bill ? "/v1/invoices" : "/v1/orders",
        { method: "POST", body: JSON.stringify(payload) },
        session.accessToken
      );
      setCart([]);
      setFieldValues({});
      setStatusMsg(
        res.invoice_number
          ? `Invoice ${res.invoice_number} made.`
          : res.invoice_error || `Order ${res.voucher_number} (${res.workflow_state})`
      );
      void syncMasters();
    } catch (err) {
      setStatusMsg(err instanceof Error ? err.message : "Order failed");
    } finally {
      setPlacing(false);
    }
  }

  async function handleLogoutTap() {
    const pending = await wal.pendingCount();
    if (pending > 0) {
      Alert.alert(
        "Unsynced WAL Items",
        `${pending} item(s) waiting in local WAL. Sync before signing out or force logout (local queue preserved).`,
        [
          { text: "Cancel", style: "cancel" },
          { text: "Force Sign Out", style: "destructive", onPress: () => void onLogout(pending, true) },
        ]
      );
      return;
    }
    await onLogout(0, true);
  }

  const pendingCount = walRows.filter((w) => w.status === "WAL_QUEUED").length;
  // Typo-tolerant search (item 15): "tata tea 500", "parle g".
  const filteredItems = rank(itemSearch, items, (it) => [it.name, it.sku, it.stock_group]);
  const preview = computeOrderPreview({
    lines: cart.map((c) => ({
      sku: c.sku,
      name: c.name,
      boxes: 0,
      unitRate: c.rate,
      gstRate: c.gstRate,
      qtyBase: toBase(c.info, c.qty),
      rateFactor: factorOf(c.info, c.info.rateUnit),
      discountPct: c.discountPct,
      costRate: items.find((i) => i.sku === c.sku)?.cost_rate,
    })),
    slabs,
    companyStateCode,
    partyStateCode: activeParty?.state_code || companyStateCode,
    creditLimit: activeParty?.credit_limit || 0,
    openDue: activeParty?.open_due || 0,
  });

  return (
    <View style={styles.wrap}>
      <View style={styles.header}>
        <View style={{ flexDirection: "row", alignItems: "center", flexShrink: 1 }}>
          <CompanyLogo session={session} />
          <View style={{ flexShrink: 1 }}>
          <Text style={styles.hTitle}>{session.fullName}</Text>
          <Text style={styles.hSub}>
            {session.workspaceCode} · {offline ? "Offline" : "Online"} · {pendingCount} waiting to send
          </Text>
          </View>
        </View>
        <View style={{ flexDirection: "row", gap: 6 }}>
          <TouchableOpacity style={styles.smallBtn} onPress={toggleLang} accessibilityLabel="Language">
            <Text style={styles.smallBtnText}>{t(lang, "language")}</Text>
          </TouchableOpacity>
          <TouchableOpacity style={styles.smallBtn} onPress={() => void handleLogoutTap()}>
            <Text style={styles.smallBtnText}>Sign Out</Text>
          </TouchableOpacity>
        </View>
      </View>

      {offline && (
        <View style={styles.offlineBar}>
          <Text style={styles.offlineTxt}>You're offline. Orders and visits are saved on this phone and will send when you're back online.</Text>
        </View>
      )}

      <View style={styles.navRow}>
        {(["beat", "order", "expense", "wal"] as const).map((k) => (
          <TouchableOpacity
            key={k}
            onPress={() => {
              if (k === "order" && !geo.allowed) {
                setStatusMsg(`Outside outlet perimeter (${geo.distanceM}m > ${shopRadius}m).`);
                return;
              }
              setTab(k);
            }}
            style={[styles.navBtn, tab === k && styles.navBtnActive]}
          >
            <Text style={[styles.navTxt, tab === k && styles.navTxtActive]}>
              {t(lang, ({ beat: "tabBeat", order: "tabOrder", expense: "tabExpense", wal: "tabPending" } as const)[k])}
              {k === "wal" && pendingCount > 0 ? ` (${pendingCount})` : ""}
            </Text>
          </TouchableOpacity>
        ))}
      </View>

      {!!statusMsg && <Text style={styles.banner}>{statusMsg}</Text>}

      <ScrollView
        contentContainerStyle={styles.body}
        refreshControl={<RefreshControl refreshing={refreshing} onRefresh={() => void syncMasters()} />}
      >
        {tab === "beat" && (
          <PlanPanel
            plan={plan}
            lang={lang}
            selectedPartyId={selectedPartyId}
            onSelect={setSelectedPartyId}
            onUseCart={applySuggestedCart}
            onNotRelevant={(shop, line) => void markNotRelevant(shop, line)}
          />
        )}
        {tab === "beat" && (
          <View style={styles.card}>
            <View style={styles.rowGap}>
              <Text style={styles.cardTitle}>
                Outlet Beat ({parties.length}) · {geo.allowed ? `Inside ${shopRadius}m` : `Outside (${geo.distanceM}m)`}
              </Text>
              <View style={{ flexDirection: "row", gap: 6 }}>
                <TouchableOpacity style={styles.outlineBtn} onPress={() => void readDeviceGPS()}>
                  <Text style={styles.btnLbl}>GPS Check</Text>
                </TouchableOpacity>
                <TouchableOpacity style={styles.outlineBtn} onPress={() => setShowKyc((v) => !v)}>
                  <Text style={styles.btnLbl}>+ KYC</Text>
                </TouchableOpacity>
                <TouchableOpacity style={styles.outlineBtn} onPress={() => void shareReorderLink()}>
                  <Text style={styles.btnLbl}>{t(lang, "reorderLink")}</Text>
                </TouchableOpacity>
                <TouchableOpacity style={styles.outlineBtn} onPress={() => void shareMyDay()}>
                  <Text style={styles.btnLbl}>{t(lang, "myDay")}</Text>
                </TouchableOpacity>
              </View>
            </View>

            {showKyc && (
              <View style={styles.subBox}>
                <Text style={styles.fieldLbl}>Shop name *</Text>
                <TextInput style={styles.input} value={kycName} onChangeText={setKycName} autoCapitalize="words" accessibilityLabel="Shop name" />
                <Text style={styles.fieldLbl}>Owner / contact person</Text>
                <TextInput style={styles.input} value={kycContact} onChangeText={setKycContact} autoCapitalize="words" textContentType="name" accessibilityLabel="Contact person" />
                <Text style={styles.fieldLbl}>Mobile</Text>
                <TextInput style={styles.input} value={kycPhone} onChangeText={(v) => setKycPhone(v.replace(/[^0-9+ ]/g, ""))} keyboardType="phone-pad" textContentType="telephoneNumber" maxLength={15} accessibilityLabel="Mobile" />
                <Text style={styles.fieldLbl}>Address (shop no., street)</Text>
                <TextInput style={styles.input} value={kycAddress} onChangeText={setKycAddress} textContentType="streetAddressLine1" accessibilityLabel="Address" />
                <Text style={styles.fieldLbl}>Area / beat</Text>
                <TextInput style={styles.input} value={kycArea} onChangeText={setKycArea} autoCapitalize="words" accessibilityLabel="Area" />
                <Text style={styles.fieldLbl}>City</Text>
                <TextInput style={styles.input} value={kycCity} onChangeText={setKycCity} autoCapitalize="words" textContentType="addressCity" accessibilityLabel="City" />
                <Text style={styles.fieldLbl}>PIN code</Text>
                <TextInput style={styles.input} value={kycPin} onChangeText={(v) => setKycPin(v.replace(/[^0-9]/g, "").slice(0, 6))} keyboardType="number-pad" textContentType="postalCode" maxLength={6} accessibilityLabel="PIN code" />
                <Text style={styles.fieldLbl}>GSTIN (if registered)</Text>
                <TextInput style={styles.input} value={kycGstin} onChangeText={(v) => setKycGstin(v.toUpperCase().replace(/\s/g, "").slice(0, 15))} autoCapitalize="characters" autoCorrect={false} maxLength={15} accessibilityLabel="GSTIN" />
                {!!kycErr && <Text style={styles.fieldErr}>{kycErr}</Text>}
                <TouchableOpacity
                  style={styles.primaryBtn}
                  onPress={async () => {
                    if (!kycName.trim()) return setKycErr("Enter the shop name");
                    if (kycPin && !/^[1-9][0-9]{5}$/.test(kycPin)) return setKycErr("PIN code is 6 digits");
                    if (kycGstin && !/^[0-9]{2}[A-Z]{5}[0-9]{4}[A-Z][1-9A-Z]Z[0-9A-Z]$/.test(kycGstin)) return setKycErr("GSTIN is 15 characters, like 29ABCDE1234F1Z5");
                    setKycErr("");
                    // The office sets credit; the shop's GPS is where the rep is standing.
                    const payload = {
                      name: kycName.trim(),
                      contact_person: kycContact.trim(),
                      phone: kycPhone.trim(),
                      address_line1: kycAddress.trim(),
                      area_name: kycArea.trim(),
                      city_name: kycCity.trim(),
                      pincode: kycPin,
                      gstin: kycGstin,
                      ...(repCoords ? { geo_lat: repCoords.lat, geo_lng: repCoords.lng } : {}),
                    };
                    if (offline) {
                      await wal.enqueue({ opType: "PARTY_KYC", endpoint: "/v1/parties", summary: `KYC: ${payload.name}`, payload });
                      await refreshWal();
                    } else {
                      try {
                        const res = await mobileFetch<{ tally_status?: string }>(
                          session.serverUrl,
                          "/v1/parties",
                          { method: "POST", body: JSON.stringify(payload) },
                          session.accessToken
                        );
                        setStatusMsg(
                          res.tally_status === "NEEDS_APPROVAL"
                            ? `${payload.name} saved. Your manager will approve it before it goes to Tally; you can take orders now.`
                            : `${payload.name} saved. It will be added to Tally on the next sync.`
                        );
                        await syncMasters();
                      } catch (err) {
                        // 409: a customer with this name already exists — pick it from the list instead.
                        setStatusMsg(err instanceof Error ? err.message : "Could not save customer");
                        return;
                      }
                    }
                    for (const clear of [setKycName, setKycContact, setKycPhone, setKycAddress, setKycArea, setKycCity, setKycPin, setKycGstin]) clear("");
                    setShowKyc(false);
                  }}
                >
                  <Text style={styles.primaryTxt}>Save Customer</Text>
                </TouchableOpacity>
              </View>
            )}

            {parties.map((p) => (
              <TouchableOpacity
                key={p.id}
                style={[styles.partyRow, selectedPartyId === p.id && styles.partyRowActive]}
                onPress={() => setSelectedPartyId(p.id)}
              >
                <View>
                  <Text style={{ fontWeight: "700", color: "#0f2744" }}>{p.name}</Text>
                  <Text style={{ fontSize: 11, color: "#64748b" }}>{p.area_name}</Text>
                  {p.tally_status && p.tally_status !== "IN_TALLY" && (
                    <Text style={{ fontSize: 10, color: p.tally_status === "FAILED" ? "#b91c1c" : "#b45309" }}>
                      {p.tally_status === "NEEDS_APPROVAL"
                        ? "Waiting for approval · orders go to Tally after"
                        : p.tally_status === "FAILED"
                          ? "Tally refused this customer · office will fix"
                          : "Being added to Tally"}
                    </Text>
                  )}
                </View>
                <Text style={{ fontWeight: "700", color: "#b45309" }}>Due {fmtINR(p.open_due)}</Text>
              </TouchableOpacity>
            ))}

            <View style={styles.rowGap}>
              {ZERO_REASONS.map((zr) => (
                <TouchableOpacity
                  key={zr.label}
                  style={[styles.outlineBtn, zeroReason === zr.key && styles.partyRowActive]}
                  onPress={() => setZeroReason(zr.key)}
                >
                  <Text style={{ fontSize: 11, fontWeight: "600" }}>{zr.label}</Text>
                </TouchableOpacity>
              ))}
            </View>

            {zeroReason === "SHOP_CLOSED" && (
              <TouchableOpacity style={styles.outlineBtn} onPress={() => void captureShopClosedPhoto()}>
                <Text style={styles.btnLbl}>Capture Shopfront Photo ({photoUri ? "Ready" : "Required"})</Text>
              </TouchableOpacity>
            )}

            <View style={styles.rowGap}>
              {zeroReason ? (
                <TouchableOpacity style={styles.primaryBtn} onPress={() => void submitZeroOrderVisit()}>
                  <Text style={styles.primaryTxt}>Log Visit</Text>
                </TouchableOpacity>
              ) : (
                <TouchableOpacity
                  style={styles.primaryBtn}
                  onPress={() => {
                    if (!geo.allowed) {
                      setStatusMsg(`Outside ${shopRadius}m perimeter (${geo.distanceM}m).`);
                      return;
                    }
                    setTab("order");
                  }}
                >
                  <Text style={styles.primaryTxt}>Create Sales Order</Text>
                </TouchableOpacity>
              )}
              <TouchableOpacity style={styles.outlineBtn} onPress={() => setShowReceipt((v) => !v)}>
                <Text style={styles.btnLbl}>Collect Payment</Text>
              </TouchableOpacity>
            </View>

            {showReceipt && (
              <View style={styles.subBox}>
                <Text style={styles.fieldLbl}>Amount received (₹) *</Text>
                <TextInput style={styles.input} value={rcpAmount} onChangeText={(v) => setRcpAmount(v.replace(/[^0-9.]/g, ""))} keyboardType="decimal-pad" accessibilityLabel="Amount received" />
                <Text style={styles.fieldLbl}>Paid by</Text>
                <View style={styles.rowGap}>
                  {(["UPI", "CASH", "CHEQUE"] as const).map((m) => (
                    <TouchableOpacity
                      key={m}
                      accessibilityRole="radio"
                      accessibilityState={{ selected: rcpMode === m }}
                      style={[styles.outlineBtn, rcpMode === m && styles.partyRowActive]}
                      onPress={() => setRcpMode(m)}
                    >
                      <Text style={styles.btnLbl}>{m === "UPI" ? "UPI" : m === "CASH" ? "Cash" : "Cheque"}</Text>
                    </TouchableOpacity>
                  ))}
                </View>
                {rcpMode === "UPI" && (
                  <>
                    <Text style={styles.fieldLbl}>UPI reference (UTR)</Text>
                    <TextInput style={styles.input} value={rcpRef} onChangeText={setRcpRef} keyboardType="number-pad" autoCorrect={false} maxLength={40} accessibilityLabel="UPI reference" />
                  </>
                )}
                {rcpMode === "CHEQUE" && (
                  <>
                    <Text style={styles.fieldLbl}>Cheque no. *</Text>
                    <TextInput style={styles.input} value={rcpChequeNo} onChangeText={(v) => setRcpChequeNo(v.replace(/[^0-9]/g, "").slice(0, 10))} keyboardType="number-pad" accessibilityLabel="Cheque number" />
                    <Text style={styles.fieldLbl}>Bank</Text>
                    <TextInput style={styles.input} value={rcpBank} onChangeText={setRcpBank} autoCapitalize="words" maxLength={60} accessibilityLabel="Bank" />
                  </>
                )}
                <Text style={styles.fieldLbl}>Against invoice no. (optional)</Text>
                <TextInput style={styles.input} value={rcpAgst} onChangeText={setRcpAgst} autoCapitalize="characters" autoCorrect={false} accessibilityLabel="Against invoice number" />
                {!!rcpErr && <Text style={styles.fieldErr}>{rcpErr}</Text>}
                <TouchableOpacity style={styles.primaryBtn} onPress={() => void submitReceipt()}>
                  <Text style={styles.primaryTxt}>Save payment</Text>
                </TouchableOpacity>
              </View>
            )}
          </View>
        )}

        {tab === "order" && (
          <View style={styles.card}>
            <Text style={styles.cardTitle}>{t(lang, "tabOrder")} · {activeParty?.name || "Select Shop"}</Text>
            <View style={{ flexDirection: "row", gap: 6 }}>
              <TextInput
                style={[styles.input, { flex: 1 }]}
                value={aiPrompt}
                onChangeText={setAiPrompt}
                placeholder={t(lang, "speakOrder")}
                multiline
              />
              <TouchableOpacity style={styles.outlineBtn} onPress={() => void readSpokenOrder()}>
                <Text style={styles.btnLbl}>{t(lang, "readOrder")}</Text>
              </TouchableOpacity>
            </View>

            {unclearLines.map((l, i) => (
              <View key={`${l.text}-${i}`} style={styles.subBox}>
                <Text style={{ fontSize: 12, fontWeight: "700", color: "#b45309" }}>
                  “{l.text}” — {t(lang, "pickItem")}
                </Text>
                <View style={{ flexDirection: "row", flexWrap: "wrap", gap: 6 }}>
                  {(l.candidates || []).map((c) => (
                    <TouchableOpacity key={c.id} style={styles.outlineBtn} onPress={() => void pickCandidate(l, c.id)}>
                      <Text style={styles.btnLbl}>{c.name}</Text>
                    </TouchableOpacity>
                  ))}
                  <TouchableOpacity style={styles.outlineBtn} onPress={() => setUnclearLines((u) => u.filter((x) => x !== l))}>
                    <Text style={styles.btnLbl}>✕</Text>
                  </TouchableOpacity>
                </View>
              </View>
            ))}

            <TextInput style={styles.input} value={itemSearch} onChangeText={setItemSearch} placeholder={t(lang, "searchItems")} />
            {filteredItems.map((it) => (
              <View key={it.id} style={styles.partyRow}>
                <View>
                  <Text style={{ fontWeight: "700" }}>{it.name}</Text>
                  <Text style={{ fontSize: 11, color: "#64748b" }}>
                    {it.sku} · {fmtINR(it.wholesale_rate)}/{unitInfoOf(it).rateUnit} · {it.gst_rate}% GST
                  </Text>
                </View>
                <TouchableOpacity style={styles.outlineBtn} onPress={() => addCartQty(cartItemFor(it), 1)}>
                  <Text style={styles.btnLbl}>+1 {unitInfoOf(it).rateUnit}</Text>
                </TouchableOpacity>
              </View>
            ))}

            <View style={styles.subBox}>
              <Text style={styles.cardTitle}>Order Checkout ({cart.length} items)</Text>
              {cart.map((c) => (
                <View key={c.sku} style={{ gap: 4, paddingVertical: 4 }}>
                  <Text style={{ fontWeight: "700" }}>
                    {c.name} · {formatQty(c.info, c.qty)}
                  </Text>
                  {/* One stepper per unit the item can be sold in, largest first. */}
                  <View style={{ flexDirection: "row", flexWrap: "wrap", gap: 6 }}>
                    {c.info.units.map((u) => (
                      <View key={u.name} style={{ flexDirection: "row", alignItems: "center", gap: 4 }}>
                        <TouchableOpacity
                          style={styles.outlineBtn}
                          accessibilityLabel={`Remove one ${u.name}`}
                          onPress={() => addCartQty(c, -1, u.name)}
                        >
                          <Text>−</Text>
                        </TouchableOpacity>
                        <Text style={{ minWidth: 48, textAlign: "center" }}>
                          {c.qty[u.name] || 0} {u.name}
                        </Text>
                        <TouchableOpacity
                          style={styles.outlineBtn}
                          accessibilityLabel={`Add one ${u.name}`}
                          onPress={() => addCartQty(c, 1, u.name)}
                        >
                          <Text>+</Text>
                        </TouchableOpacity>
                      </View>
                    ))}
                  </View>
                </View>
              ))}
              {preview.schemeHints.map((h) => (
                <Text key={h} style={{ fontSize: 11, color: "#0b6f53", fontWeight: "700" }}>{h}</Text>
              ))}
              {preview.nudges.map((h) => (
                <Text key={h} style={{ fontSize: 11, color: "#7c3aed" }}>💡 {h}</Text>
              ))}
              {preview.creditWarning && (
                <Text style={{ fontSize: 11, color: "#b45309", fontWeight: "700" }}>
                  Credit limit exceeded — order will route to Manager Approval.
                </Text>
              )}
              <Text style={{ fontSize: 12 }}>
                Subtotal {fmtINR(preview.subtotal)} · GST {fmtINR(preview.totalTax)} · Free {preview.freeBoxesTotal} Bx
              </Text>
              <Text style={{ fontSize: 15, fontWeight: "800", color: "#0f2744" }}>
                {t(lang, "total")}: {fmtINR(preview.grandTotal)}
                {preview.marginPct !== null ? ` · margin ${preview.marginPct}%` : ""}
              </Text>
              {cart.length > 0 && <OrderFields fields={orderFields} values={fieldValues} onChange={setFieldValues} />}
              <TouchableOpacity style={styles.primaryBtn} disabled={placing} onPress={() => void confirmOrder()}>
                <Text style={styles.primaryTxt}>{t(lang, "confirmOrder")}</Text>
              </TouchableOpacity>
              {canBill && !offline && (
                <TouchableOpacity style={styles.outlineBtn} disabled={placing} onPress={() => void confirmOrder(true)}>
                  <Text style={styles.btnLbl}>{t(lang, "confirmAndInvoice")}</Text>
                </TouchableOpacity>
              )}
            </View>

            <View style={{ flexDirection: "row", gap: 6 }}>
              <TouchableOpacity style={styles.outlineBtn} onPress={() => setShowReturn((v) => !v)}>
                <Text style={styles.btnLbl}>{t(lang, "recordReturn")}</Text>
              </TouchableOpacity>
              <TouchableOpacity style={styles.outlineBtn} onPress={() => void shelfPhoto()}>
                <Text style={styles.btnLbl}>{t(lang, "shelfPhoto")}</Text>
              </TouchableOpacity>
            </View>
            {showReturn && <ReturnForm items={items} lang={lang} onSubmit={(r) => void submitReturn(r)} />}
          </View>
        )}

        {tab === "expense" && (
          <View style={styles.card}>
            <Text style={styles.cardTitle}>Field Expense Claim</Text>
            <TextInput style={styles.input} value={expAmt} onChangeText={setExpAmt} keyboardType="numeric" placeholder="Amount (₹)" />
            <TextInput style={styles.input} value={expNote} onChangeText={setExpNote} placeholder="Notes" />
            <TouchableOpacity
              style={styles.primaryBtn}
              onPress={async () => {
                if (Number(expAmt) <= 0) return;
                const payload = { category: "PETROL", amount: Number(expAmt), notes: expNote };
                if (offline) {
                  await wal.enqueue({ opType: "EXPENSE", endpoint: "/v1/expenses", summary: `Expense ₹${expAmt}`, payload });
                  await refreshWal();
                  setExpAmt("");
                  setStatusMsg("Queued expense to WAL.");
                  return;
                }
                try {
                  await mobileFetch(session.serverUrl, "/v1/expenses", { method: "POST", body: JSON.stringify(payload) }, session.accessToken);
                  setExpAmt("");
                  setStatusMsg("Expense claim submitted.");
                } catch (err) {
                  setStatusMsg(err instanceof Error ? err.message : "Expense failed");
                }
              }}
            >
              <Text style={styles.primaryTxt}>Submit Claim</Text>
            </TouchableOpacity>
          </View>
        )}

        {tab === "wal" && (
          <View style={styles.card}>
            <View style={styles.rowGap}>
              <Text style={styles.cardTitle}>Pending sync ({pendingCount})</Text>
              <TouchableOpacity
                style={styles.primaryBtn}
                onPress={async () => {
                  const res = await wal.flush(session.serverUrl, tokenSource);
                  await refreshWal();
                  if (res.authRequired) {
                    setStatusMsg("Your sign-in has expired. Sign in again to send saved work — nothing has been lost.");
                  } else {
                    setStatusMsg(`Sent ${res.synced}. ${res.remaining} still waiting${res.failed ? `, ${res.failed} need attention` : ""}.`);
                  }
                }}
              >
                <Text style={styles.primaryTxt}>Send now</Text>
              </TouchableOpacity>
            </View>
            {walRows.length === 0 && <Text style={styles.walEmpty}>Nothing waiting to send.</Text>}
            {walRows.map((w) => {
              const overdue = w.status === "WAL_QUEUED" && Date.now() - w.createdAtMs > WAL_TTL_MS;
              const needsAttention = w.status === "FAILED" || overdue;
              return (
                <View key={w.appSyncTxnId} style={[styles.walRow, needsAttention && styles.walRowAttention]}>
                  <View style={{ flex: 1 }}>
                    <Text style={styles.walSummary}>{w.summary}</Text>
                    <Text style={styles.walMeta}>
                      {WAL_STATUS_LABELS[w.status]}
                      {overdue ? " · waiting over 3 days" : ""}
                      {w.status === "FAILED" && w.lastError ? ` · ${friendlyError(w.lastError)}` : ""}
                    </Text>
                  </View>
                  {w.status === "FAILED" && (
                    <TouchableOpacity
                      style={styles.smallBtn}
                      onPress={async () => {
                        await wal.retry(w.appSyncTxnId);
                        await refreshWal();
                      }}
                    >
                      <Text style={styles.smallBtnText}>Retry</Text>
                    </TouchableOpacity>
                  )}
                </View>
              );
            })}
          </View>
        )}

        {IS_DEV && (
          <View style={{ marginTop: 10 }}>
            <TouchableOpacity onPress={() => setShowDevTools((v) => !v)}>
              <Text style={{ textAlign: "center", fontSize: 11, color: "#64748b" }}>
                {showDevTools ? "Hide Dev Diagnostics" : "Dev Diagnostics"}
              </Text>
            </TouchableOpacity>
            {showDevTools && (
              <View style={[styles.subBox, { marginTop: 6, flexDirection: "row", flexWrap: "wrap", gap: 6 }]}>
                <TouchableOpacity style={styles.outlineBtn} onPress={() => setDevOfflineOverride((v) => !v)}>
                  <Text style={styles.btnLbl}>{devOfflineOverride ? "Restore Signal" : "Force Offline"}</Text>
                </TouchableOpacity>
                <TouchableOpacity style={styles.outlineBtn} onPress={() => setRepCoords({ lat: shopLat + 0.0036, lng: shopLng })}>
                  <Text style={styles.btnLbl}>Mock 400m Out</Text>
                </TouchableOpacity>
                <TouchableOpacity style={styles.outlineBtn} onPress={() => setRepCoords({ lat: shopLat, lng: shopLng })}>
                  <Text style={styles.btnLbl}>Mock Inside Shop</Text>
                </TouchableOpacity>
              </View>
            )}
          </View>
        )}
      </ScrollView>
    </View>
  );
}

const styles = StyleSheet.create({
  wrap: { flex: 1, backgroundColor: "#f8fafc" },
  header: { backgroundColor: "#0f2744", padding: 14, flexDirection: "row", justifyContent: "space-between", alignItems: "center" },
  hTitle: { color: "#ffffff", fontWeight: "800", fontSize: 15 },
  hSub: { color: "#a2e6cc", fontSize: 11 },
  smallBtn: { backgroundColor: "#1e3a5f", paddingHorizontal: 10, paddingVertical: 6, borderRadius: 8 },
  smallBtnText: { color: "#ffffff", fontSize: 11, fontWeight: "700" },
  offlineBar: { backgroundColor: "#b45309", paddingHorizontal: 12, paddingVertical: 6 },
  offlineTxt: { color: "#ffffff", fontSize: 11, fontWeight: "700", textAlign: "center" },
  navRow: { flexDirection: "row", padding: 8, gap: 6, backgroundColor: "#e2e8f0" },
  navBtn: { flex: 1, paddingVertical: 8, borderRadius: 8, alignItems: "center" },
  navBtnActive: { backgroundColor: "#0f2744" },
  navTxt: { fontSize: 11, fontWeight: "700", color: "#475569" },
  navTxtActive: { color: "#ffffff" },
  banner: { backgroundColor: "#fef3c7", color: "#78350f", padding: 10, fontSize: 12, fontWeight: "700" },
  body: { padding: 14, gap: 12 },
  card: { backgroundColor: "#ffffff", borderRadius: 14, padding: 14, gap: 10, borderWidth: 1, borderColor: "#e2e8f0" },
  subBox: { backgroundColor: "#f8fafc", padding: 10, borderRadius: 10, gap: 8, borderWidth: 1, borderColor: "#cbd5e1" },
  cardTitle: { fontSize: 14, fontWeight: "800", color: "#0f2744" },
  rowGap: { flexDirection: "row", flexWrap: "wrap", gap: 8, alignItems: "center", justifyContent: "space-between" },
  outlineBtn: { borderWidth: 1, borderColor: "#cbd5e1", borderRadius: 8, paddingHorizontal: 10, paddingVertical: 8, backgroundColor: "#ffffff" },
  btnLbl: { fontSize: 11, fontWeight: "700", color: "#0f2744" },
  primaryBtn: { backgroundColor: "#0b6f53", borderRadius: 8, paddingHorizontal: 12, paddingVertical: 10, alignItems: "center" },
  primaryTxt: { color: "#ffffff", fontWeight: "700", fontSize: 12 },
  walEmpty: { fontSize: 14, color: "#64748b" },
  walRow: { flexDirection: "row", alignItems: "center", gap: 10, padding: 12, borderRadius: 10, backgroundColor: "#f8fafc", borderWidth: 1, borderColor: "#e2e8f0" },
  walRowAttention: { backgroundColor: "#fff7ed", borderColor: "#fdba74" },
  walSummary: { fontSize: 15, fontWeight: "600", color: "#0f172a" },
  walMeta: { fontSize: 13, color: "#475569", marginTop: 2 },
  partyRow: { flexDirection: "row", justifyContent: "space-between", alignItems: "center", padding: 10, borderRadius: 8, backgroundColor: "#f8fafc", borderWidth: 1, borderColor: "#e2e8f0" },
  partyRowActive: { borderColor: "#0b6f53", backgroundColor: "#ebfaf4" },
  input: { borderWidth: 1, borderColor: "#cbd5e1", borderRadius: 8, padding: 9, backgroundColor: "#ffffff" },
  fieldLbl: { fontSize: 13, fontWeight: "600", color: "#334155", marginBottom: -4 },
  fieldErr: { fontSize: 13, color: "#be123c" },
});
