import React, { useEffect, useState } from "react";
import { View, Text, TextInput, TouchableOpacity, ScrollView, StyleSheet } from "react-native";
import { fmtINR, mobileFetch, MobileSession } from "../lib/api";
import { WalQueue } from "../lib/wal";
import { CompanyLogo } from "../components/CompanyLogo";

export function DeliveryExecScreen({
  session,
  wal,
  offline,
  onLogout,
}: {
  session: MobileSession;
  wal: WalQueue;
  offline: boolean;
  onLogout: () => void;
}) {
  const [vouchers, setVouchers] = useState<{ id: string; voucher_number: string; party_name: string; net_amount: number }[]>([]);
  const [vans, setVans] = useState<{ id: string; van_label: string }[]>([]);
  const [selectedVoucherId, setSelectedVoucherId] = useState("");
  const [selectedVanId, setSelectedVanId] = useState("");
  const [cratesIn, setCratesIn] = useState("4");
  const [cratesOut, setCratesOut] = useState("3");
  const [collectionMode, setCollectionMode] = useState<"CASH" | "UPI" | "CREDIT">("CASH");
  const [collectedAmt, setCollectedAmt] = useState("14160");
  const [unsoldBoxes, setUnsoldBoxes] = useState("6");
  const [remark, setRemark] = useState("All challans accounted · 0 shortage");
  const [msg, setMsg] = useState("");

  useEffect(() => {
    void (async () => {
      try {
        const [vc, vn] = await Promise.all([
          mobileFetch<{ items: typeof vouchers }>(session.serverUrl, "/v1/vouchers", {}, session.accessToken),
          mobileFetch<{ items: typeof vans }>(session.serverUrl, "/v1/vans", {}, session.accessToken),
        ]);
        setVouchers(vc.items || []);
        setVans(vn.items || []);
        if (vc.items?.[0]) setSelectedVoucherId(vc.items[0].id);
        if (vn.items?.[0]) setSelectedVanId(vn.items[0].id);
      } catch {
        // Offline fallback
      }
    })();
  }, [session]);

  async function submitPod() {
    const vId = selectedVoucherId || vouchers[0]?.id;
    if (!vId) {
      setMsg("No active challan/voucher available.");
      return;
    }
    const payload = {
      voucher_id: vId,
      crates_delivered: Number(cratesIn) || 0,
      crates_returned: Number(cratesOut) || 0,
      collection_mode: collectionMode,
      collected_amount: Number(collectedAmt) || 0,
    };
    if (offline) {
      await wal.enqueue({ opType: "POD", endpoint: "/v1/deliveries/pod", summary: `POD +${cratesIn}/-${cratesOut}`, payload });
      setMsg("Offline: delivery proof saved on this phone; it will send when you are back online.");
      return;
    }
    try {
      await mobileFetch(session.serverUrl, "/v1/deliveries/pod", { method: "POST", body: JSON.stringify(payload) }, session.accessToken);
      setMsg(`POD recorded (+${cratesIn}/-${cratesOut} crates · ${fmtINR(payload.collected_amount)}).`);
    } catch (err) {
      setMsg(err instanceof Error ? err.message : "POD capture failed");
    }
  }

  async function settleEod() {
    const vanId = selectedVanId || vans[0]?.id;
    if (!vanId) {
      setMsg("No van mapped in system.");
      return;
    }
    const amt = Number(collectedAmt) || 0;
    const payload = {
      van_id: vanId,
      unsold_return_boxes: Number(unsoldBoxes) || 0,
      cash_collected: collectionMode === "CASH" ? amt : 0,
      upi_settled: collectionMode === "UPI" ? amt : 0,
      variance_remarks: remark,
    };
    if (offline) {
      await wal.enqueue({ opType: "VAN_EOD", endpoint: "/v1/deliveries/van-eod", summary: `Van EOD (${remark})`, payload });
      setMsg("Offline: van end-of-day saved on this phone; it will send when you are back online.");
      return;
    }
    try {
      await mobileFetch(session.serverUrl, "/v1/deliveries/van-eod", { method: "POST", body: JSON.stringify(payload) }, session.accessToken);
      setMsg(`Van EOD settled (${remark}).`);
    } catch (err) {
      setMsg(err instanceof Error ? err.message : "Van EOD failed");
    }
  }

  return (
    <ScrollView contentContainerStyle={styles.wrap}>
      <View style={styles.header}>
        <View style={{ flexDirection: "row", alignItems: "center", flexShrink: 1 }}>
          <CompanyLogo session={session} size={28} />
          <Text style={styles.title}>{session.fullName} · Delivery POD &amp; EOD</Text>
        </View>
        <TouchableOpacity onPress={onLogout}><Text style={styles.logout}>Logout</Text></TouchableOpacity>
      </View>
      {!!msg && <Text style={styles.banner}>{msg}</Text>}
      <View style={styles.card}>
        <Text style={styles.cardTitle}>Challan POD &amp; Crate Tracking ({vouchers.length})</Text>
        {vouchers.slice(0, 5).map((v) => (
          <TouchableOpacity
            key={v.id}
            style={[styles.row, { padding: 8, borderRadius: 8, borderWidth: 1, borderColor: selectedVoucherId === v.id ? "#0b6f53" : "#e2e8f0" }]}
            onPress={() => {
              setSelectedVoucherId(v.id);
              setCollectedAmt(String(Math.round(v.net_amount)));
            }}
          >
            <Text style={{ fontWeight: "700", fontSize: 12 }}>{v.voucher_number} · {v.party_name || "Customer"}</Text>
            <Text style={{ fontSize: 12 }}>{fmtINR(v.net_amount)}</Text>
          </TouchableOpacity>
        ))}
        <View style={{ flexDirection: "row", gap: 6 }}>
          {(["CASH", "UPI", "CREDIT"] as const).map((m) => (
            <TouchableOpacity
              key={m}
              onPress={() => setCollectionMode(m)}
              style={{ flex: 1, padding: 8, borderRadius: 8, borderWidth: 1, borderColor: collectionMode === m ? "#0b6f53" : "#cbd5e1", alignItems: "center" }}
            >
              <Text style={{ fontWeight: "700", fontSize: 11 }}>{m}</Text>
            </TouchableOpacity>
          ))}
        </View>
        <TextInput style={styles.input} value={cratesIn} onChangeText={setCratesIn} keyboardType="numeric" placeholder="Crates Delivered" />
        <TextInput style={styles.input} value={cratesOut} onChangeText={setCratesOut} keyboardType="numeric" placeholder="Crates Returned" />
        <TextInput style={styles.input} value={collectedAmt} onChangeText={setCollectedAmt} keyboardType="numeric" placeholder="Collected Amount" />
        <TouchableOpacity style={styles.btn} onPress={() => void submitPod()}>
          <Text style={styles.btnTxt}>Capture POD &amp; Crates ({collectionMode})</Text>
        </TouchableOpacity>
      </View>
      <View style={styles.card}>
        <Text style={styles.cardTitle}>Van End-of-Day Handover ({vans.length} vans)</Text>
        {vans.map((vn) => (
          <TouchableOpacity
            key={vn.id}
            style={[styles.row, { padding: 8, borderRadius: 8, borderWidth: 1, borderColor: selectedVanId === vn.id ? "#0b6f53" : "#e2e8f0" }]}
            onPress={() => setSelectedVanId(vn.id)}
          >
            <Text style={{ fontWeight: "700", fontSize: 12 }}>{vn.van_label}</Text>
          </TouchableOpacity>
        ))}
        <TextInput style={styles.input} value={unsoldBoxes} onChangeText={setUnsoldBoxes} keyboardType="numeric" placeholder="Unsold Return Boxes" />
        <TextInput style={styles.input} value={remark} onChangeText={setRemark} />
        <TouchableOpacity style={styles.btn} onPress={() => void settleEod()}>
          <Text style={styles.btnTxt}>Settle Van EOD (Stock Journal + Receipt)</Text>
        </TouchableOpacity>
      </View>
    </ScrollView>
  );
}

export function ManagerPulseScreen({
  session,
  onLogout,
}: {
  session: MobileSession;
  onLogout: () => void;
}) {
  const [pending, setPending] = useState<{ id: string; voucher_number: string; net_amount: number }[]>([]);
  const [expenses, setExpenses] = useState<{ id: string; category: string; amount: number; notes: string; approval_state: string }[]>([]);
  const [presence, setPresence] = useState<{ user_id: string; full_name: string; role: string; shift_status: string }[]>([]);
  const [msg, setMsg] = useState("");

  async function loadPulse() {
    try {
      const [vc, ex, pr] = await Promise.all([
        mobileFetch<{ items: typeof pending }>(session.serverUrl, "/v1/vouchers?workflow_state=PENDING_APPROVAL", {}, session.accessToken),
        mobileFetch<{ items: typeof expenses }>(session.serverUrl, "/v1/expenses", {}, session.accessToken),
        mobileFetch<{ items: typeof presence }>(session.serverUrl, "/v1/presence", {}, session.accessToken),
      ]);
      setPending(vc.items || []);
      setExpenses((ex.items || []).filter((e) => e.approval_state === "PENDING_APPROVAL"));
      setPresence(pr.items || []);
    } catch {
      // ignore
    }
  }

  useEffect(() => {
    void loadPulse();
  }, [session]);

  return (
    <ScrollView contentContainerStyle={styles.wrap}>
      <View style={styles.header}>
        <View style={{ flexDirection: "row", alignItems: "center", flexShrink: 1 }}>
          <CompanyLogo session={session} size={28} />
          <Text style={styles.title}>{session.fullName} · Manager Pulse</Text>
        </View>
        <TouchableOpacity onPress={onLogout}><Text style={styles.logout}>Logout</Text></TouchableOpacity>
      </View>
      {!!msg && <Text style={styles.banner}>{msg}</Text>}

      <View style={styles.card}>
        <Text style={styles.cardTitle}>Live Team Presence ({presence.length})</Text>
        {presence.map((p) => (
          <View key={p.user_id} style={styles.row}>
            <Text>{p.full_name} ({p.role})</Text>
            <Text style={{ fontWeight: "700", fontSize: 11 }}>{p.shift_status}</Text>
          </View>
        ))}
      </View>

      <View style={styles.card}>
        <Text style={styles.cardTitle}>Pending Credit-Override Approvals ({pending.length})</Text>
        {pending.map((v) => (
          <View key={v.id} style={styles.row}>
            <Text style={{ fontWeight: "700" }}>{v.voucher_number} · {fmtINR(v.net_amount)}</Text>
            <View style={{ flexDirection: "row", gap: 6 }}>
              <TouchableOpacity
                style={styles.approveBtn}
                onPress={async () => {
                  try {
                    await mobileFetch(session.serverUrl, `/v1/vouchers/${v.id}/approve`, { method: "POST" }, session.accessToken);
                    setMsg(`Approved ${v.voucher_number}.`);
                    void loadPulse();
                  } catch (err) {
                    setMsg(err instanceof Error ? err.message : "Approve failed");
                  }
                }}
              >
                <Text style={styles.btnTxt}>Approve</Text>
              </TouchableOpacity>
              <TouchableOpacity
                style={styles.holdBtn}
                onPress={async () => {
                  try {
                    await mobileFetch(session.serverUrl, `/v1/vouchers/${v.id}/hold`, { method: "POST" }, session.accessToken);
                    setMsg(`Held ${v.voucher_number}.`);
                    void loadPulse();
                  } catch (err) {
                    setMsg(err instanceof Error ? err.message : "Hold failed");
                  }
                }}
              >
                <Text style={styles.btnTxt}>Hold</Text>
              </TouchableOpacity>
            </View>
          </View>
        ))}
      </View>

      <View style={styles.card}>
        <Text style={styles.cardTitle}>Pending Expense Claims ({expenses.length})</Text>
        {expenses.map((ex) => (
          <View key={ex.id} style={styles.row}>
            <Text style={{ fontWeight: "700" }}>{ex.category} · {fmtINR(ex.amount)}</Text>
            <TouchableOpacity
              style={styles.approveBtn}
              onPress={async () => {
                try {
                  await mobileFetch(session.serverUrl, `/v1/expenses/${ex.id}/review`, { method: "POST", body: JSON.stringify({ action: "APPROVED" }) }, session.accessToken);
                  setMsg(`Approved expense ${fmtINR(ex.amount)}.`);
                  void loadPulse();
                } catch (err) {
                  setMsg(err instanceof Error ? err.message : "Expense approval failed");
                }
              }}
            >
              <Text style={styles.btnTxt}>Approve</Text>
            </TouchableOpacity>
          </View>
        ))}
      </View>
    </ScrollView>
  );
}

export function RetailerFlagScreen({ onLogout }: { onLogout: () => void }) {
  return (
    <View style={styles.wrap}>
      <View style={styles.card}>
        <Text style={styles.cardTitle}>Retailer Self-Service App (Phase 2)</Text>
        <Text>Disabled in Phase 1 (retailer_portal_enabled = false).</Text>
        <TouchableOpacity style={styles.btn} onPress={onLogout}>
          <Text style={styles.btnTxt}>Back to Login</Text>
        </TouchableOpacity>
      </View>
    </View>
  );
}

const styles = StyleSheet.create({
  wrap: { padding: 14, gap: 12 },
  header: { backgroundColor: "#0f2744", padding: 14, borderRadius: 12, flexDirection: "row", justifyContent: "space-between", alignItems: "center" },
  title: { color: "#ffffff", fontWeight: "800", fontSize: 15 },
  logout: { color: "#a2e6cc", fontWeight: "700", fontSize: 12 },
  banner: { backgroundColor: "#ecfdf5", color: "#047857", padding: 10, borderRadius: 8, fontWeight: "700", fontSize: 12 },
  card: { backgroundColor: "#ffffff", borderRadius: 12, padding: 14, gap: 10, borderWidth: 1, borderColor: "#e2e8f0" },
  cardTitle: { fontSize: 14, fontWeight: "800", color: "#0f2744" },
  input: { borderWidth: 1, borderColor: "#cbd5e1", borderRadius: 8, padding: 9 },
  btn: { backgroundColor: "#0b6f53", padding: 11, borderRadius: 8, alignItems: "center" },
  btnTxt: { color: "#ffffff", fontWeight: "700", fontSize: 12 },
  row: { flexDirection: "row", justifyContent: "space-between", alignItems: "center", paddingVertical: 6 },
  approveBtn: { backgroundColor: "#059669", paddingHorizontal: 10, paddingVertical: 6, borderRadius: 6 },
  holdBtn: { backgroundColor: "#b45309", paddingHorizontal: 10, paddingVertical: 6, borderRadius: 6 },
});
