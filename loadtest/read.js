// Read-path load test.
//
// Seeds a batch of events, then drives the tenant read APIs (list deliveries,
// fetch an event with its deliveries) under a constant VU load to measure read
// latency and throughput independent of the write path.
//
// Run:
//   k6 run -e ADMIN_TOKEN=$WDS_ADMIN_TOKEN loadtest/read.js
//
// Tunables (env):
//   BASE_URL   API base URL        (default http://localhost:8080)
//   VUS        concurrent readers  (default 50)
//   DURATION   test length         (default 30s)
//   SEED       events to pre-create(default 200)
import http from "k6/http";
import { check } from "k6";
import { bootstrap, authHeaders, BASE_URL } from "./lib/bootstrap.js";

const vus = parseInt(__ENV.VUS || "50", 10);
const duration = __ENV.DURATION || "30s";
const seed = parseInt(__ENV.SEED || "200", 10);

export const options = {
  scenarios: {
    read: {
      executor: "constant-vus",
      vus: vus,
      duration: duration,
    },
  },
  thresholds: {
    http_req_failed: ["rate<0.01"],
    "http_req_duration{expected_response:true}": ["p(95)<200", "p(99)<400"],
  },
};

export function setup() {
  const data = bootstrap();
  const headers = authHeaders(data.apiKey);
  const eventIds = [];
  for (let i = 0; i < seed; i++) {
    const res = http.post(
      `${BASE_URL}/v1/events`,
      JSON.stringify({ type: "seed.event", payload: { i } }),
      { headers },
    );
    if (res.status === 201) eventIds.push(res.json("event.id"));
  }
  return { apiKey: data.apiKey, eventIds };
}

export default function (data) {
  const headers = authHeaders(data.apiKey);

  const list = http.get(`${BASE_URL}/v1/deliveries?limit=50`, { headers, tags: { name: "list_deliveries" } });
  check(list, { "list 200": (r) => r.status === 200 });

  if (data.eventIds.length > 0) {
    const id = data.eventIds[Math.floor(Math.random() * data.eventIds.length)];
    const ev = http.get(`${BASE_URL}/v1/events/${id}`, { headers, tags: { name: "get_event" } });
    check(ev, { "get event 200": (r) => r.status === 200 });
  }
}
