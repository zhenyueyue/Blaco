# Blaco

**Ultra-lightweight open-source web controller for Google Colab GPU instances, ComfyUI workflows, and Google Drive storage.** (Mobile & desktop responsive · MIT License)

[中文文档](README.md) · [Google OAuth Setup Guide](docs/GOOGLE_OAUTH_SETUP.md)

---

## Highlights

- **Single Binary & Tiny Footprint**: One Go binary embedding the React SPA (`go:embed`) and pure-Go SQLite (zero CGO). Web API, job queue, idle watchdog, and ComfyUI reverse proxy run in one process using **~15–30 MB RAM** and a **< 25 MB** multi-arch Docker image (`amd64` + `arm64`).
- **Direct Colab Instance Lifecycle**: Connects to Google's Colab REST API (`v1beta`), dynamically detects your logged-in Google account tier (Free / Pro / Pro+ / Pay-As-You-Go / AI Ultra) and eligible accelerators, with one-click boot, live logs, and one-click destroy.
- **Dual-Layer Auto-Destroy Watchdog**: Controller-side idle timeout plus an in-VM `idle_guard.py` failsafe so you never burn Compute Units if your laptop sleeps or your VPS drops offline.
- **CPU Prep Mode**: Spin up an ultra-cheap CPU runtime to download huge weights into Google Drive, then automatically destroy it before booting a GPU.
- **Mobile-Friendly ComfyUI Studio**:
  - **Form Mode (default)**: Import any ComfyUI API Workflow JSON to auto-render clean touch-friendly forms with background queue execution.
  - **Desktop Native WebUI Proxy**: Securely proxy `:8188` when you want to edit node graphs visually—no public ngrok tunnels needed. Includes one-click `/free` VRAM purge and `/interrupt`.
- **Google Drive Persistent Storage**: Models, inputs, workflows, and outputs live in `/MyDrive/Blaco/` and remain browsable offline even when all Colab runtimes are terminated.

---

## One-Click Deployment

### Docker (VPS & NAS — Synology, QNAP, Unraid, CasaOS, fnOS)

```bash
docker run -d \
  --name blaco \
  --restart unless-stopped \
  -p 8788:8788 \
  -v $(pwd)/data:/data \
  ghcr.io/zhenyueyue/blaco:latest
```

Or with Docker Compose:

```bash
docker compose up -d
```

### Local Computer (Windows / macOS / Linux — Zero Dependencies)

Download the single executable from [Releases](https://github.com/zhenyueyue/Blaco/releases) and run:

```bash
./blaco -open
```

### VPS One-Line Installer (Linux systemd)

```bash
curl -fsSL https://raw.githubusercontent.com/zhenyueyue/Blaco/main/scripts/install.sh | sudo sh
```

### Build from Source

```bash
make build
./bin/blaco -open
```

---

## License

Released under the [MIT License](LICENSE).
