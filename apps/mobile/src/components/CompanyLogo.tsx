import React, { useEffect, useState } from "react";
import { Image, View } from "react-native";
import { mobileFetch, MobileSession } from "../lib/api";

// The distributor's own logo, as set in OrderBeat Settings, for the app header.
// Shows nothing when the company has no logo or the phone is offline.
export function CompanyLogo({ session, size = 32 }: { session: MobileSession; size?: number }) {
  const [uri, setUri] = useState("");
  useEffect(() => {
    let live = true;
    mobileFetch<{ logo_url?: string }>(session.serverUrl, "/v1/tenant/branding", {}, session.accessToken)
      .then((b) => live && setUri(b.logo_url || ""))
      .catch(() => undefined);
    return () => {
      live = false;
    };
  }, [session.serverUrl, session.accessToken]);
  if (!uri) return null;
  return (
    <View style={{ width: size, height: size, borderRadius: 8, backgroundColor: "#ffffff", padding: 2, marginRight: 8 }}>
      <Image source={{ uri }} style={{ width: "100%", height: "100%" }} resizeMode="contain" accessibilityLabel="Company logo" />
    </View>
  );
}
