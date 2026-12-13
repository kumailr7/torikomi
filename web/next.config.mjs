// Production: static export, embedded into the Go binary (same origin as the API).
// Development: `next dev` proxies /api to the Go server (set TF_IMPORTIUM_API, default 127.0.0.1:47600).
const dev = process.env.NODE_ENV !== "production";
const api = process.env.TF_IMPORTIUM_API || "http://127.0.0.1:47600";

/** @type {import('next').NextConfig} */
const config = {
  ...(dev ? {} : { output: "export" }),
  reactStrictMode: true,
  poweredByHeader: false,
  ...(dev ? { async rewrites() { return [{ source: "/api/:path*", destination: `${api}/api/:path*` }]; } } : {}),
};
export default config;
