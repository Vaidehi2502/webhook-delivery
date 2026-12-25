// Shared setup helpers for the k6 load tests.
//
// Either supply a ready-to-use tenant API key via API_KEY, or supply ADMIN_TOKEN
// and let setup() bootstrap a throwaway tenant, key, and endpoint through the
// admin API.
import http from "k6/http";
import { fail } from "k6";

export const BASE_URL = __ENV.BASE_URL || "http://localhost:8080";

// bootstrap returns { apiKey, endpointId }, creating them when only an admin
// token is available. ENDPOINTS controls how many delivery targets the publish
// fan-out writes to (default 1).
export function bootstrap() {
  if (__ENV.API_KEY) {
    return { apiKey: __ENV.API_KEY, endpointId: __ENV.ENDPOINT_ID || "" };
  }

  const admin = __ENV.ADMIN_TOKEN;
  if (!admin) {
    fail("set API_KEY, or ADMIN_TOKEN so setup can bootstrap a tenant");
  }
  const adminHeaders = { Authorization: `Bearer ${admin}`, "Content-Type": "application/json" };

  const t = http.post(`${BASE_URL}/v1/tenants`, JSON.stringify({ name: `loadtest-${Date.now()}` }), {
    headers: adminHeaders,
  });
  if (t.status !== 201) fail(`create tenant failed: ${t.status} ${t.body}`);
  const tenantId = t.json("id");

  const k = http.post(`${BASE_URL}/v1/tenants/${tenantId}/api-keys`, JSON.stringify({ name: "loadtest" }), {
    headers: adminHeaders,
  });
  if (k.status !== 201) fail(`create api key failed: ${k.status} ${k.body}`);
  const apiKey = k.json("key");

  const tenantHeaders = { Authorization: `Bearer ${apiKey}`, "Content-Type": "application/json" };
  const nEndpoints = parseInt(__ENV.ENDPOINTS || "1", 10);
  let endpointId = "";
  for (let i = 0; i < nEndpoints; i++) {
    const e = http.post(
      `${BASE_URL}/v1/endpoints`,
      JSON.stringify({ url: "https://example.com/webhooks", description: `loadtest-${i}` }),
      { headers: tenantHeaders },
    );
    if (e.status !== 201) fail(`create endpoint failed: ${e.status} ${e.body}`);
    endpointId = e.json("id");
  }

  return { apiKey, endpointId };
}

export function authHeaders(apiKey) {
  return { Authorization: `Bearer ${apiKey}`, "Content-Type": "application/json" };
}
