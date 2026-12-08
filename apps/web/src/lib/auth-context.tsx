"use client";

import React, { createContext, useCallback, useContext, useEffect, useState } from "react";
import { apiFetch, ApiError, registerUnauthorizedRefresher, SessionInfo } from "./api";
import { loginWithPasskey } from "./passkeys";

interface AuthContextValue {
  session: SessionInfo | null;
  shiftActive: boolean;
  loading: boolean;
  requestOTP: (phone: string) => Promise<{ expires_at: string; dev_hint_code?: string }>;
  verifyOTPAndLogin: (params: {
    workspaceCode: string;
    phone: string;
    otp: string;
    deviceLabel?: string;
  }) => Promise<SessionInfo>;
  signInWithPasskey: (workspaceCode: string) => Promise<SessionInfo>;
  signInDemo: (userId: string) => Promise<SessionInfo>;
  refreshTokens: () => Promise<string | null>;
  startShift: (cityName: string, areaName: string) => Promise<void>;
  endShift: () => Promise<void>;
  logout: (pendingWalCount: number, force?: boolean) => Promise<void>;
}

const STORAGE_KEY = "orderbeat_web_session_v2";
const AuthContext = createContext<AuthContextValue | null>(null);

export function AuthProvider({ children }: { children: React.ReactNode }) {
  const [session, setSession] = useState<SessionInfo | null>(null);
  const [shiftActive, setShiftActive] = useState(false);
  const [loading, setLoading] = useState(true);

  useEffect(() => {
    try {
      const saved = localStorage.getItem(STORAGE_KEY);
      if (saved) {
        setSession(JSON.parse(saved) as SessionInfo);
      }
    } catch {
      // ignore storage errors
    } finally {
      setLoading(false);
    }
  }, []);

  const requestOTP = useCallback(async (phone: string) => {
    return apiFetch<{ expires_at: string; dev_hint_code?: string }>("/v1/auth/otp/request", {
      method: "POST",
      body: JSON.stringify({ phone_e164: phone }),
    });
  }, []);

  const verifyOTPAndLogin = async ({
    workspaceCode,
    phone,
    otp,
    deviceLabel = "Web Console",
  }: {
    workspaceCode: string;
    phone: string;
    otp: string;
    deviceLabel?: string;
  }) => {
    const ws = await apiFetch<{
      company_id: string;
      workspace_code: string;
      legal_name: string;
    }>(`/v1/workspace/resolve?code=${encodeURIComponent(workspaceCode)}`);

    const authRes = await apiFetch<{
      access_token: string;
      refresh_token: string;
      session_id: string;
      device_id: string;
      company_id: string;
      user_id: string;
      full_name: string;
      role: string;
      can_manage_sync: boolean;
    }>("/v1/auth/otp/verify", {
      method: "POST",
      body: JSON.stringify({
        company_id: ws.company_id,
        workspace_code: ws.workspace_code,
        phone_e164: phone,
        otp_code: otp,
        device_fingerprint: "web-browser-" + phone,
        device_label: deviceLabel,
      }),
    });

    const next: SessionInfo = {
      ...authRes,
      workspace_code: ws.workspace_code,
      legal_name: ws.legal_name,
    };
    setSession(next);
    localStorage.setItem(STORAGE_KEY, JSON.stringify(next));
    return next;
  };

  const signInWithPasskey = async (workspaceCode: string) => {
    const ws = await apiFetch<{ workspace_code: string; legal_name: string }>(
      `/v1/workspace/resolve?code=${encodeURIComponent(workspaceCode)}`
    );
    const authRes = await loginWithPasskey(ws.workspace_code);
    const next: SessionInfo = { ...authRes, workspace_code: ws.workspace_code, legal_name: ws.legal_name };
    setSession(next);
    localStorage.setItem(STORAGE_KEY, JSON.stringify(next));
    return next;
  };

  // Demo workspace: sign in as a sample user, no SMS code.
  const signInDemo = async (userId: string) => {
    const authRes = await apiFetch<Omit<SessionInfo, "workspace_code" | "legal_name">>("/v1/public/demo/login", {
      method: "POST",
      body: JSON.stringify({ user_id: userId, device_fingerprint: "demo-web-" + userId, device_label: "Demo browser" }),
    });
    const ws = await apiFetch<{ workspace_code: string; legal_name: string }>(`/v1/workspace/resolve?code=DEMO`);
    const next: SessionInfo = { ...authRes, workspace_code: ws.workspace_code, legal_name: ws.legal_name };
    setSession(next);
    localStorage.setItem(STORAGE_KEY, JSON.stringify(next));
    return next;
  };

  const refreshTokens = useCallback(async (): Promise<string | null> => {
    if (!session?.refresh_token) return null;
    try {
      const refreshed = await apiFetch<{
        access_token: string;
        refresh_token: string;
      }>("/v1/auth/refresh", {
        method: "POST",
        body: JSON.stringify({ refresh_token: session.refresh_token }),
      });
      const updated = { ...session, access_token: refreshed.access_token, refresh_token: refreshed.refresh_token };
      setSession(updated);
      localStorage.setItem(STORAGE_KEY, JSON.stringify(updated));
      return refreshed.access_token;
    } catch {
      setSession(null);
      localStorage.removeItem(STORAGE_KEY);
      return null;
    }
  }, [session]);

  useEffect(() => {
    registerUnauthorizedRefresher(refreshTokens);
    return () => {
      registerUnauthorizedRefresher(null);
    };
  }, [refreshTokens]);

  const startShift = async (cityName: string, areaName: string) => {
    if (!session) return;
    await apiFetch(
      "/v1/shifts/start",
      { method: "POST", body: JSON.stringify({ city_name: cityName, area_name: areaName }) },
      session.access_token
    );
    setShiftActive(true);
  };

  const endShift = async () => {
    if (!session) return;
    await apiFetch("/v1/shifts/end", { method: "POST" }, session.access_token);
    setShiftActive(false);
  };

  const logout = async (pendingWalCount: number, force = false) => {
    if (!session) return;
    try {
      await apiFetch(
        "/v1/auth/logout",
        { method: "POST", body: JSON.stringify({ pending_wal_count: pendingWalCount, force }) },
        session.access_token
      );
      setSession(null);
      setShiftActive(false);
      localStorage.removeItem(STORAGE_KEY);
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        setSession(null);
        localStorage.removeItem(STORAGE_KEY);
        return;
      }
      throw err;
    }
  };

  return (
    <AuthContext.Provider
      value={{
        session,
        shiftActive,
        loading,
        requestOTP,
        verifyOTPAndLogin,
        signInWithPasskey,
        signInDemo,
        refreshTokens,
        startShift,
        endShift,
        logout,
      }}
    >
      {children}
    </AuthContext.Provider>
  );
}

export function useAuth(): AuthContextValue {
  const ctx = useContext(AuthContext);
  if (!ctx) throw new Error("useAuth must be used inside AuthProvider");
  return ctx;
}
