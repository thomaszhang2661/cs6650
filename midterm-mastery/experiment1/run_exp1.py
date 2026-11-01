#!/usr/bin/env python3
"""Experiment 1: how chunk count amplifies packet loss.

Runs the FTP_6650 backend locally (-dir mode, no AWS) and downloads files of several
sizes with the stock UDP client, once per (workers, send-loss) configuration.

For every download it records:
  - success, wall time, failure type (ErrNoData / ErrIncomplete / other)
  - the missing-chunk count before each RETY round (parsed from the client's
    "Missing chunks [...]" stderr line) and the count left at the end
  - from the backend log: simulated drops, "Overloaded" queue drops, OPEN/RETY handled
  - kernel UDP drops ("dropped due to full socket buffers", macOS netstat)

Usage:
  python3 run_exp1.py --bin ~/vscode/file-transfer-playservice/bin \
      --sizes 4K,64K,512K,4M --losses 0,1,5,10 --workers 8 --reps 10 --out results/grid.csv
"""
import argparse
import csv
import os
import re
import subprocess
import sys
import time
import urllib.request

HERE = os.path.dirname(os.path.abspath(__file__))
UNITS = {"K": 1024, "M": 1024 * 1024}
CHUNK = 64


def parse_size(text):
    text = text.strip().upper()
    return int(text[:-1]) * UNITS[text[-1]] if text[-1] in UNITS else int(text)


def kernel_drops():
    out = subprocess.run(["netstat", "-s", "-p", "udp"], capture_output=True, text=True).stdout
    match = re.search(r"(\d+) dropped due to full socket buffers", out)
    return int(match.group(1)) if match else -1


def wait_healthy(port, timeout=10):
    deadline = time.time() + timeout
    while time.time() < deadline:
        try:
            with urllib.request.urlopen(f"http://127.0.0.1:{port}/health", timeout=1) as r:
                if r.status == 200:
                    return
        except OSError:
            time.sleep(0.1)
    raise RuntimeError("backend did not become healthy")


def list_len(text):
    return len(text.split()) if text.strip() else 0


def parse_client(stderr):
    """Missing count before each RETY round, the count left at the end, and the failure type."""
    rounds = [list_len(m) for m in re.findall(r"Missing chunks \[([^\]]*)\], retrying", stderr)]
    if "gave up with chunks still missing" in stderr:
        m = re.search(r"gave up with chunks still missing: \[([^\]]*)\]", stderr)
        return rounds, list_len(m.group(1)) if m else -1, "ErrIncomplete"
    if "no file data received" in stderr:
        return rounds, -1, "ErrNoData"
    return rounds, 0, ""


def count_server(log_path, offset):
    with open(log_path, "rb") as f:
        f.seek(offset)
        text = f.read().decode(errors="replace")
    return {
        "sim_send_drops": text.count("Simulated loss: dropped outgoing"),
        "overload_drops": text.count("Overloaded: dropped incoming"),
        "opens_handled": text.count("Processing OPEN"),
        "retys_handled": text.count("Processing RETY"),
    }


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--bin", required=True, help="folder with the built backend and client")
    ap.add_argument("--sizes", default="4K,64K,512K,4M")
    ap.add_argument("--losses", default="0,1,5,10")
    ap.add_argument("--workers", default="8")
    ap.add_argument("--reps", type=int, default=10)
    ap.add_argument("--port", type=int, default=9080)
    ap.add_argument("--work", default=os.path.join(HERE, "work"))
    ap.add_argument("--out", default=os.path.join(HERE, "results", "grid.csv"))
    args = ap.parse_args()

    backend, client = os.path.join(args.bin, "backend"), os.path.join(args.bin, "client")
    files_dir, dl_dir, log_dir = (os.path.join(args.work, d) for d in ("files", "dl", "logs"))
    for d in (files_dir, dl_dir, log_dir, os.path.dirname(args.out)):
        os.makedirs(d, exist_ok=True)

    sizes = [s.strip() for s in args.sizes.split(",")]
    for label in sizes:
        path = os.path.join(files_dir, f"f{label.lower()}.bin")
        if not os.path.exists(path) or os.path.getsize(path) != parse_size(label):
            with open(path, "wb") as f:
                f.write(os.urandom(parse_size(label)))

    fields = ["workers", "send_loss", "size", "chunks", "rep", "ok", "seconds", "error",
              "missing_per_round", "missing_final", "kernel_drops", "sim_send_drops",
              "overload_drops", "opens_handled", "retys_handled"]
    new_file = not os.path.exists(args.out)
    out = open(args.out, "a", newline="")
    writer = csv.DictWriter(out, fieldnames=fields)
    if new_file:
        writer.writeheader()

    for workers in [int(w) for w in args.workers.split(",")]:
        for loss in [int(p) for p in args.losses.split(",")]:
            log_path = os.path.join(log_dir, f"backend-w{workers}-loss{loss}.err")
            log = open(log_path, "ab")
            server = subprocess.Popen(
                [backend, "udp", f"-dir={files_dir}", f"-port={args.port}",
                 f"-health-port={args.port + 1}", f"-send-loss={loss}",
                 f"-workers={workers}", "-drain=0"],
                stdout=subprocess.DEVNULL, stderr=log)
            try:
                wait_healthy(args.port + 1)
                for label in sizes:
                    name = f"f{label.lower()}.bin"
                    for rep in range(1, args.reps + 1):
                        target = os.path.join(dl_dir, name)
                        if os.path.exists(target):
                            os.remove(target)
                        log.flush()
                        offset = os.path.getsize(log_path)
                        k_before = kernel_drops()
                        start = time.time()
                        proc = subprocess.run(
                            [client, "udp", "-host=127.0.0.1", f"-port={args.port}", name],
                            cwd=dl_dir, capture_output=True, text=True, timeout=300)
                        seconds = time.time() - start
                        time.sleep(0.2)  # let the backend finish logging this request
                        k_after = kernel_drops()
                        rounds, final, error = parse_client(proc.stderr)
                        ok = proc.returncode == 0 and os.path.exists(target) and \
                            open(target, "rb").read() == open(os.path.join(files_dir, name), "rb").read()
                        if proc.returncode != 0 and not error:
                            error = "other: " + proc.stderr.strip().splitlines()[-1][:80]
                        row = {"workers": workers, "send_loss": loss, "size": label,
                               "chunks": -(-parse_size(label) // CHUNK), "rep": rep,
                               "ok": int(ok), "seconds": round(seconds, 3), "error": error,
                               "missing_per_round": " ".join(map(str, rounds)),
                               "missing_final": final, "kernel_drops": k_after - k_before}
                        row.update(count_server(log_path, offset))
                        writer.writerow(row)
                        out.flush()
                        print(f"w={workers} loss={loss}% {label} rep={rep}: ok={int(ok)} "
                              f"{seconds:.1f}s rounds={row['missing_per_round'] or '-'} "
                              f"final={final} overload={row['overload_drops']} {error}",
                              flush=True)
            finally:
                server.terminate()
                server.wait(timeout=10)
                log.close()
    out.close()


if __name__ == "__main__":
    sys.exit(main())
