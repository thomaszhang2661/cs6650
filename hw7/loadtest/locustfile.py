"""
Load test for HW7 Part II: POST /orders/sync vs POST /orders/async.

Each user places a random order, waits 100-500 ms, and places the next one.
SyncUser hits /orders/sync (200 after payment), AsyncUser hits /orders/async
(202 once the order is queued). Pick one by class name on the command line.

The assignment's tests (--host http://<ALB DNS name>):
  # Phase 1, normal: 5 users, spawn 1/s, 30 s
  locust -f locustfile.py --headless -u 5 -r 1 -t 30s --csv results/sync_normal SyncUser
  # Phase 1, flash sale: 20 users, spawn 10/s, 60 s
  locust -f locustfile.py --headless -u 20 -r 10 -t 60s --csv results/sync_flash SyncUser
  # Phase 3+, same flash sale against the async endpoint
  locust -f locustfile.py --headless -u 20 -r 10 -t 60s --csv results/async_flash AsyncUser

Every request is also appended to REQUEST_LOG (default results/requests.csv) as
  epoch_s,endpoint,status,ms
so accepted orders per second can be counted exactly, not read off a chart.
"""

import csv
import os
import random
import time

from locust import FastHttpUser, between, events, task

REQUEST_LOG = os.getenv("REQUEST_LOG", "results/requests.csv")
os.makedirs(os.path.dirname(REQUEST_LOG) or ".", exist_ok=True)
_new_log = not os.path.exists(REQUEST_LOG)
_log_file = open(REQUEST_LOG, "a", newline="")
_log = csv.writer(_log_file)
if _new_log:
    _log.writerow(["epoch_s", "endpoint", "status", "ms"])


@events.quitting.add_listener
def _close_log(environment, **kwargs):
    _log_file.close()


def random_order():
    return {
        "customer_id": random.randint(1, 100_000),
        "items": [
            {"product_id": f"p{random.randint(1, 5000)}", "quantity": random.randint(1, 3),
             "price": round(random.uniform(1, 200), 2)}
            for _ in range(random.randint(1, 4))
        ],
    }


class OrderUser(FastHttpUser):
    abstract = True
    wait_time = between(0.1, 0.5)
    # A sync order can wait a minute for the single payment slot; let the ALB's
    # 60 s idle timeout (504) decide, not the client.
    network_timeout = 90.0
    endpoint = ""
    expected = 0

    def place_order(self):
        start = time.time()
        with self.client.post(self.endpoint, json=random_order(), name=self.endpoint,
                              catch_response=True) as resp:
            if resp.status_code == self.expected:
                resp.success()
            else:
                resp.failure(f"HTTP {resp.status_code}")  # one failures.csv row per status code
        _log.writerow([f"{start:.3f}", self.endpoint, resp.status_code, round((time.time() - start) * 1000)])
        _log_file.flush()


class SyncUser(OrderUser):
    endpoint, expected = "/orders/sync", 200

    @task
    def order(self):
        self.place_order()


class AsyncUser(OrderUser):
    endpoint, expected = "/orders/async", 202

    @task
    def order(self):
        self.place_order()
