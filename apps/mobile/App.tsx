import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { KeyboardAvoidingView } from "react-native";
import { SafeAreaProvider, SafeAreaView } from "react-native-safe-area-context";
import NetInfo from "@react-native-community/netinfo";
import * as SecureStore from "expo-secure-store";
import { StatusBar } from "expo-status-bar";
import { mobileFetch, MobileSession, refreshAccessToken, setAuthRefresher } from "./src/lib/api";
import { SQLiteMasterCache } from "./src/lib/masterCache";
import { SQLiteWalStorage } from "./src/lib/sqliteWalStorage";
import { TokenSource, WalQueue } from "./src/lib/wal";
import { LoginScreen } from "./src/screens/LoginScreen";
import { FieldRepScreen } from "./src/screens/FieldRepScreen";
import {
  DeliveryExecScreen,
  ManagerPulseScreen,
  RetailerFlagScreen,
} from "./src/screens/PersonaScreens";

const SESSION_KEY = "orderbeat_mobile_session_v2";

export default function App() {
  const [session, setSession] = useState<MobileSession | null>(null);
  const [networkOffline, setNetworkOffline] = useState(false);
  const [retailerPreview, setRetailerPreview] = useState(false);

  const wal = useMemo(() => new WalQueue(new SQLiteWalStorage()), []);
  const masterCache = useMemo(() => new SQLiteMasterCache(), []);

  // Latest session for callbacks that outlive a render (refresh, background flush).
  const sessionRef = useRef<MobileSession | null>(null);
  sessionRef.current = session;

  const persistSession = useCallback(async (next: MobileSession | null) => {
    sessionRef.current = next;
    setSession(next);
    try {
      if (next) await SecureStore.setItemAsync(SESSION_KEY, JSON.stringify(next));
      else await SecureStore.deleteItemAsync(SESSION_KEY);
    } catch {
      // SecureStore unavailable in web/test runtime
    }
  }, []);

  // Swap the refresh token for a new access token. Returns null when the session
  // is gone (revoked, expired after 30 days); queued work stays on the device.
  useEffect(() => {
    setAuthRefresher(async () => {
      const cur = sessionRef.current;
      if (!cur?.refreshToken) return null;
      try {
        const res = await fetch(`${cur.serverUrl.replace(/\/+$/, "")}/v1/auth/refresh`, {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ refresh_token: cur.refreshToken }),
        });
        if (!res.ok) return null;
        const data = (await res.json()) as { access_token: string; refresh_token: string; session_id?: string };
        await persistSession({ ...cur, accessToken: data.access_token, refreshToken: data.refresh_token });
        return data.access_token;
      } catch {
        return null; // offline: try again on the next flush
      }
    });
    return () => setAuthRefresher(null);
  }, [persistSession]);

  const tokenSource: TokenSource = useMemo(
    () => ({
      getToken: () => sessionRef.current?.accessToken ?? "",
      refresh: () => refreshAccessToken(),
    }),
    []
  );

  useEffect(() => {
    void (async () => {
      try {
        const raw = await SecureStore.getItemAsync(SESSION_KEY);
        if (raw) {
          setSession(JSON.parse(raw) as MobileSession);
        }
      } catch {
        // SecureStore unavailable in web/test runtime
      }
    })();
  }, []);

  useEffect(() => {
    const unsub = NetInfo.addEventListener((state) => {
      const isOnline = Boolean(state.isConnected && state.isInternetReachable !== false);
      setNetworkOffline(!isOnline);
      const cur = sessionRef.current;
      if (isOnline && cur) {
        void wal.flush(cur.serverUrl, tokenSource);
      }
    });
    return () => unsub();
  }, [wal, tokenSource]);

  async function handleLoggedIn(next: MobileSession) {
    await persistSession(next);
  }

  async function handleLogout(pendingWal: number, force: boolean) {
    if (!session) return;
    try {
      await mobileFetch(
        session.serverUrl,
        "/v1/auth/logout",
        {
          method: "POST",
          body: JSON.stringify({ pending_wal_count: pendingWal, force }),
        },
        session.accessToken
      );
    } catch {
      // Session revoked or offline
    }
    await persistSession(null);
  }

  return (
    <SafeAreaProvider>
    <SafeAreaView style={{ flex: 1, backgroundColor: "#f8fafc" }}>
    <KeyboardAvoidingView behavior="padding" style={{ flex: 1 }}>
      <StatusBar style="dark" />
      {retailerPreview ? (
        <RetailerFlagScreen onLogout={() => setRetailerPreview(false)} />
      ) : !session ? (
        <LoginScreen
          onLoggedIn={(s) => void handleLoggedIn(s)}
          onPreviewRetailer={() => setRetailerPreview(true)}
        />
      ) : session.role === "DELIVERY_EXEC" ? (
        <DeliveryExecScreen
          session={session}
          wal={wal}
          offline={networkOffline}
          onLogout={() => void handleLogout(0, true)}
        />
      ) : session.role === "SALES_MGR" || session.role === "ADMIN" ? (
        <ManagerPulseScreen
          session={session}
          onLogout={() => void handleLogout(0, true)}
        />
      ) : (
        <FieldRepScreen
          session={session}
          wal={wal}
          masterCache={masterCache}
          tokenSource={tokenSource}
          networkOffline={networkOffline}
          onLogout={handleLogout}
        />
      )}
    </KeyboardAvoidingView>
    </SafeAreaView>
    </SafeAreaProvider>
  );
}
