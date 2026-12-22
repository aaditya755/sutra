"""Exercise stdio against a disposable Sutra Compose stack. Run from the repo root."""
import contextlib
import json
import os
import subprocess as sp
import sys
import urllib.request
import uuid
import threading
import tempfile
from pathlib import Path

project = "mcp" + uuid.uuid4().hex[:12]
compose = ["docker", "compose", "-p", project]
env = {k: v for k, v in os.environ.items() if not k.startswith("SUTRA_")}
env["SUTRA_PORT"] = "0"
secret = "private-input-" + project


def docker(*args):
    return sp.check_output(compose + list(args), env=env, text=True).strip()


def post(path, **fields):
    request = urllib.request.Request(origin + "/api/v1/namespaces/default/" + path,
        data=json.dumps(fields).encode(), headers={"Content-Type": "application/json",
        "Authorization": "Bearer sutra_local_dev_admin_key"})
    with urllib.request.urlopen(request, timeout=10) as response:
        return json.load(response)


@contextlib.contextmanager
def session(key="", namespace="default", reject=False):
    command = [sys.argv[1]] if len(sys.argv) > 1 else [
        "docker", "run", "--rm", "-i", "--network", "container:" + docker("ps", "-q", "server"),
        "-e", "SUTRA_MCP_URL", "-e", "SUTRA_MCP_NAMESPACE", "-e", "SUTRA_MCP_API_KEY", "sutra-mcp:beta5"]
    config = env.copy()
    if key:
        config.update(SUTRA_MCP_URL=origin if len(sys.argv) > 1 else "http://127.0.0.1:7233",
                      SUTRA_MCP_NAMESPACE=namespace, SUTRA_MCP_API_KEY=key)
    with sp.Popen(command, env=config, text=True, stdin=sp.PIPE, stdout=sp.PIPE, stderr=sp.PIPE) as proc:
        watchdog = threading.Timer(45, proc.kill)
        watchdog.start()
        try:
            if reject:
                stdout, stderr = proc.communicate("", timeout=25)
                assert proc.returncode and not stdout and key not in stderr and "scoped" in stderr
                yield None
                return

            seq = 0

            def rpc(method, **params):
                nonlocal seq
                seq += 1
                msg = dict(jsonrpc="2.0", method=method, params=params)
                notify = method.startswith("notifications/")
                if not notify:
                    msg["id"] = seq
                proc.stdin.write(json.dumps(msg) + "\n")
                proc.stdin.flush()
                if notify:
                    return
                while True:
                    line = proc.stdout.readline()
                    if not line:
                        raise RuntimeError("stdio closed during " + method)
                    assert secret not in line and (not key or key not in line)
                    data = json.loads(line)
                    if "id" in data:
                        assert data["id"] == seq
                        return data

            rpc("initialize", protocolVersion="2025-11-25", capabilities={},
                clientInfo={"name": "sutra-smoke", "version": "1"})["result"]
            rpc("notifications/initialized")
            yield rpc
            proc.stdin.close()
            assert proc.wait(timeout=15) == 0
        finally:
            watchdog.cancel()
            if proc.poll() is None:
                proc.kill()


def tools(rpc):
    entries = rpc("tools/list")["result"]["tools"]
    assert all(t["annotations"]["readOnlyHint"] for t in entries)
    return {t["name"] for t in entries}


def call(rpc, name, **args):
    result = rpc("tools/call", name="sutra_" + name, arguments=args)["result"]
    if result.get("isError"):
        raise RuntimeError(result["content"][0]["text"])
    return result["structuredContent"]


try:
    docker("up", "--no-build", "-d", "--wait")
    origin = "http://" + docker("port", "server", "7233")
    viewer = post("api-keys", name="report", role="viewer")["key"]
    reader = post("api-keys", name="diagnostics", role="reader")["key"]
    for i in range(2):
        post("workflows", workflow_id="case-" + str(i), workflow_type="Order",
             queue="orders", input={"data": secret})
    with session() as rpc:
        assert tools(rpc) == {"sutra_get_guide"}
        for topic in ("workflow", "quickstart", "retries", "troubleshooting"):
            text = call(rpc, "get_guide", topic=topic)["text"]
            assert text
            if topic == "workflow":
                with tempfile.TemporaryDirectory() as tmp:
                    source = Path(tmp) / "example.go"
                    source.write_text(text.split("```go")[1].split("```")[0], encoding="utf8")
                    sp.run(["go", "build", "-o", str(Path(tmp) / "example"), str(source)], check=True)
    with session(viewer) as rpc:
        assert tools(rpc) == {"sutra_get_guide", "sutra_get_counts"}
        assert sum(row["count"] for row in call(rpc, "get_counts")["counts"]) == 2
    with session(reader) as rpc:
        assert tools(rpc) == {"sutra_get_guide", "sutra_get_queues", "sutra_list_workflows",
                              "sutra_inspect_workflow", "sutra_list_pending_activities"}
        page = call(rpc, "list_workflows", queue="orders", limit=1)
        other = call(rpc, "list_workflows", queue="orders", limit=1, cursor=page["next"])
        for _ in range(50):
            assert call(rpc, "inspect_workflow", workflow_id="case-1")["run"]["workflow_id"] == "case-1"
        assert page["runs"][0]["run_id"] != other["runs"][0]["run_id"]
        obj = call(rpc, "inspect_workflow", workflow_id="case-0")
        assert obj["run"]["status"] == "RUNNING"
        assert any(q["workflow_ready"] == 2 for q in call(rpc, "get_queues")["queues"])
        assert not call(rpc, "list_pending_activities", state="RETRY_WAIT")["pending_activities"]
        invalid = rpc("tools/call", name="sutra_get_queues", arguments={"namespace": "other"})
        assert "error" in invalid or invalid["result"].get("isError")
    with session(reader, "other", reject=True):
        pass
    with session("sutra_local_dev_admin_key", reject=True):
        pass
    print("PASS: offline guides, scoped viewer and reader, pagination, redaction and denied access")
finally:
    docker("down", "--volumes")
