// The targets of docs/backend/06-nfr.md, one after the other: search, checkout and
// reads, each with 100 users at once. A user waits PAUSE seconds on average between
// requests; 0 shows how much the server can take.
import http from "k6/http";
import { check, fail, sleep } from "k6";

const api = "http://api:8080/v1";
const users = 100;
const products = 100000;
const duration = __ENV.DURATION;
const pause = Number(__ENV.PAUSE);
const seconds = parseInt(duration, 10);

const nouns = ["shoes", "bag", "lamp", "chair", "jacket", "mug", "candle", "guitar", "lantern", "apron"];
const adjectives = ["blue", "red", "wooden", "vintage", "leather", "simple"];

const phase = (exec, n) => ({
  executor: "constant-vus",
  exec,
  vus: users,
  duration,
  startTime: `${n * (seconds + 5)}s`,
  gracefulStop: "5s",
});

export const options = {
  setupTimeout: "2m",
  scenarios: { search: phase("search", 0), checkout: phase("checkout", 1), reads: phase("reads", 2) },
  thresholds: {
    "http_req_duration{scenario:search}": ["p(95)<500"],
    "http_req_duration{name:create checkout}": ["p(95)<800"],
    "http_req_duration{scenario:reads}": ["p(95)<300"],
    checks: ["rate>0.999"],

    // No targets. They make k6 report each kind of request.
    ...Object.fromEntries(
      [
        "search word", "search two words", "search cheapest in category", "search common word", "suggest",
        "preview checkout", "newest products", "product", "similar products", "categories", "cart", "orders",
      ].map((name) => [`http_req_duration{name:${name}}`, ["p(95)>=0"]]),
    ),
  },
  summaryTrendStats: ["count", "med", "p(95)", "p(99)", "max"],
};

const pick = (list) => list[Math.floor(Math.random() * list.length)];
const params = (name, token, headers = {}) => ({
  tags: { name },
  headers: token ? { Authorization: `Bearer ${token}`, "Content-Type": "application/json", ...headers } : headers,
});

function done(res, status) {
  if (!check(res, { "expected status": (r) => r.status === status })) {
    console.error(`${res.request.method} ${res.url}: ${res.status} ${res.error || res.body}`);
  }
  sleep(pause * (0.5 + Math.random()));
}

// setup signs every buyer in, a few at a time because passwords are slow on purpose.
export function setup() {
  const buyers = [];
  for (let first = 1; first <= users; first += 5) {
    const numbers = [0, 1, 2, 3, 4].map((i) => first + i);
    const logins = http.batch(
      numbers.map((n) => [
        "POST",
        `${api}/auth/login`,
        JSON.stringify({ email: `buyer${n}@load.test`, password: "load-test-password" }),
        params("login"),
      ]),
    );
    for (const res of logins) {
      if (res.status !== 200) fail(`login: ${res.status} ${res.body}`);
      const token = res.json("data.accessToken");
      const address = http.get(`${api}/me/addresses`, params("addresses", token)).json("data.0.id");
      buyers.push({ token, address });
    }
  }
  return buyers;
}

export function search() {
  const [name, path] = pick([
    ["search word", `/products?q=${pick(nouns)}`],
    ["search two words", `/products?q=${pick(adjectives)}+${pick(nouns)}`],
    ["search cheapest in category", `/products?q=${pick(nouns)}&category=load-${1 + Math.floor(Math.random() * 20)}&sort=price_asc`],
    ["search common word", "/products?q=workshop&sort=price_desc"],
    ["suggest", `/products/suggest?q=${pick(nouns).slice(0, 2)}`],
  ]);
  done(http.get(api + path, params(name)), 200);
}

export function checkout(buyers) {
  const { token, address } = buyers[__VU % users];
  const body = JSON.stringify({ addressId: address });
  done(http.post(`${api}/checkouts/preview`, body, params("preview checkout", token)), 200);
  const res = http.post(`${api}/checkouts`, body, params("create checkout", token, { "Idempotency-Key": crypto.randomUUID() }));
  // A user can have only 3 unpaid checkouts.
  if (res.status === 201) http.post(`${api}/checkouts/${res.json("data.id")}/cancel`, null, params("cancel checkout", token));
  done(res, 201);
}

export function reads(buyers) {
  const { token } = buyers[__VU % users];
  let n = 1 + Math.floor(Math.random() * products);
  if (n % 20 === 0) n -= 1; // those are archived
  const [name, path] = pick([
    ["newest products", "/products"],
    ["product", `/products/load-${n}`],
    ["similar products", `/products/load-${n}/similar`],
    ["categories", "/categories"],
    ["cart", "/cart"],
    ["orders", "/orders"],
  ]);
  done(http.get(api + path, params(name, name === "cart" || name === "orders" ? token : undefined)), 200);
}
