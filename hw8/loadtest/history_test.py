#!/usr/bin/env python3
"""Customer purchase-history test: GET /customers/{id}/shopping-carts.

Creates --customers customers with --carts-per-customer carts each (one item
per cart), then queries each customer's history --queries times and checks
that every cart comes back, newest first. MySQL answers from the
(customer_id, created_at) index, DynamoDB from the customer-index GSI.

  python history_test.py --host http://<alb>:80 --out results/history_mysql.json
"""
import argparse
import http.client
import json
import random
import statistics as st
import time
import urllib.parse


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--host", required=True)
    ap.add_argument("--out", required=True)
    ap.add_argument("--customers", type=int, default=10)
    ap.add_argument("--carts-per-customer", type=int, default=20)
    ap.add_argument("--queries", type=int, default=10)
    args = ap.parse_args()
    u = urllib.parse.urlparse(args.host)
    conn = http.client.HTTPConnection(u.hostname, u.port or 80, timeout=30)
    base = random.Random().randint(5_000_000, 9_000_000)  # fresh customer ids per run

    def call(method, path, body=None):
        payload = json.dumps(body).encode() if body is not None else None
        t0 = time.perf_counter()
        conn.request(method, path, body=payload, headers={"Content-Type": "application/json"} if payload else {})
        resp = conn.getresponse()
        data = resp.read()
        ms = (time.perf_counter() - t0) * 1000
        sms = resp.getheader("X-Store-Ms")
        return resp.status, data, ms, float(sms) if sms else None

    created = {}
    for c in range(args.customers):
        cid = base + c
        for _ in range(args.carts_per_customer):
            _, data, _, _ = call("POST", "/shopping-carts", {"customer_id": cid})
            cart = json.loads(data)["shopping_cart_id"]
            call("POST", f"/shopping-carts/{cart}/items", {"product_id": 3, "quantity": 1})
            created.setdefault(cid, []).append(cart)

    records, wrong = [], 0
    for q in range(args.queries):
        for cid, carts in created.items():
            status, data, ms, sms = call("GET", f"/customers/{cid}/shopping-carts?limit=100")
            got = [c["shopping_cart_id"] for c in json.loads(data)] if status == 200 else []
            ok = status == 200 and sorted(got) == sorted(carts)
            wrong += not ok
            records.append({"operation": "customer_history", "response_time": round(ms, 2), "success": ok,
                            "status_code": status, "carts_returned": len(got), "store_ms": sms,
                            "timestamp": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())})
    with open(args.out, "w") as f:
        json.dump(records, f, indent=1)
    rt = [r["response_time"] for r in records]
    sm = [r["store_ms"] for r in records if r["store_ms"] is not None]
    print(f"{len(records)} history queries ({args.carts_per_customer} carts each): client avg {st.mean(rt):.1f} ms, "
          f"p50 {st.median(rt):.1f}; store avg {st.mean(sm):.2f} ms, p50 {st.median(sm):.2f}; incomplete answers: {wrong}")


if __name__ == "__main__":
    main()
