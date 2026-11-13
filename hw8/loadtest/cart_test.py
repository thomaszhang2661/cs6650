#!/usr/bin/env python3
"""HW8 shopping-cart test: the same operations against any store.

Required test (defaults): 50 create, 50 add items, 50 get cart, one at a time.

  python cart_test.py --host http://<alb>:80   --out results/mysql_test_results.json
  python cart_test.py --host http://<alb>:8081 --out results/dynamodb_test_results.json

Each record has the required fields (operation, response_time in ms measured by
the client, success, status_code, timestamp) plus store_ms: the time the server
spent inside the database call (X-Store-Ms header), which separates database
time from network time.

Larger runs reuse the same phases, e.g. 100 concurrent shopping sessions with
10 adds each (for the connection pool analysis):

  python cart_test.py --host ... --carts 100 --adds-per-cart 10 --concurrency 100 --out results/mysql_sessions100.json

Only the standard library is used, with one keep-alive connection per worker
thread, so each request costs one round trip.
"""
import argparse
import concurrent.futures as cf
import datetime as dt
import http.client
import json
import random
import statistics
import threading
import time
import urllib.parse

EXPECTED = {"create_cart": 201, "add_items": 204, "get_cart": 200}


class Client:
    """One keep-alive HTTP connection per thread."""

    def __init__(self, base):
        u = urllib.parse.urlparse(base)
        self.host, self.port = u.hostname, u.port or 80
        self.local = threading.local()

    def conn(self):
        c = getattr(self.local, "conn", None)
        if c is None:
            c = self.local.conn = http.client.HTTPConnection(self.host, self.port, timeout=30)
        return c

    def call(self, method, path, body=None):
        payload = json.dumps(body).encode() if body is not None else None
        headers = {"Content-Type": "application/json"} if payload else {}
        for attempt in range(2):  # reconnect once if the server closed an idle connection
            try:
                start = time.perf_counter()
                c = self.conn()
                c.request(method, path, body=payload, headers=headers)
                resp = c.getresponse()
                data = resp.read()
                elapsed = (time.perf_counter() - start) * 1000
                return resp.status, data, elapsed, resp.getheader("X-Store-Ms")
            except (http.client.HTTPException, ConnectionError, OSError):
                self.local.conn = None
                if attempt:
                    raise


def record(op, status, ms, store_ms):
    return {"operation": op, "response_time": round(ms, 2), "success": status == EXPECTED[op],
            "status_code": status, "timestamp": dt.datetime.now(dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%S.%fZ"),
            "store_ms": float(store_ms) if store_ms else None}


def run(args):
    client = Client(args.host)
    rng = random.Random(args.seed)
    results, lock = [], threading.Lock()

    def keep(rec):
        with lock:
            results.append(rec)

    def create(_):
        status, data, ms, sms = client.call("POST", "/shopping-carts", {"customer_id": rng.randint(1, 10_000)})
        keep(record("create_cart", status, ms, sms))
        return json.loads(data)["shopping_cart_id"] if status == 201 else None

    added = {}  # cart id -> {product: quantity} the client added, to verify the gets

    def add(cart_id):
        product, qty = rng.randint(1, 100_000), rng.randint(1, 5)
        status, _, ms, sms = client.call("POST", f"/shopping-carts/{cart_id}/items", {"product_id": product, "quantity": qty})
        keep(record("add_items", status, ms, sms))
        if status == 204:
            with lock:
                lines = added.setdefault(cart_id, {})
                lines[product] = lines.get(product, 0) + qty

    mismatches = []

    def get(cart_id):
        status, data, ms, sms = client.call("GET", f"/shopping-carts/{cart_id}")
        keep(record("get_cart", status, ms, sms))
        if status == 200:
            got = {i["product_id"]: i["quantity"] for i in json.loads(data)["items"]}
            if got != added.get(cart_id, {}):
                mismatches.append(cart_id)

    started = time.perf_counter()
    with cf.ThreadPoolExecutor(args.concurrency) as pool:
        ids = [i for i in pool.map(create, range(args.carts)) if i is not None]
        list(pool.map(add, [c for c in ids for _ in range(args.adds_per_cart)]))
        list(pool.map(get, [c for c in ids for _ in range(args.gets_per_cart)]))
    total_s = time.perf_counter() - started

    with open(args.out, "w") as f:
        json.dump(results, f, indent=1)
    summarize(results, total_s, mismatches, args.out)


def pct(values, p):
    values = sorted(values)
    k = (len(values) - 1) * p / 100
    lo, hi = int(k), min(int(k) + 1, len(values) - 1)
    return values[lo] + (values[hi] - values[lo]) * (k - lo)


def summarize(results, total_s, mismatches, out):
    print(f"{len(results)} operations in {total_s:.1f} s -> {out}")
    print(f"{'operation':<12} {'n':>4} {'ok':>4} {'avg':>7} {'p50':>7} {'p95':>7} {'p99':>7} {'store avg':>9}")
    for op in ["create_cart", "add_items", "get_cart", None]:
        rs = [r for r in results if op is None or r["operation"] == op]
        ms = [r["response_time"] for r in rs]
        sm = [r["store_ms"] for r in rs if r["store_ms"] is not None]
        print(f"{op or 'all':<12} {len(rs):>4} {sum(r['success'] for r in rs):>4} {statistics.mean(ms):>7.1f} "
              f"{pct(ms, 50):>7.1f} {pct(ms, 95):>7.1f} {pct(ms, 99):>7.1f} {statistics.mean(sm) if sm else 0:>9.2f}")
    print(f"gets that did not show the items just added: {len(mismatches)}")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--host", required=True, help="e.g. http://my-alb.us-west-2.elb.amazonaws.com:8081")
    ap.add_argument("--out", required=True)
    ap.add_argument("--carts", type=int, default=50)
    ap.add_argument("--adds-per-cart", type=int, default=1)
    ap.add_argument("--gets-per-cart", type=int, default=1)
    ap.add_argument("--concurrency", type=int, default=1)
    ap.add_argument("--seed", type=int, default=6650)
    run(ap.parse_args())


if __name__ == "__main__":
    main()
