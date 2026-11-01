"""
Experiment 3 load test: GET /files?name=<file> through the ALB and the gateway.

Every user downloads a file, checks the reply, and immediately asks again, so the
user count is the load knob. Each response is classified by status code, which is
the gateway's verdict on where the request died:
  200  delivered, body length checked against the file's size
  503  the gateway was full (MAX_INFLIGHT slots taken for longer than the queue wait)
  504  the backend transfer failed (no reply, or chunks still missing after 5 RETY rounds)
  502  the backend answered ERR; 404 the file is not in the bucket

Besides Locust's own CSVs, every request is appended to REQUEST_LOG as
  epoch_s,file,status,ms,bytes
so the status mix can be binned per minute and lined up with the CloudWatch metrics
(ALB requests per target, backend CPU, task counts, Overloaded log lines).

Run (conda env "locust"):
  ALB=http://<alb dns name>
  # quick check: one user, 1 minute
  locust -f locustfile.py --host $ALB --headless -u 1 -r 1 -t 1m --csv results/smoke
  # main run: step the load and hold each step long enough for target tracking to react
  # (scale-out alarm: 3 one-minute datapoints above target; scale-in: 15 below 90% of it)
  SHAPE=step STEP_USERS=4 STEP_TIME=360 MAX_USERS=24 REQUEST_LOG=results/step_requests.csv \
      locust -f locustfile.py --host $ALB --headless --csv results/step --csv-full-history

Settings come from environment variables:
  FILES        comma-separated name:bytes:weight (default f4m.bin:4194304:1,f512k.bin:524288:1)
  WAIT_MAX     max seconds a user waits between downloads, uniform from 0 (default 0)
  REQUEST_LOG  path of the per-request CSV (default results/requests.csv)

Load shapes (SHAPE=..., otherwise -u/-r/-t):
  SHAPE=step   STEP_USERS more users every STEP_TIME s, up to MAX_USERS (defaults 4, 360, 24)
  SHAPE=spike  BASE_USERS for BASE_TIME s, SPIKE_USERS for SPIKE_TIME s, then BASE_USERS for
               RECOVER_TIME s to watch scale-in (defaults 1, 180, 24, 600, 1200)
"""

import csv
import os
import random
import time

from locust import FastHttpUser, LoadTestShape, between, constant, events, task

WAIT_MAX = float(os.getenv("WAIT_MAX", "0"))
FILES = []
for spec in os.getenv("FILES", "f4m.bin:4194304:1,f512k.bin:524288:1").split(","):
    name, size, weight = spec.strip().split(":")
    FILES.append((name, int(size), int(weight)))
NAMES, WEIGHTS = [(n, s) for n, s, _ in FILES], [w for _, _, w in FILES]

REQUEST_LOG = os.getenv("REQUEST_LOG", "results/requests.csv")
os.makedirs(os.path.dirname(REQUEST_LOG) or ".", exist_ok=True)
_new_log = not os.path.exists(REQUEST_LOG)
_log_file = open(REQUEST_LOG, "a", newline="")
_log = csv.writer(_log_file)
if _new_log:
    _log.writerow(["epoch_s", "file", "status", "ms", "bytes"])


@events.quitting.add_listener
def _close_log(environment, **kwargs):
    _log_file.close()


class DownloadUser(FastHttpUser):
    wait_time = between(0, WAIT_MAX) if WAIT_MAX > 0 else constant(0)
    # a failed download takes 12-20 s in the backend, plus up to 5 s in the gateway queue
    network_timeout = 90.0
    connection_timeout = 10.0

    @task
    def download(self):
        name, size = random.choices(NAMES, weights=WEIGHTS)[0]
        start = time.time()
        with self.client.get("/files", params={"name": name}, name=f"/files [{name}]",
                             catch_response=True) as resp:
            code, length = resp.status_code, len(resp.content or b"")
            if code == 200 and length != size:
                resp.failure(f"200 with {length} bytes, expected {size}")
            elif code != 200:
                resp.failure(f"HTTP {code}")  # failures.csv then has one row per status code
            else:
                resp.success()
        _log.writerow([f"{start:.3f}", name, code, round((time.time() - start) * 1000), length])
        _log_file.flush()


def env_int(name, default):
    return int(os.getenv(name, str(default)))


SHAPE = os.getenv("SHAPE", "")

# Locust uses a LoadTestShape automatically if the file defines one, so each
# shape is only defined when selected.
if SHAPE == "step":

    class StepShape(LoadTestShape):
        """Add STEP_USERS users every STEP_TIME seconds until MAX_USERS."""

        step_users = env_int("STEP_USERS", 4)
        step_time = env_int("STEP_TIME", 360)
        max_users = env_int("MAX_USERS", 24)

        def tick(self):
            users = (int(self.get_run_time() // self.step_time) + 1) * self.step_users
            if users > self.max_users:
                return None  # stop the test
            return users, self.step_users

elif SHAPE == "spike":

    class SpikeShape(LoadTestShape):
        """BASE_USERS, then a sudden jump to SPIKE_USERS, then back to BASE_USERS."""

        base_users = env_int("BASE_USERS", 1)
        base_time = env_int("BASE_TIME", 180)
        spike_users = env_int("SPIKE_USERS", 24)
        spike_time = env_int("SPIKE_TIME", 600)
        recover_time = env_int("RECOVER_TIME", 1200)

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
    raise ValueError(f"unknown SHAPE {SHAPE!r}; use step or spike")
