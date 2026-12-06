#!/usr/bin/env python3
"""Ultra-lightweight Colab-side failsafe watchdog (<15 MB RAM).

Monitors local ComfyUI /queue endpoint; if idle longer than timeout_minutes,
automatically calls google.colab.runtime.unassign() to stop CU billing even
when the user's controller loses network connectivity.
"""

from __future__ import annotations

import json
import sys
import time
import urllib.request


def is_comfy_busy(port: int) -> bool:
    try:
        with urllib.request.urlopen(f"http://127.0.0.1:{port}/queue", timeout=3) as resp:
            data = json.loads(resp.read().decode("utf-8"))
            running = data.get("queue_running") or []
            pending = data.get("queue_pending") or []
            return len(running) > 0 or len(pending) > 0
    except Exception:
        return False


def unassign_runtime() -> None:
    try:
        from google.colab import runtime  # type: ignore

        print("[blaco-idle-guard] Idle timeout reached; unassigning Colab runtime.", flush=True)
        runtime.unassign()
    except Exception as exc:
        print(f"[blaco-idle-guard] runtime.unassign() failed: {exc}", flush=True)


def main() -> None:
    port = int(sys.argv[1]) if len(sys.argv) > 1 else 8188
    timeout_min = int(sys.argv[2]) if len(sys.argv) > 2 else 15
    timeout_sec = max(timeout_min, 1) * 60
    last_active = time.monotonic()

    # Give ComfyUI initial boot grace period (5 minutes).
    time.sleep(30)

    while True:
        if is_comfy_busy(port):
            last_active = time.monotonic()
        elif time.monotonic() - last_active >= timeout_sec:
            unassign_runtime()
            return
        time.sleep(20)


if __name__ == "__main__":
    main()
