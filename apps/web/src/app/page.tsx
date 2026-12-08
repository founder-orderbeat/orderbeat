"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { Building2, KeyRound, Mail, Smartphone, ShieldCheck, ArrowRight } from "lucide-react";
import { useAuth } from "@/lib/auth-context";
import { passkeysSupported } from "@/lib/passkeys";

// The sandbox lists demo accounts and the dev OTP, so it is linked only where it is enabled.
const SANDBOX_ENABLED =
  process.env.NODE_ENV !== "production" || process.env.NEXT_PUBLIC_ENABLE_SANDBOX === "true";

const COUNTRY_CODES = [
  { code: "+91", label: "🇮🇳 +91" },
  { code: "+1", label: "🇺🇸 +1" },
  { code: "+971", label: "🇦🇪 +971" },
  { code: "+44", label: "🇬🇧 +44" },
  { code: "+65", label: "🇸🇬 +65" },
];

export default function LoginPage() {
  const router = useRouter();
  const { session, loading, requestOTP, verifyOTPAndLogin, signInWithPasskey } = useAuth();
  const [passkeyReady, setPasskeyReady] = useState(false);
  useEffect(() => setPasskeyReady(passkeysSupported()), []);
  const [step, setStep] = useState<"phone" | "otp">("phone");
  const [workspaceCode, setWorkspaceCode] = useState("");
  const [countryCode, setCountryCode] = useState("+91");
  const [phone, setPhone] = useState("");
  const [otp, setOtp] = useState("");
  const [devHint, setDevHint] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [nextPath, setNextPath] = useState("");
  const [prefilled, setPrefilled] = useState(false);

  const trimmedIdentifier = phone.trim();
  const isEmailMode = /[a-zA-Z@]/.test(trimmedIdentifier);
  const hasExplicitPlus = trimmedIdentifier.startsWith("+");
  const resolvedIdentifier = isEmailMode
    ? trimmedIdentifier.toLowerCase()
    : hasExplicitPlus
    ? trimmedIdentifier
    : `${countryCode}${trimmedIdentifier.replace(/\D/g, "")}`;

  useEffect(() => {
    if (typeof window !== "undefined") {
      const qs = new URLSearchParams(window.location.search);
      const ws = qs.get("workspace");
      const ph = qs.get("phone");
      const nx = qs.get("next") || "";
      if (ws) setWorkspaceCode(ws.toUpperCase());
      if (ph) setPhone(ph);
      if (ws || ph) setPrefilled(true);
      if (nx.startsWith("/") && !nx.startsWith("//")) setNextPath(nx);
    }
  }, []);

  useEffect(() => {
    const hasQsPrefill =
      typeof window !== "undefined" &&
      (new URLSearchParams(window.location.search).has("workspace") ||
        new URLSearchParams(window.location.search).has("phone"));
    if (!loading && session && !prefilled && !hasQsPrefill) {
      router.replace(
        session.role === "SUPER_ADMIN"
          ? "/super-admin"
          : session.role === "PLATFORM_ADMIN" || session.role === "PLATFORM_SUPPORT"
          ? "/admin?tab=tenants"
          : session.role === "PLATFORM_SALES"
          ? "/admin?tab=leads"
          : "/ops"
      );
    }
  }, [loading, session, router, prefilled]);

  async function handleRequestOtp(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const res = await requestOTP(resolvedIdentifier);
      if (res.dev_hint_code) setDevHint(res.dev_hint_code);
      setStep("otp");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not request OTP");
    } finally {
      setBusy(false);
    }
  }

  function landingPathFor(role: string) {
    return (
      nextPath ||
      (role === "SUPER_ADMIN"
        ? "/super-admin"
        : role === "PLATFORM_ADMIN" || role === "PLATFORM_SUPPORT"
        ? "/admin?tab=tenants"
        : role === "PLATFORM_SALES"
        ? "/admin?tab=leads"
        : "/ops")
    );
  }

  async function handlePasskey() {
    if (!workspaceCode.trim()) {
      setError("Enter your Workspace Code first, then use your passkey.");
      return;
    }
    setBusy(true);
    setError("");
    try {
      const signedIn = await signInWithPasskey(workspaceCode.trim());
      router.push(landingPathFor(signedIn.role));
    } catch (err) {
      setError(
        err instanceof DOMException && err.name === "NotAllowedError"
          ? "Passkey sign-in was cancelled or no passkey is saved on this device for this workspace."
          : err instanceof Error
          ? err.message
          : "Passkey sign-in failed"
      );
    } finally {
      setBusy(false);
    }
  }

  async function handleVerify(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const verified = await verifyOTPAndLogin({ workspaceCode, phone: resolvedIdentifier, otp });
      router.push(
        nextPath ||
          (verified.role === "SUPER_ADMIN"
            ? "/super-admin"
            : verified.role === "PLATFORM_ADMIN" || verified.role === "PLATFORM_SUPPORT"
            ? "/admin?tab=tenants"
            : verified.role === "PLATFORM_SALES"
            ? "/admin?tab=leads"
            : "/ops")
      );
    } catch (err) {
      setError(err instanceof Error ? err.message : "Invalid OTP or workspace");
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="grid min-h-screen lg:grid-cols-2">
      <div className="hidden flex-col justify-between bg-brand-navy p-12 text-white lg:flex">
        <div className="flex items-center gap-3">
          {/* eslint-disable-next-line @next/next/no-img-element */}
          <img
            src="/brand-icon.svg"
            alt="OrderBeat"
            className="h-10 w-10 rounded-xl border border-white/10 object-cover"
          />
          <div>
            <div className="text-lg font-bold">OrderBeat</div>
            <div className="text-xs text-teal-300">AI Distribution Platform for Tally</div>
          </div>
        </div>

        <div className="space-y-4">
          <h1 className="text-3xl font-bold leading-tight">
            Orders, deliveries and collections that land straight in Tally.
          </h1>
          <p className="max-w-md text-sm text-slate-300">
            Your field team takes orders at the outlet, delivery staff record proof of delivery,
            and everything syncs to TallyPrime with the right GST — even when the phone is offline.
          </p>
          <div className="flex items-center gap-2 text-xs text-teal-300">
            <ShieldCheck className="h-4 w-4" /> Each company&apos;s data is kept separate and private
          </div>
        </div>

        <div className="text-xs text-slate-400">
          Works with TallyPrime through a small connector on your office PC
        </div>
      </div>

      <div className="flex items-center justify-center bg-slate-50 p-6">
        <div className="w-full max-w-md rounded-2xl border border-slate-200 bg-white p-8 shadow-sm">
          <div className="mb-6 flex items-center gap-3 lg:hidden">
            {/* eslint-disable-next-line @next/next/no-img-element */}
            <img src="/brand-icon.svg" alt="" className="h-9 w-9 rounded-lg object-cover" />
            <div className="text-base font-bold text-brand-navy">OrderBeat</div>
          </div>
          <h2 className="text-xl font-bold text-brand-navy">Sign in to Workspace</h2>
          <p className="mt-1 text-xs text-slate-500">
            Enter your company Workspace Code and registered mobile number.
          </p>

          {step === "phone" ? (
            <form onSubmit={handleRequestOtp} className="mt-6 space-y-4">
              <label className="block text-xs font-semibold text-slate-700">
                <span className="mb-1.5 flex items-center gap-1.5">
                  <Building2 className="h-3.5 w-3.5 text-teal-700" /> Workspace Code
                </span>
                <input
                  value={workspaceCode}
                  onChange={(e) => setWorkspaceCode(e.target.value.toUpperCase())}
                  placeholder="e.g. ACME26"
                  required
                  className="w-full rounded-xl border border-slate-300 px-3.5 py-2.5 font-mono text-sm focus:border-teal-600 focus:outline-none"
                />
              </label>

              <label className="block text-xs font-semibold text-slate-700">
                <span className="mb-1.5 flex items-center justify-between gap-1.5">
                  <span className="flex items-center gap-1.5">
                    {isEmailMode ? (
                      <Mail className="h-3.5 w-3.5 text-teal-700" />
                    ) : (
                      <Smartphone className="h-3.5 w-3.5 text-teal-700" />
                    )}
                    {isEmailMode ? "Email Address" : "Mobile Number or Email"}
                  </span>
                  {isEmailMode && (
                    <span className="rounded-full bg-teal-50 px-2 py-0.5 text-[12px] font-semibold text-teal-700">
                      Email OTP
                    </span>
                  )}
                </span>
                <div className="flex gap-2">
                  {!isEmailMode && !hasExplicitPlus && (
                    <select
                      aria-label="Country code"
                      value={countryCode}
                      onChange={(e) => setCountryCode(e.target.value)}
                      className="rounded-xl border border-slate-300 bg-slate-50 px-2.5 py-2.5 font-mono text-sm text-slate-700 focus:border-teal-600 focus:outline-none"
                    >
                      {COUNTRY_CODES.map((c) => (
                        <option key={c.code} value={c.code}>
                          {c.label}
                        </option>
                      ))}
                    </select>
                  )}
                  <input
                    value={phone}
                    onChange={(e) => setPhone(e.target.value)}
                    placeholder="9845044003 or you@company.com"
                    required
                    className="w-full rounded-xl border border-slate-300 px-3.5 py-2.5 font-mono text-sm focus:border-teal-600 focus:outline-none"
                  />
                </div>
              </label>

              {error && (
                <div className="rounded-xl border border-rose-200 bg-rose-50 px-3 py-2 text-xs font-semibold text-rose-700">
                  {error}
                </div>
              )}

              <button
                type="submit"
                disabled={busy}
                className="flex w-full items-center justify-center gap-2 rounded-xl bg-brand-navy py-3 text-sm font-semibold text-white transition hover:bg-teal-700 disabled:opacity-50"
              >
                {busy ? "Sending OTP..." : "Continue with OTP"}
                <ArrowRight className="h-4 w-4" />
              </button>
            </form>
          ) : (
            <form onSubmit={handleVerify} className="mt-6 space-y-4">
              <div className="rounded-xl bg-slate-50 px-3.5 py-2.5 text-xs text-slate-600">
                Workspace <span className="font-mono font-bold">{workspaceCode}</span> ·{" "}
                <span className="font-mono">{resolvedIdentifier}</span>
              </div>

              <label className="block text-xs font-semibold text-slate-700">
                <span className="mb-1.5 flex items-center gap-1.5">
                  <KeyRound className="h-3.5 w-3.5 text-teal-700" /> 6-Digit Verification Code
                </span>
                <input
                  value={otp}
                  onChange={(e) => setOtp(e.target.value)}
                  placeholder="Enter 6-digit OTP"
                  required
                  className="w-full rounded-xl border border-slate-300 px-3.5 py-2.5 font-mono text-sm tracking-widest focus:border-teal-600 focus:outline-none"
                />
              </label>

              {devHint && (
                <div className="text-xs font-mono text-slate-500">
                  Dev SMS hint: {devHint}
                </div>
              )}

              {error && (
                <div className="rounded-xl border border-rose-200 bg-rose-50 px-3 py-2 text-xs font-semibold text-rose-700">
                  {error}
                </div>
              )}

              <div className="flex gap-2">
                <button
                  type="button"
                  onClick={() => setStep("phone")}
                  className="rounded-xl border border-slate-300 px-4 py-3 text-xs font-semibold text-slate-700"
                >
                  Back
                </button>
                <button
                  type="submit"
                  disabled={busy}
                  className="flex-1 rounded-xl bg-brand-navy py-3 text-sm font-semibold text-white transition hover:bg-teal-700 disabled:opacity-50"
                >
                  {busy ? "Verifying..." : "Verify & Sign In"}
                </button>
              </div>
            </form>
          )}

          {step === "phone" && passkeyReady && (
            <button
              type="button"
              onClick={() => void handlePasskey()}
              disabled={busy}
              className="mt-3 flex w-full items-center justify-center gap-2 rounded-xl border border-slate-300 py-3 text-sm font-semibold text-slate-700 transition hover:bg-slate-50 disabled:opacity-50"
            >
              <KeyRound className="h-4 w-4" /> Sign in with a passkey
            </button>
          )}

          <div className="mt-6 flex items-center justify-between border-t border-slate-100 pt-4 text-xs text-slate-500">
            <span>Sign in with a one-time code or a passkey</span>
            {SANDBOX_ENABLED && (
              <Link
                href="/sandbox"
                className="font-semibold text-teal-700 hover:text-brand-navy hover:underline"
              >
                Sandbox Accounts &rarr;
              </Link>
            )}
          </div>
        </div>
      </div>
    </div>
  );
}
