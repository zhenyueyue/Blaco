#!/usr/bin/env python3
"""Blaco Colab Bootstrap — minimal-memory headless launcher for ComfyUI on Google Colab.

Responsibilities:
1. Mount Google Drive headlessly (reuses existing mount, or mounts via rclone with OAuth token,
   or falls back to lightweight Drive API output watcher if FUSE is unavailable).
2. Clone ComfyUI into ephemeral local SSD (/content/ComfyUI) for fast Python imports.
3. Write extra_model_paths.yaml pointing directly to Google Drive models (zero model duplication).
4. Install ComfyUI dependencies via uv (with Drive wheel cache) to minimize cold-start RAM & time.
5. Auto-select memory-safe ComfyUI flags based on detected NVIDIA GPU VRAM.
6. Launch failsafe idle_guard.py daemon, optional cloudflared tunnel, and ComfyUI (:8188).
"""

from __future__ import annotations

import json
import os
import re
import shutil
import subprocess
import sys
import threading
import time
import urllib.parse
import urllib.request
from pathlib import Path

DRIVE_ROOT_NAME = os.environ.get("BLACO_DRIVE_ROOT_NAME", "Blaco").strip("/") or "Blaco"
DRIVE_MOUNT = Path("/content/drive/MyDrive")
DRIVE_ROOT = Path(os.environ.get("BLACO_DRIVE_ROOT", str(DRIVE_MOUNT / DRIVE_ROOT_NAME)))
COMFY_DIR = Path(os.environ.get("BLACO_COMFY_DIR", "/content/ComfyUI"))
COMFY_PORT = int(os.environ.get("BLACO_COMFY_PORT", "8188"))
IDLE_TIMEOUT_MIN = int(os.environ.get("BLACO_IDLE_TIMEOUT_MIN", "15"))
TUNNEL_MODE = os.environ.get("BLACO_TUNNEL_MODE", "jupyter_proxy").strip().lower()
DRIVE_ACCESS_TOKEN = os.environ.get("BLACO_DRIVE_ACCESS_TOKEN", "").strip()

DRIVE_SUBDIRS = [
    "models/checkpoints",
    "models/loras",
    "models/vae",
    "models/controlnet",
    "models/clip",
    "models/unet",
    "models/embeddings",
    "models/upscale_models",
    "workflows",
    "input",
    "output",
    "env",
    "env/uv-cache",
]


def log(msg: str) -> None:
    print(f"[blaco-bootstrap] {msg}", flush=True)


def run(cmd: list[str], cwd: Path | None = None, check: bool = True) -> int:
    log(f"$ {' '.join(cmd)}")
    proc = subprocess.run(cmd, cwd=str(cwd) if cwd else None)
    if check and proc.returncode != 0:
        raise RuntimeError(f"Command failed ({proc.returncode}): {' '.join(cmd)}")
    return proc.returncode


def try_rclone_mount(access_token: str) -> bool:
    """Headlessly mount Google Drive via rclone using the forwarded short-lived OAuth token."""
    if shutil.which("rclone") is None:
        log("Installing rclone for headless Google Drive mount...")
        rc = subprocess.run(
            ["bash", "-lc", "curl -fsSL https://rclone.org/install.sh | bash >/dev/null 2>&1"],
            check=False,
        ).returncode
        if rc != 0 or shutil.which("rclone") is None:
            log("rclone installation unavailable; will use fallback storage sync.")
            return False

    DRIVE_MOUNT.mkdir(parents=True, exist_ok=True)
    token_obj = json.dumps({"access_token": access_token, "token_type": "Bearer"})
    rclone_conf = Path("/tmp/blaco_rclone.conf")
    rclone_conf.write_text(
        f"[gdrive]\ntype = drive\nscope = drive.file\ntoken = {token_obj}\n",
        encoding="utf-8",
    )
    os.chmod(rclone_conf, 0o600)

    cmd = [
        "rclone",
        "mount",
        "gdrive:",
        str(DRIVE_MOUNT),
        "--config",
        str(rclone_conf),
        "--vfs-cache-mode",
        "minimal",
        "--vfs-cache-max-size",
        "2G",
        "--buffer-size",
        "16M",
        "--dir-cache-time",
        "30s",
        "--daemon",
    ]
    proc = subprocess.run(cmd, capture_output=True, text=True)
    if proc.returncode != 0:
        log(f"rclone mount failed (FUSE may be restricted): {proc.stderr.strip()[:200]}")
        return False

    for _ in range(15):
        if os.path.ismount(DRIVE_MOUNT):
            log(f"Headless rclone Google Drive mount active at {DRIVE_MOUNT}")
            return True
        time.sleep(0.5)
    return os.path.ismount(DRIVE_MOUNT)


def start_drive_api_output_sync(local_output_dir: Path, access_token: str) -> None:
    """Fallback low-memory uploader when FUSE mount isn't permitted in the VM container."""
    if not access_token:
        return

    def drive_req(url: str, method: str = "GET", data: bytes | None = None, content_type: str | None = None):
        headers = {"Authorization": f"Bearer {access_token}"}
        if content_type:
            headers["Content-Type"] = content_type
        req = urllib.request.Request(url, data=data, headers=headers, method=method)
        with urllib.request.urlopen(req, timeout=30) as resp:
            return json.loads(resp.read().decode("utf-8"))

    def ensure_folder(name: str, parent_id: str = "root") -> str:
        safe = name.replace("'", "\\'")
        q = f"name='{safe}' and mimeType='application/vnd.google-apps.folder' and '{parent_id}' in parents and trashed=false"
        res = drive_req(f"https://www.googleapis.com/drive/v3/files?q={urllib.parse.quote(q)}&fields=files(id)&pageSize=1")
        files = res.get("files") or []
        if files:
            return files[0]["id"]
        meta = json.dumps({"name": name, "mimeType": "application/vnd.google-apps.folder", "parents": [parent_id]}).encode()
        created = drive_req("https://www.googleapis.com/drive/v3/files?fields=id", "POST", meta, "application/json")
        return created["id"]

    def upload_file(path: Path, folder_id: str) -> None:
        boundary = "blaco_sync_boundary"
        meta = json.dumps({"name": path.name, "parents": [folder_id]}).encode("utf-8")
        body = (
            f"--{boundary}\r\nContent-Type: application/json; charset=UTF-8\r\n\r\n".encode()
            + meta
            + f"\r\n--{boundary}\r\nContent-Type: application/octet-stream\r\n\r\n".encode()
            + path.read_bytes()
            + f"\r\n--{boundary}--\r\n".encode()
        )
        drive_req(
            "https://www.googleapis.com/upload/drive/v3/files?uploadType=multipart&fields=id",
            "POST",
            body,
            f"multipart/related; boundary={boundary}",
        )

    def worker() -> None:
        try:
            root_id = ensure_folder(DRIVE_ROOT_NAME)
            out_id = ensure_folder("output", root_id)
        except Exception as exc:
            log(f"Drive API fallback sync disabled: {exc}")
            return

        synced: set[str] = set()
        log("Drive API fallback output watcher active.")
        while True:
            try:
                for p in local_output_dir.iterdir():
                    if p.is_file() and not p.name.startswith(".") and p.name not in synced:
                        upload_file(p, out_id)
                        synced.add(p.name)
                        log(f"Synced output to Google Drive: {p.name}")
            except Exception as exc:
                log(f"Output sync retry warning: {exc}")
            time.sleep(3)

    threading.Thread(target=worker, daemon=True).start()


def ensure_drive_layout() -> None:
    mounted = os.path.ismount(DRIVE_MOUNT) or (DRIVE_MOUNT.exists() and any(DRIVE_MOUNT.iterdir()))
    if not mounted and DRIVE_ACCESS_TOKEN:
        mounted = try_rclone_mount(DRIVE_ACCESS_TOKEN)

    if not mounted:
        log("Attempting native google.colab.drive.mount fallback...")
        try:
            from google.colab import drive  # type: ignore

            drive.mount("/content/drive", force_remount=False)
            mounted = True
        except Exception as exc:
            log(f"Drive FUSE mount skipped ({exc}); using local staging + Drive API output sync.")

    for rel in DRIVE_SUBDIRS:
        (DRIVE_ROOT / rel).mkdir(parents=True, exist_ok=True)
    log(f"Workspace ready at {DRIVE_ROOT} (mounted={mounted})")

    if not mounted and DRIVE_ACCESS_TOKEN:
        start_drive_api_output_sync(DRIVE_ROOT / "output", DRIVE_ACCESS_TOKEN)


def ensure_comfyui() -> None:
    if not (COMFY_DIR / "main.py").exists():
        log("Cloning ComfyUI (shallow depth=1)...")
        run(["git", "clone", "--depth", "1", "https://github.com/comfyanonymous/ComfyUI.git", str(COMFY_DIR)])
    else:
        log("ComfyUI already present.")

    if shutil.which("uv") is None:
        run([sys.executable, "-m", "pip", "install", "-q", "uv"], check=False)

    env_cache = DRIVE_ROOT / "env" / "uv-cache"
    os.environ.setdefault("UV_CACHE_DIR", str(env_cache))

    req_file = COMFY_DIR / "requirements.txt"
    if shutil.which("uv"):
        run(["uv", "pip", "install", "--system", "-q", "-r", str(req_file)])
    else:
        run([sys.executable, "-m", "pip", "install", "-q", "-r", str(req_file)])

    extra_req = DRIVE_ROOT / "env" / "requirements.txt"
    if extra_req.exists() and extra_req.stat().st_size > 0:
        log("Installing user extra requirements from Drive...")
        if shutil.which("uv"):
            run(["uv", "pip", "install", "--system", "-q", "-r", str(extra_req)], check=False)
        else:
            run([sys.executable, "-m", "pip", "install", "-q", "-r", str(extra_req)], check=False)


def configure_paths() -> None:
    yaml_path = COMFY_DIR / "extra_model_paths.yaml"
    yaml_content = f"""blaco_drive:
  base_path: {DRIVE_ROOT}/models/
  checkpoints: checkpoints/
  loras: loras/
  vae: vae/
  controlnet: controlnet/
  clip: clip/
  unet: unet/
  embeddings: embeddings/
  upscale_models: upscale_models/
"""
    yaml_path.write_text(yaml_content, encoding="utf-8")
    log(f"Wrote {yaml_path}")


def detect_gpu_flags() -> list[str]:
    """Select memory-safe ComfyUI flags based on GPU VRAM."""
    flags = [
        "--listen",
        "127.0.0.1",
        "--port",
        str(COMFY_PORT),
        "--input-directory",
        str(DRIVE_ROOT / "input"),
        "--output-directory",
        str(DRIVE_ROOT / "output"),
        "--preview-method",
        "latent2rgb",
        "--cache-lru",
        "1",
    ]
    try:
        out = subprocess.check_output(
            ["nvidia-smi", "--query-gpu=memory.total", "--format=csv,noheader,nounits"],
            text=True,
        ).strip()
        vram_mb = int(out.splitlines()[0].strip())
        log(f"Detected GPU VRAM: {vram_mb} MiB")
        if vram_mb <= 16384:
            flags.append("--lowvram")
        elif vram_mb <= 26000:
            flags.append("--normalvram")
        else:
            flags.append("--highvram")
    except Exception:
        log("No NVIDIA GPU detected; running in --cpu mode")
        flags.append("--cpu")
    return flags


def start_optional_tunnel() -> None:
    if TUNNEL_MODE != "cloudflared":
        return
    if shutil.which("cloudflared") is None:
        log("Downloading cloudflared for optional tunnel fallback...")
        subprocess.run(
            [
                "bash",
                "-lc",
                "curl -fsSL https://github.com/cloudflare/cloudflared/releases/latest/download/cloudflared-linux-amd64 -o /usr/local/bin/cloudflared && chmod +x /usr/local/bin/cloudflared",
            ],
            check=False,
        )
    if shutil.which("cloudflared") is None:
        log("cloudflared unavailable; falling back to Jupyter proxy.")
        return

    proc = subprocess.Popen(
        ["cloudflared", "tunnel", "--no-autoupdate", "--url", f"http://127.0.0.1:{COMFY_PORT}"],
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        text=True,
    )

    def watch_url() -> None:
        assert proc.stdout is not None
        pattern = re.compile(r"https://[a-zA-Z0-9-]+\.trycloudflare\.com")
        for line in proc.stdout:
            m = pattern.search(line)
            if m:
                print(f"BLACO_TUNNEL_URL={m.group(0)}", flush=True)
                return

    threading.Thread(target=watch_url, daemon=True).start()


def start_idle_guard() -> None:
    guard_path = Path(__file__).parent / "blaco_idle_guard.py"
    if not guard_path.exists():
        guard_path = Path(__file__).parent / "idle_guard.py"
    if guard_path.exists() and IDLE_TIMEOUT_MIN > 0:
        log(f"Starting failsafe idle_guard (timeout={IDLE_TIMEOUT_MIN}m)...")
        subprocess.Popen(
            [sys.executable, str(guard_path), str(COMFY_PORT), str(IDLE_TIMEOUT_MIN)],
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )


def main() -> None:
    ensure_drive_layout()
    ensure_comfyui()
    configure_paths()
    start_idle_guard()
    start_optional_tunnel()
    flags = detect_gpu_flags()
    cmd = [sys.executable, str(COMFY_DIR / "main.py"), *flags]
    log("Launching ComfyUI...")
    os.execv(sys.executable, cmd)


if __name__ == "__main__":
    main()
