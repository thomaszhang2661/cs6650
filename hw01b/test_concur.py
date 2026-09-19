import requests
import time
import threading
import matplotlib.pyplot as plt
import numpy as np
from concurrent.futures import ThreadPoolExecutor, as_completed

# ---- Config ----
EC2_URL = "http://ec2-44-243-203-171.us-west-2.compute.amazonaws.com:8080/albums"
DURATION_SECONDS = 60
CONCURRENCY = 100  # number of concurrent "users" / threads

# Thread-safe list to collect results
response_times = []
lock = threading.Lock()

stop_flag = {"stop": False}


def worker():
    """One simulated user: keeps firing requests back-to-back until time is up."""
    while not stop_flag["stop"]:
        try:
            start = time.time()
            response = requests.get(EC2_URL, timeout=10)
            elapsed_ms = (time.time() - start) * 1000

            with lock:
                response_times.append(elapsed_ms)

            if response.status_code != 200:
                print(f"Non-200 status: {response.status_code}")

        except requests.exceptions.RequestException as e:
            print(f"Request failed: {e}")


def main():
    print(f"Starting concurrent load test: {CONCURRENCY} workers for {DURATION_SECONDS}s...")

    with ThreadPoolExecutor(max_workers=CONCURRENCY) as executor:
        futures = [executor.submit(worker) for _ in range(CONCURRENCY)]

        time.sleep(DURATION_SECONDS)
        stop_flag["stop"] = True

        # Wait for all workers to notice the stop flag and exit cleanly
        for f in as_completed(futures):
            pass

    print(f"\nTotal requests completed: {len(response_times)}")

    if not response_times:
        print("No successful requests recorded.")
        return

    # ---- Plot ----
    plt.figure(figsize=(12, 8))

    plt.subplot(2, 1, 1)
    plt.hist(response_times, bins=50, alpha=0.7, color='orange')
    plt.xlabel('Response Time (ms)')
    plt.ylabel('Frequency')
    plt.title(f'Distribution of Response Times ({CONCURRENCY} concurrent users)')

    plt.subplot(2, 1, 2)
    plt.scatter(range(len(response_times)), response_times, alpha=0.4, s=10)
    plt.xlabel('Request Number (completion order)')
    plt.ylabel('Response Time (ms)')
    plt.title('Response Times Over Time (concurrent)')

    plt.tight_layout()
    plt.savefig("concurrent_load_test_results.png")
    plt.show()

    # ---- Stats ----
    print(f"\nStatistics ({CONCURRENCY} concurrent users):")
    print(f"Total requests: {len(response_times)}")
    print(f"Average response time: {np.mean(response_times):.2f}ms")
    print(f"Median response time: {np.median(response_times):.2f}ms")
    print(f"95th percentile: {np.percentile(response_times, 95):.2f}ms")
    print(f"99th percentile: {np.percentile(response_times, 99):.2f}ms")
    print(f"Max response time: {max(response_times):.2f}ms")


if __name__ == "__main__":
    main()