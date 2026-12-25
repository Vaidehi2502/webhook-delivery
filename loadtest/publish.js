// Publish hot-path load test.
//
// Drives POST /v1/events with a ramping arrival rate to find sustained
// throughput and tail latency for the write path (event insert + fan-out to
// endpoints, all in one transaction). This is the headline number for the
// service's ingest capacity.
//
// Run (against a stack started with an admin token):
//
//   k6 run -e ADMIN_TOKEN=$WDS_ADMIN_TOKEN loadtest/publish.js
//
// Tunables (env):
//   BASE_URL     API base URL            (default http://localhost:8080)
//   PEAK_RPS     target requests/sec     (default 500)
//   DURATION     time held at peak       (default 30s)
//   ENDPOINTS    fan-out targets created (default 3)
//   API_KEY      reuse an existing key instead of bootstrapping
import http from "k6/http";
import { check } from "k6";
import { Trend } from "k6/metrics";
import { bootstrap, authHeaders, BASE_URL } from "./lib/bootstrap.js";

const peak = parseInt(__ENV.PEAK_RPS || "500", 10);
const duration = __ENV.DURATION || "30s";

const publishLatency = new Trend("publish_latency_ms", true);

export const options = {
  scenarios: {
    publish: {
      executor: "ramping-arrival-rate",
      startRate: Math.max(1, Math.floor(peak / 10)),
      timeUnit: "1s",
      preAllocatedVUs: Math.max(50, Math.floor(peak / 2)),
      maxVUs: Math.max(200, peak * 2),
      stages: [
        { target: Math.floor(peak / 2), duration: "15s" },
        { target: peak, duration: "15s" },
        { target: peak, duration: duration },
      ],
    },
  },
  thresholds: {
    http_req_failed: ["rate<0.01"], // <1% errors
    "http_req_duration{expected_response:true}": ["p(95)<250", "p(99)<500"],
    publish_latency_ms: ["p(99)<500"],
  },
};

export function setup() {
  return bootstrap();
}

export default function (data) {
  const headers = authHeaders(data.apiKey);
  const body = JSON.stringify({
    type: "loadtest.event",
    payload: { ts: Date.now(), vu: __VU, iter: __ITER },
  });
  const res = http.post(`${BASE_URL}/v1/events`, body, { headers, tags: { name: "publish" } });
  publishLatency.add(res.timings.duration);
  check(res, {
    "status is 201": (r) => r.status === 201,
  });
}
