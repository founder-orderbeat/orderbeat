import type { NextConfig } from "next";

// Dev-only same-origin API proxy.
// Opt in by setting DEV_API_PROXY_TARGET (e.g. http://127.0.0.1:8080) together with
// NEXT_PUBLIC_API_URL=http://localhost:3000. It is never active in production builds,
// and when the variable is unset this config behaves exactly as before.
const devApiProxyTarget =
  process.env.NODE_ENV !== "production" ? process.env.DEV_API_PROXY_TARGET?.trim() : undefined;

const nextConfig: NextConfig = {
  reactStrictMode: true,
  // The browser tests build into their own folder, so they do not break a
  // `next dev` that is running from .next (see scripts/e2e.sh).
  ...(process.env.NEXT_DIST_DIR ? { distDir: process.env.NEXT_DIST_DIR } : {}),
  ...(devApiProxyTarget
    ? {
        async rewrites() {
          return [{ source: "/v1/:path*", destination: `${devApiProxyTarget}/v1/:path*` }];
        },
      }
    : {}),
};

export default nextConfig;
