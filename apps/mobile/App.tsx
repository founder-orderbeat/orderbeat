import React, { useEffect, useMemo, useState } from "react";
import { Platform, SafeAreaView, StatusBar as RNStatusBar } from "react-native";
import NetInfo from "@react-native-community/netinfo";
import * as SecureStore from "expo-secure-store";
import { StatusBar } from "expo-status-bar";
import { mobileFetch, MobileSession } from "./src/lib/api";
import { SQLiteMasterCache } from "./src/lib/masterCache";
import { SQLiteWalStorage } from "./src/lib/sqliteWalStorage";
import { WalQueue } from "./src/lib/wal";
import { LoginScreen } from "./src/screens/LoginScreen";
import { FieldRepScreen } from "./src/screens/FieldRepScreen";
import {
  DeliveryExecScreen,
  ManagerPulseScreen,
  RetailerFlagScreen,
} from "./src/screens/PersonaScreens";

const SESSION_KEY = "quicksilver_mobile_session_v2";

export default function App() {
  const [session, setSession] = useState<MobileSession | null>(null);
  const [networkOffline, setNetworkOffline] = useState(false);
  const [retailerPreview, setRetailerPreview] = useState(false);

  const wal = useMemo(() => new WalQueue(new SQLiteWalStorage()), []);
  const masterCache = useMemo(() => new SQLiteMasterCache(), []);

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
      if (isOnline && session) {
        void wal.flush(session.serverUrl, session.accessToken);
      }
    });
    return () => unsub();
  }, [session, wal]);

  async function handleLoggedIn(next: MobileSession) {
    setSession(next);
    try {
      await SecureStore.setItemAsync(SESSION_KEY, JSON.stringify(next));
    } catch {
      // ignore
    }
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
    try {
      await SecureStore.deleteItemAsync(SESSION_KEY);
    } catch {
      // ignore
    }
    setSession(null);
  }

  return (
    <SafeAreaView
      style={{
        flex: 1,
        backgroundColor: "#f8fafc",
        paddingTop: Platform.OS === "android" ? RNStatusBar.currentHeight || 0 : 0,
      }}
    >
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
          networkOffline={networkOffline}
          onLogout={handleLogout}
        />
      )}
    </SafeAreaView>
  );
}
