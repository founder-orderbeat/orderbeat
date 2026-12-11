import React, { useState } from "react";
import {
  Image,
  Linking,
  View,
  Text,
  TextInput,
  TouchableOpacity,
  StyleSheet,
  ScrollView,
} from "react-native";
import { DEFAULT_SAAS_API_URL, mobileFetch, MobileSession } from "../lib/api";

const IS_DEV = typeof __DEV__ !== "undefined" ? __DEV__ : process.env.NODE_ENV !== "production";

export function LoginScreen({
  onLoggedIn,
  onPreviewRetailer,
}: {
  onLoggedIn: (session: MobileSession) => void;
  onPreviewRetailer?: () => void;
}) {
  const [step, setStep] = useState<"phone" | "otp">("phone");
  const [showServerConfig, setShowServerConfig] = useState(false);
  const [serverUrl, setServerUrl] = useState(DEFAULT_SAAS_API_URL);
  const [workspaceCode, setWorkspaceCode] = useState("");
  const [phone, setPhone] = useState("");
  const [otp, setOtp] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  async function handleRequestOtp() {
    if (!workspaceCode.trim() || !phone.trim()) {
      setError("Workspace Code and mobile number are required.");
      return;
    }
    setBusy(true);
    setError("");
    try {
      await mobileFetch(serverUrl, "/v1/auth/otp/request", {
        method: "POST",
        body: JSON.stringify({ phone_e164: phone.trim() }),
      });
      setStep("otp");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not send OTP");
    } finally {
      setBusy(false);
    }
  }

  async function handleVerifyOtp() {
    setBusy(true);
    setError("");
    try {
      const ws = await mobileFetch<{
        company_id: string;
        workspace_code: string;
        legal_name: string;
        retailer_portal_enabled: boolean;
      }>(serverUrl, `/v1/workspace/resolve?code=${encodeURIComponent(workspaceCode.trim())}`);

      const auth = await mobileFetch<{
        access_token: string;
        refresh_token: string;
        session_id: string;
        company_id: string;
        user_id: string;
        full_name: string;
        role: MobileSession["role"];
      }>(serverUrl, "/v1/auth/otp/verify", {
        method: "POST",
        body: JSON.stringify({
          company_id: ws.company_id,
          workspace_code: ws.workspace_code,
          phone_e164: phone.trim(),
          otp_code: otp.trim(),
          device_fingerprint: `expo-${phone.trim()}`,
          device_label: "OrderBeat Field App",
        }),
      });

      onLoggedIn({
        serverUrl,
        accessToken: auth.access_token,
        refreshToken: auth.refresh_token,
        sessionId: auth.session_id,
        companyId: auth.company_id,
        workspaceCode: ws.workspace_code,
        legalName: ws.legal_name,
        retailerPortalEnabled: ws.retailer_portal_enabled,
        userId: auth.user_id,
        fullName: auth.full_name,
        role: auth.role,
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : "OTP verification failed");
    } finally {
      setBusy(false);
    }
  }

  /** Opens the sample company: nothing to sign up for, and no SMS code. */
  async function openDemo() {
    setBusy(true);
    setError("");
    try {
      const demo = await mobileFetch<{ enabled: boolean; users?: { user_id: string; role: string }[] }>(serverUrl, "/v1/public/demo");
      const rep = demo.users?.find((u) => u.role === "FIELD_REP");
      if (!demo.enabled || !rep) throw new Error("The demo is not open right now.");
      const auth = await mobileFetch<{ access_token: string; refresh_token: string; session_id: string; company_id: string; user_id: string; full_name: string; role: MobileSession["role"] }>(
        serverUrl,
        "/v1/public/demo/login",
        { method: "POST", body: JSON.stringify({ user_id: rep.user_id, device_fingerprint: `demo-app-${rep.user_id}`, device_label: "Demo phone" }) }
      );
      const ws = await mobileFetch<{ workspace_code: string; legal_name: string; retailer_portal_enabled: boolean }>(serverUrl, "/v1/workspace/resolve?code=DEMO");
      onLoggedIn({
        serverUrl,
        accessToken: auth.access_token,
        refreshToken: auth.refresh_token,
        sessionId: auth.session_id,
        companyId: auth.company_id,
        workspaceCode: ws.workspace_code,
        legalName: ws.legal_name,
        retailerPortalEnabled: ws.retailer_portal_enabled,
        userId: auth.user_id,
        fullName: auth.full_name,
        role: auth.role,
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not open the demo");
    } finally {
      setBusy(false);
    }
  }

  return (
    <ScrollView contentContainerStyle={styles.container} keyboardShouldPersistTaps="handled">
      <View style={styles.brandRow}>
        <Image source={require("../../assets/icon.png")} style={styles.logo} accessibilityIgnoresInvertColors />
        <View>
          <Text style={styles.brand}>OrderBeat</Text>
          <Text style={styles.sub}>Field Operations</Text>
        </View>
      </View>

      <View style={styles.card}>
        {step === "phone" ? (
          <>
            <Text style={styles.title}>Sign in to your workspace</Text>
            <Text style={styles.label}>Workspace Code</Text>
            <TextInput
              style={styles.input}
              value={workspaceCode}
              onChangeText={(t) => setWorkspaceCode(t.toUpperCase())}
              placeholder="e.g. ACME26"
              autoCapitalize="characters"
            />
            <Text style={styles.label}>Mobile number</Text>
            <TextInput
              style={styles.input}
              value={phone}
              onChangeText={setPhone}
              placeholder="+91-98450-11204"
              keyboardType="phone-pad"
            />
            {!!error && <Text style={styles.error}>{error}</Text>}
            <TouchableOpacity style={styles.btn} onPress={() => void handleRequestOtp()} disabled={busy}>
              <Text style={styles.btnText}>{busy ? "Sending OTP..." : "Continue with OTP"}</Text>
            </TouchableOpacity>
          </>
        ) : (
          <>
            <Text style={styles.title}>Enter verification code</Text>
            <Text style={styles.sub}>{workspaceCode} · {phone}</Text>
            <TextInput
              style={styles.input}
              value={otp}
              onChangeText={setOtp}
              placeholder="6-digit OTP"
              keyboardType="number-pad"
            />
            {!!error && <Text style={styles.error}>{error}</Text>}
            <View style={{ flexDirection: "row", gap: 8 }}>
              <TouchableOpacity style={styles.outlineBtn} onPress={() => setStep("phone")}>
                <Text style={styles.outlineTxt}>Back</Text>
              </TouchableOpacity>
              <TouchableOpacity style={[styles.btn, { flex: 1, marginTop: 0 }]} onPress={() => void handleVerifyOtp()} disabled={busy}>
                <Text style={styles.btnText}>{busy ? "Verifying..." : "Verify & Bind Device"}</Text>
              </TouchableOpacity>
            </View>
          </>
        )}
      </View>

      {step === "phone" && (
        <TouchableOpacity style={styles.demoBtn} onPress={() => void openDemo()} disabled={busy}>
          <Text style={styles.outlineTxt}>Try the demo</Text>
        </TouchableOpacity>
      )}

      <TouchableOpacity onPress={() => void Linking.openURL("https://app.orderbeat.in/privacy")}>
        <Text style={styles.link}>Privacy policy</Text>
      </TouchableOpacity>

      <TouchableOpacity onPress={() => setShowServerConfig((v) => !v)}>
        <Text style={styles.link}>
          {showServerConfig ? "Hide On-Prem Server Settings" : "Using On-Premises Server? Configure URL"}
        </Text>
      </TouchableOpacity>

      {showServerConfig && (
        <View style={styles.card}>
          <Text style={styles.label}>On-Premises API Base URL</Text>
          <TextInput style={styles.input} value={serverUrl} onChangeText={setServerUrl} autoCapitalize="none" />
        </View>
      )}

      {IS_DEV && (
        <View style={styles.devBox}>
          <Text style={styles.devTitle}>Development Sandbox Quick-Fill</Text>
          <View style={styles.presetRow}>
            {[
              { label: "Field Rep", code: "ACME26", phone: "+91-98450-11204" },
              { label: "Delivery Exec", code: "ACME26", phone: "+91-98450-33002" },
              { label: "Sales Manager", code: "ACME26", phone: "+91-98450-22001" },
            ].map((p) => (
              <TouchableOpacity
                key={p.phone}
                style={styles.presetChip}
                onPress={() => {
                  setWorkspaceCode(p.code);
                  setPhone(p.phone);
                  setStep("phone");
                }}
              >
                <Text style={styles.presetText}>{p.label}</Text>
              </TouchableOpacity>
            ))}
            {onPreviewRetailer && (
              <TouchableOpacity style={styles.presetChip} onPress={onPreviewRetailer}>
                <Text style={styles.presetText}>Retailer Flag</Text>
              </TouchableOpacity>
            )}
          </View>
        </View>
      )}
    </ScrollView>
  );
}

const styles = StyleSheet.create({
  container: { padding: 20, gap: 14 },
  brandRow: { flexDirection: "row", alignItems: "center", gap: 12, marginTop: 12 },
  logo: { width: 42, height: 42, borderRadius: 12 },
  demoBtn: { borderWidth: 1, borderColor: "#cbd5e1", borderRadius: 12, padding: 14, alignItems: "center", backgroundColor: "#ffffff" },
  brand: { fontSize: 22, fontWeight: "800", color: "#0f2744" },
  sub: { fontSize: 12, color: "#64748b" },
  card: { backgroundColor: "#ffffff", borderRadius: 16, padding: 16, gap: 10, borderWidth: 1, borderColor: "#e2e8f0" },
  title: { fontSize: 16, fontWeight: "800", color: "#0f2744" },
  label: { fontSize: 12, fontWeight: "700", color: "#334155", marginTop: 4 },
  input: { borderWidth: 1, borderColor: "#cbd5e1", borderRadius: 10, padding: 11, fontSize: 14, backgroundColor: "#f8fafc" },
  error: { color: "#be123c", fontSize: 12, fontWeight: "700" },
  btn: { marginTop: 8, backgroundColor: "#0f2744", borderRadius: 12, padding: 14, alignItems: "center" },
  btnText: { color: "#ffffff", fontWeight: "700", fontSize: 14 },
  outlineBtn: { borderWidth: 1, borderColor: "#cbd5e1", borderRadius: 12, paddingHorizontal: 16, justifyContent: "center" },
  outlineTxt: { fontWeight: "700", color: "#0f2744" },
  link: { textAlign: "center", color: "#0b6f53", fontSize: 12, fontWeight: "700" },
  devBox: { marginTop: 12, borderTopWidth: 1, borderTopColor: "#e2e8f0", paddingTop: 12, gap: 8 },
  devTitle: { fontSize: 11, fontWeight: "700", color: "#64748b" },
  presetRow: { flexDirection: "row", flexWrap: "wrap", gap: 6 },
  presetChip: { borderWidth: 1, borderColor: "#cbd5e1", borderRadius: 8, paddingHorizontal: 10, paddingVertical: 6, backgroundColor: "#ffffff" },
  presetText: { fontSize: 11, fontWeight: "600", color: "#0f2744" },
});
