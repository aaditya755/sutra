"""Run an isolated order recovery exercise with Python 3 and Docker Compose."""
import json
import os
from pathlib import Path
import subprocess
import time
import uuid

ROOT = Path(__file__).resolve().parents[2]


def main():
    project = "orders" + uuid.uuid4().hex[:12]
    args = ["docker", "compose", "-p", project, "-f", "compose.release.yaml",
            "-f", "examples/orders/restart.yaml"]
    url = "http://127.0.0.1:8088/orders/demo"

    def compose(*cmd, capture=False):
        return subprocess.run(
            args + list(cmd), cwd=ROOT, env=dict(os.environ, SUTRA_PORT="0"),
            check=True, text=True, stdout=subprocess.PIPE if capture else None,
            timeout=600 if cmd[0] == "up" else 60,
        ).stdout

    def request(post=False, suffix=""):
        result = compose("exec", "-T", "server", "wget", "-qO-", "-T", "5",
                         *(["--post-data="] if post else []), url + suffix, capture=True)
        return json.loads(result) if result.strip() else {}

    def wait_for(field, target):
        until = time.monotonic() + 45
        while True:
            order = request()
            if order["run_id"] != run:
                raise RuntimeError("Unexpected replacement run")
            if order[field] == target:
                return order
            if order["blocked"] or time.monotonic() > until:
                raise RuntimeError(f"Expected {field}={target}, got {order}")
            time.sleep(0.5)

    try:
        compose("up", "--build", "-d", "--wait", "--wait-timeout", "120")
        first = request(True)
        run = first["RunID"]
        duplicate = request(True)
        if not run or not first["Started"] or duplicate["Started"] or duplicate["RunID"] != run:
            raise RuntimeError("Duplicate submission did not return the original run")
        print(f"1. Submitted twice. One run {run}", flush=True)
        wait_for("state", "awaiting approval")
        compose("kill", "-s", "SIGKILL", "orders-worker")
        if compose("ps", "--status", "running", "-q", "orders-worker", capture=True).strip():
            raise RuntimeError("Worker is still running")
        print("2. Stopped the worker while the order was waiting.", flush=True)
        request(True, "/approve")
        pending = request()
        if pending["status"] != "RUNNING" or pending["run_id"] != run:
            raise RuntimeError("Expected the original order to remain open")
        print("3. Sutra accepted approval with the worker offline.", flush=True)
        compose("start", "orders-worker")
        final = wait_for("status", "COMPLETED")
        if final["result"] != "TRK-demo":
            raise RuntimeError("Unexpected shipping result")
        print(f"4. Same run {run} completed. Simulated shipment TRK-demo.", flush=True)
    finally:
        compose("down", "--volumes", "--rmi", "local")


if __name__ == "__main__":
    main()
