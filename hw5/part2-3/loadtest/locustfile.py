"""
Load test for the Product API.

Two user classes run the same tasks, so they can be compared directly:
  HttpProductUser  - built on HttpUser (python-requests)
  FastProductUser  - built on FastHttpUser (geventhttpclient)

Pick one by naming it on the command line, e.g.
  locust -f locustfile.py --host http://<IP>:8080 FastProductUser

Settings come from environment variables:
  PRODUCT_COUNT  product IDs to pick from (default 100, matching SEED_PRODUCTS)
  READ_WEIGHT    relative weight of GET requests (default 9)
  WRITE_WEIGHT   relative weight of POST requests (default 1)
  ERROR_WEIGHT   relative weight of GETs for IDs that don't exist, which
                 return 404 (default 0, i.e. off; used for the Part V dashboard)
  WAIT_MAX       max seconds a user waits between requests (default 0 = no wait)
  STEP_LOAD=1    enable the step-load shape below (otherwise use the UI or -u/-r)
  STEP_USERS     users added per step (default 50)
  STEP_TIME      seconds per step (default 60)
  MAX_USERS      stop after reaching this many users (default 500)
"""

import os
import random

from locust import FastHttpUser, HttpUser, LoadTestShape, between, constant

PRODUCT_COUNT = int(os.getenv("PRODUCT_COUNT", "100"))
READ_WEIGHT = int(os.getenv("READ_WEIGHT", "9"))
WRITE_WEIGHT = int(os.getenv("WRITE_WEIGHT", "1"))
ERROR_WEIGHT = int(os.getenv("ERROR_WEIGHT", "0"))
WAIT_MAX = float(os.getenv("WAIT_MAX", "0"))


def get_product(user):
    """GET a random seeded product; expect 200."""
    pid = random.randint(1, PRODUCT_COUNT)
    with user.client.get(
        f"/products/{pid}",
        name="GET /products/[id]",  # group all IDs into one stats row
        catch_response=True,
    ) as resp:
        if resp.status_code == 200:
            resp.success()
        else:
            resp.failure(f"expected 200, got {resp.status_code}")


def post_details(user):
    """POST valid details for a random seeded product; expect 204."""
    pid = random.randint(1, PRODUCT_COUNT)
    body = {
        "product_id": pid,
        "sku": f"SKU-{random.randint(0, 999999):06d}",
        "manufacturer": "Load Test Inc.",
        "category_id": random.randint(1, 50),
        "weight": random.randint(0, 5000),
        "some_other_id": random.randint(1, 1000),
    }
    with user.client.post(
        f"/products/{pid}/details",
        json=body,
        name="POST /products/[id]/details",
        catch_response=True,
    ) as resp:
        if resp.status_code == 204:
            resp.success()
        else:
            resp.failure(f"expected 204, got {resp.status_code}")


def get_missing_product(user):
    """GET an ID outside the seeded range; the API should answer 404.

    The 404 is the expected answer, so Locust counts it as a success; the
    server still records it as a non-2xx response in its error metrics.
    """
    pid = random.randint(PRODUCT_COUNT + 1, PRODUCT_COUNT + 1000)
    with user.client.get(
        f"/products/{pid}",
        name="GET /products/[missing-id]",
        catch_response=True,
    ) as resp:
        if resp.status_code == 404:
            resp.success()
        else:
            resp.failure(f"expected 404, got {resp.status_code}")


# Task weights decide the request mix. Zero-weight tasks are left out.
TASKS = {
    task: weight
    for task, weight in (
        (get_product, READ_WEIGHT),
        (post_details, WRITE_WEIGHT),
        (get_missing_product, ERROR_WEIGHT),
    )
    if weight > 0
}
WAIT = between(0, WAIT_MAX) if WAIT_MAX > 0 else constant(0)


class HttpProductUser(HttpUser):
    tasks = TASKS
    wait_time = WAIT


class FastProductUser(FastHttpUser):
    tasks = TASKS
    wait_time = WAIT


if os.getenv("STEP_LOAD") == "1":

    class StepLoadShape(LoadTestShape):
        """Add STEP_USERS users every STEP_TIME seconds until MAX_USERS.

        Holding each level for a fixed time makes it easy to read, from the
        charts, at which user count throughput stops growing and latency climbs.
        """

        step_users = int(os.getenv("STEP_USERS", "50"))
        step_time = int(os.getenv("STEP_TIME", "60"))
        max_users = int(os.getenv("MAX_USERS", "500"))

        def tick(self):
            step = int(self.get_run_time() // self.step_time) + 1
            users = step * self.step_users
            if users > self.max_users:
                return None  # stop the test
            return users, self.step_users
