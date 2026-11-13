#!/usr/bin/env python3
"""STEP II Part 3: eventual consistency experiments.

Two views of the same question, "is a write visible to the next read?":

1. In the service (POST /experiments/consistency): write then read with no
   network gap, the worst case for eventual consistency. Three scenarios
   (create -> get, add -> get, N concurrent adds to one cart), each with
   eventually and strongly consistent reads.
2. From the client through the ALB (--client-trials): what a user would see.
   Create a cart and GET it immediately; add an item and GET immediately.
   Consecutive requests can land on different tasks, as in production.

  python consistency.py --host http://<alb>:8081 --name dynamodb --out results/consistency_dynamodb.json
  python consistency.py --host http://<alb>:80   --name mysql    --out results/consistency_mysql.json
"""
import argparse
import http.client
import json
import time
import urllib.parse


def call(conn, method, path, body=None):
    payload = json.dumps(body).encode() if body is not None else None
    conn.request(method, path, body=payload, headers={"Content-Type": "application/json"} if payload else {})
    resp = conn.getresponse()
    return resp.status, resp.read()


def client_trials(host, port, trials):
    conn = http.client.HTTPConnection(host, port, timeout=30)
    stale_create = stale_add = 0
    for i in range(trials):
        status, data = call(conn, "POST", "/shopping-carts", {"customer_id": 800000 + i})
        cid = json.loads(data)["shopping_cart_id"]
        status, _ = call(conn, "GET", f"/shopping-carts/{cid}")
        stale_create += status == 404
        call(conn, "POST", f"/shopping-carts/{cid}/items", {"product_id": 11, "quantity": 2})
        status, data = call(conn, "GET", f"/shopping-carts/{cid}")
        items = json.loads(data).get("items", []) if status == 200 else []
        stale_add += not any(it["product_id"] == 11 and it["quantity"] == 2 for it in items)
    return {"trials": trials, "create_then_get_stale": stale_create, "add_then_get_stale": stale_add}


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--host", required=True)
    ap.add_argument("--name", required=True, help="label, e.g. mysql or dynamodb")
    ap.add_argument("--out", required=True)
    ap.add_argument("--trials", type=int, default=200, help="per scenario, inside the service")
    ap.add_argument("--writers", type=int, default=20, help="concurrent adds to one cart")
    ap.add_argument("--client-trials", type=int, default=100)
    args = ap.parse_args()
    u = urllib.parse.urlparse(args.host)
    host, port = u.hostname, u.port or 80

    result = {"store": args.name, "server_side": {}}
    for consistent in ("false", "true"):
        conn = http.client.HTTPConnection(host, port, timeout=300)
        t0 = time.time()
        status, data = call(conn, "POST", f"/experiments/consistency?trials={args.trials}&writers={args.writers}"
                                          f"&consistent={consistent}")
        if status != 200:
            raise SystemExit(f"experiment failed: {status} {data[:200]!r}")
        result["server_side"][f"consistent_read={consistent}"] = json.loads(data)
        print(f"server-side, consistent_read={consistent} ({time.time() - t0:.0f} s): {data.decode()}")
    result["through_alb"] = client_trials(host, port, args.client_trials)
    print("through the ALB:", result["through_alb"])
    with open(args.out, "w") as f:
        json.dump(result, f, indent=1)


if __name__ == "__main__":
    main()
