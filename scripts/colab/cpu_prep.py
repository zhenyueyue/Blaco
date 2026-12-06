#!/usr/bin/env python3
"""Blaco CPU Prep script — download large models into Google Drive on a cheap CPU runtime.

Supports both FUSE-mounted Drive (/content/drive/MyDrive/Blaco) and headless resumable
Google Drive API v3 upload fallback when FUSE is unavailable.
"""

from __future__ import annotations

import json
import os
import sys
import urllib.parse
import urllib.request
from pathlib import Path

DRIVE_ROOT_NAME = os.environ.get("BLACO_DRIVE_ROOT_NAME", "Blaco").strip("/") or "Blaco"
DRIVE_MOUNT = Path("/content/drive/MyDrive")
DRIVE_ROOT = Path(os.environ.get("BLACO_DRIVE_ROOT", str(DRIVE_MOUNT / DRIVE_ROOT_NAME)))
DRIVE_ACCESS_TOKEN = os.environ.get("BLACO_DRIVE_ACCESS_TOKEN", "").strip()


def upload_via_drive_resumable(local_file: Path, subdir: str, access_token: str) -> None:
    def api_json(url: str, method: str = "GET", payload: dict | None = None):
        headers = {"Authorization": f"Bearer {access_token}"}
        body = None
        if payload is not None:
            headers["Content-Type"] = "application/json"
            body = json.dumps(payload).encode("utf-8")
        req = urllib.request.Request(url, data=body, headers=headers, method=method)
        with urllib.request.urlopen(req, timeout=30) as resp:
            return json.loads(resp.read().decode("utf-8"))

    def ensure_folder(name: str, parent_id: str = "root") -> str:
        safe = name.replace("'", "\\'")
        q = f"name='{safe}' and mimeType='application/vnd.google-apps.folder' and '{parent_id}' in parents and trashed=false"
        res = api_json(f"https://www.googleapis.com/drive/v3/files?q={urllib.parse.quote(q)}&fields=files(id)&pageSize=1")
        if res.get("files"):
            return res["files"][0]["id"]
        created = api_json(
            "https://www.googleapis.com/drive/v3/files?fields=id",
            "POST",
            {"name": name, "mimeType": "application/vnd.google-apps.folder", "parents": [parent_id]},
        )
        return created["id"]

    root_id = ensure_folder(DRIVE_ROOT_NAME)
    models_id = ensure_folder("models", root_id)
    target_id = ensure_folder(subdir, models_id)

    size = local_file.stat().st_size
    init_req = urllib.request.Request(
        "https://www.googleapis.com/upload/drive/v3/files?uploadType=resumable",
        data=json.dumps({"name": local_file.name, "parents": [target_id]}).encode("utf-8"),
        headers={
            "Authorization": f"Bearer {access_token}",
            "Content-Type": "application/json; charset=UTF-8",
            "X-Upload-Content-Type": "application/octet-stream",
            "X-Upload-Content-Length": str(size),
        },
        method="POST",
    )
    with urllib.request.urlopen(init_req, timeout=30) as init_resp:
        upload_url = init_resp.headers["Location"]

    chunk_size = 8 * 1024 * 1024  # 8 MiB chunks keeps RAM flat
    offset = 0
    with open(local_file, "rb") as f:
        while offset < size:
            chunk = f.read(chunk_size)
            end = offset + len(chunk) - 1
            put_req = urllib.request.Request(
                upload_url,
                data=chunk,
                headers={
                    "Content-Length": str(len(chunk)),
                    "Content-Range": f"bytes {offset}-{end}/{size}",
                },
                method="PUT",
            )
            try:
                urllib.request.urlopen(put_req, timeout=120).close()
            except urllib.error.HTTPError as e:
                if e.code != 308:
                    raise
            offset += len(chunk)
            pct = int(offset * 100 / max(1, size))
            print(f"[blaco-cpu-prep] Drive upload: {pct}%", flush=True)


def main() -> None:
    if len(sys.argv) < 4:
        print("Usage: cpu_prep.py <url> <subdir> <filename>", file=sys.stderr)
        sys.exit(2)

    url, subdir, filename = sys.argv[1], sys.argv[2].strip("/"), Path(sys.argv[3]).name
    mounted = os.path.ismount(DRIVE_MOUNT)
    dest_dir = (DRIVE_ROOT / "models" / subdir) if mounted else Path("/tmp/blaco_prep")
    dest_dir.mkdir(parents=True, exist_ok=True)
    dest = dest_dir / filename
    tmp = dest_dir / f".{filename}.part"

    headers = {}
    hf_token = os.environ.get("HF_TOKEN", "").strip()
    if hf_token and "huggingface.co" in url:
        headers["Authorization"] = f"Bearer {hf_token}"

    print(f"[blaco-cpu-prep] Downloading {url} -> {dest}", flush=True)
    req = urllib.request.Request(url, headers=headers)
    with urllib.request.urlopen(req) as resp, open(tmp, "wb") as out:
        total = int(resp.headers.get("Content-Length") or 0)
        done = 0
        last_pct = -1
        while True:
            chunk = resp.read(1024 * 1024)
            if not chunk:
                break
            out.write(chunk)
            done += len(chunk)
            if total > 0:
                pct = int(done * 100 / total)
                if pct != last_pct and pct % 10 == 0:
                    print(f"[blaco-cpu-prep] Download: {pct}% ({done // (1024 * 1024)} / {total // (1024 * 1024)} MiB)", flush=True)
                    last_pct = pct

    tmp.replace(dest)
    if not mounted and DRIVE_ACCESS_TOKEN:
        print("[blaco-cpu-prep] Drive FUSE unavailable; streaming 8 MiB resumable upload to Google Drive...", flush=True)
        upload_via_drive_resumable(dest, subdir, DRIVE_ACCESS_TOKEN)
        dest.unlink(missing_ok=True)
    print(f"[blaco-cpu-prep] Completed: models/{subdir}/{filename}", flush=True)


if __name__ == "__main__":
    main()
