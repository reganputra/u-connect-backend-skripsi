import http from "k6/http";
import { check, sleep } from "k6";

const BASE = __ENV.BASE_URL || "https://149.41.206.188.sslip.io";
const PEAK_VUS = Number(__ENV.PEAK_VUS || 50);

export const options = {
  stages: [
    { duration: "20s", target: Math.max(5, Math.floor(PEAK_VUS / 5)) }, // warm-up
    { duration: "1m", target: PEAK_VUS },                                // steady load
    { duration: "20s", target: 0 },                                      // cool-down
  ],
  thresholds: {
    http_req_failed: ["rate<0.01"],
    http_req_duration: ["p(95)<500"],
  },
};

export function setup() {
  const email = __ENV.TEST_EMAIL;
  const password = __ENV.TEST_PASSWORD;
  if (!email || !password) {
    throw new Error("Set TEST_EMAIL and TEST_PASSWORD env vars before running k6");
  }

  const res = http.post(
    `${BASE}/api/auth/login`,
    JSON.stringify({ email, password }),
    { headers: { "Content-Type": "application/json" } }
  );
  const ok = check(res, { "login 200": (r) => r.status === 200 });
  if (!ok) {
    throw new Error(`Login failed (${res.status}): ${res.body}`);
  }
  return { token: res.json("data.token") };
}

export default function (data) {
  const params = {
    headers: { Authorization: `Bearer ${data.token}` },
  };

  const r1 = http.get(`${BASE}/api/feed?page=1&limit=20`, params);
  check(r1, { "feed 200": (r) => r.status === 200 });

  const r2 = http.get(`${BASE}/api/announcements/active`, params);
  check(r2, { "announcements 200": (r) => r.status === 200 });

  const r3 = http.get(`${BASE}/api/notifications/unread-count`, params);
  check(r3, { "unread-count 200": (r) => r.status === 200 });

  const r4 = http.get(`${BASE}/api/events?page=1&limit=20`, params);
  check(r4, { "events 200": (r) => r.status === 200 });

  const r5 = http.get(`${BASE}/api/mentors/recommend`, params);
  check(r5, { "recommend 200 or 400/403": (r) => r.status === 200 || r.status === 400 || r.status === 403 });

  sleep(1);
}
