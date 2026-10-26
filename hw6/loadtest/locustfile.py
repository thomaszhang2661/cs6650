"""
Load test for GET /products/search.

Every user searches for common terms (category names, brands, "product") with a
minimal wait between requests, using FastHttpUser so the load generator stays
cheap per request and is not the bottleneck.

The assignment's tests use plain user counts, no shape:
  # Test 1, baseline: 5 users for 2 minutes
  locust -f locustfile.py --host http://<IP>:8080 --headless -u 5 -r 5 -t 2m \
      --csv results/p2_baseline SearchUser
  # Test 2, breaking point: 20 users for 3 minutes
  locust -f locustfile.py --host http://<IP>:8080 --headless -u 20 -r 20 -t 3m \
      --csv results/p2_breaking SearchUser
Part III runs the same command with --host http://<ALB DNS name>.

Settings come from environment variables:
  WAIT_MAX      max seconds a user waits between requests, uniform from 0
                (default 0: no wait, each user sends its next search as soon as
                the last one returns, so the user count is the only load knob)
  COMMON_WEIGHT relative weight of searches for common terms (default 1)
  MISS_WEIGHT   relative weight of searches that match nothing (default 0). The
                search still checks 100 products, so these should cost the same
                CPU as common terms: evidence the cost is fixed by design.
  LONG_WEIGHT   relative weight of searches with a 200-character query (default 0)

Load shapes for the exploration (SHAPE=..., otherwise -u/-r/-t or the web UI):
  SHAPE=step   STEP_USERS more users every STEP_TIME s, up to MAX_USERS
               (defaults 5, 60, 40): find the exact knee, e.g. 5/10/15/20...
  SHAPE=ramp   grow linearly from 1 to MAX_USERS over RAMP_TIME s, then hold
               for HOLD_TIME s (defaults 40, 600, 300)
  SHAPE=spike  BASE_USERS for BASE_TIME s, jump to SPIKE_USERS for SPIKE_TIME s,
               then back to BASE_USERS for RECOVER_TIME s to watch scale-in
               (defaults 2, 120, 40, 600, 900)
"""

import os
import random

from locust import FastHttpUser, LoadTestShape, between, constant, task

WAIT_MAX = float(os.getenv("WAIT_MAX", "0"))
COMMON_WEIGHT = int(os.getenv("COMMON_WEIGHT", "1"))
MISS_WEIGHT = int(os.getenv("MISS_WEIGHT", "0"))
LONG_WEIGHT = int(os.getenv("LONG_WEIGHT", "0"))

# Category names, brands, and a word every product name contains, in mixed case
# to exercise the case-insensitive match.
COMMON_TERMS = [
    "Electronics", "electro", "Books", "home", "Garden", "toys", "Sports",
    "clothing", "Beauty", "automotive", "grocery",
    "Alpha", "beta", "Gamma", "delta", "Omega", "product",
]


def search(user, query, name):
    """Search and check the response follows the API contract."""
    with user.client.get(
        "/products/search",
        params={"q": query},
        name=name,  # group queries into one stats row per kind
        catch_response=True,
    ) as resp:
        if resp.status_code != 200:
            resp.failure(f"expected 200, got {resp.status_code}")
            return
        try:
            body = resp.json()
            products, total = body["products"], body["total_count"]
        except (ValueError, KeyError, TypeError) as e:
            resp.failure(f"malformed body: {e}")
            return
        if len(products) > 20 or total < len(products):
            resp.failure(f"{len(products)} products with total_count {total}")
        else:
            resp.success()


def search_common(user):
    search(user, random.choice(COMMON_TERMS), "search [common term]")


def search_miss(user):
    search(user, f"nomatch-{random.randint(0, 10**9)}", "search [no match]")


def search_long(user):
    search(user, "".join(random.choices("abcdefghijklmnopqrstuvwxyz", k=200)), "search [200-char query]")


# Task weights decide the query mix. Zero-weight tasks are left out.
TASKS = {
    t: w
    for t, w in ((search_common, COMMON_WEIGHT), (search_miss, MISS_WEIGHT), (search_long, LONG_WEIGHT))
    if w > 0
}


class SearchUser(FastHttpUser):
    tasks = TASKS
    wait_time = between(0, WAIT_MAX) if WAIT_MAX > 0 else constant(0)


def env_int(name, default):
    return int(os.getenv(name, str(default)))


SHAPE = os.getenv("SHAPE", "")

# Locust uses a LoadTestShape automatically if the file defines one, so each
# shape is only defined when selected.
if SHAPE == "step":

    class StepShape(LoadTestShape):
        """Add STEP_USERS users every STEP_TIME seconds until MAX_USERS."""

        step_users = env_int("STEP_USERS", 5)
        step_time = env_int("STEP_TIME", 60)
        max_users = env_int("MAX_USERS", 40)

        def tick(self):
            users = (int(self.get_run_time() // self.step_time) + 1) * self.step_users
            if users > self.max_users:
                return None  # stop the test
            return users, self.step_users

elif SHAPE == "ramp":

    class RampShape(LoadTestShape):
        """Grow linearly to MAX_USERS over RAMP_TIME seconds, then hold."""

        max_users = env_int("MAX_USERS", 40)
        ramp_time = env_int("RAMP_TIME", 600)
        hold_time = env_int("HOLD_TIME", 300)

        def tick(self):
            t = self.get_run_time()
            if t > self.ramp_time + self.hold_time:
                return None
            users = max(1, round(self.max_users * min(1.0, t / self.ramp_time)))
            return users, 1

elif SHAPE == "spike":

    class SpikeShape(LoadTestShape):
        """BASE_USERS, then a sudden jump to SPIKE_USERS, then back to BASE_USERS."""

        base_users = env_int("BASE_USERS", 2)
        base_time = env_int("BASE_TIME", 120)
        spike_users = env_int("SPIKE_USERS", 40)
        spike_time = env_int("SPIKE_TIME", 600)
        recover_time = env_int("RECOVER_TIME", 900)

        def tick(self):
            t = self.get_run_time()
            if t < self.base_time:
                return self.base_users, self.base_users
            if t < self.base_time + self.spike_time:
                return self.spike_users, self.spike_users  # all at once
            if t < self.base_time + self.spike_time + self.recover_time:
                return self.base_users, self.spike_users
            return None

elif SHAPE:
    raise ValueError(f"unknown SHAPE {SHAPE!r}; use step, ramp, or spike")
