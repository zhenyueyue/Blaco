# Blaco

**极轻量级开源 Web 端 Google Colab GPU + ComfyUI 控制台**（移动端与桌面端自适应 · MIT License）。

[English README](README.en.md) · [Google OAuth 配置指南](docs/GOOGLE_OAUTH_SETUP.md)

---

## 核心特性

- **极低内存，单文件 / 单容器**：Go 单进程内嵌 React 前端（`go:embed`）+ 纯 Go SQLite（零 CGO），将 Web API、任务队列、闲置看门狗与 ComfyUI 代理合而为一。常驻内存约 **15–30 MB**，Docker 镜像 **< 25 MB**（支持 `amd64` & `arm64`）。
- **直接操控 Colab 开机与销毁**：接入 Google Colab REST API (`v1beta`)，根据登录 Google 账号**动态探测订阅档位**（Free / Pro / Pro+ / Pay-As-You-Go / AI Ultra）与可用 GPU/CPU 规格，一键开机、实时流式日志、一键彻底销毁。
- **双保险防烧 CU 看门狗**：控制端闲置计时自动销毁 + Colab 实例侧 `idle_guard.py` 兜底自毁（即使本地电脑关机或 VPS 断网也不会忘记关机扣算力）。
- **省 CU 模型预下载（CPU Prep）**：临时拉起超低消耗的 CPU 实例将 HuggingFace / 直链大模型下载至 Google Drive，下完立即自动销毁 CPU 实例。
- **移动端友好的 ComfyUI 双模式**：
  - **表单模式（默认）**：导入任意 ComfyUI API Workflow JSON，自动解析并渲染为极简触控表单（提示词、模型、分辨率、步数、Seed、上传参考图），关掉手机浏览器后台照常出图。
  - **桌面端原生 WebUI 代理**：一键通过安全代理访问运行中的 ComfyUI `:8188` 节点界面，无需暴露公网端口；支持一键 `/free` 释放显存与 `/interrupt` 中止任务。
- **Google Drive 持久化存储**：模型、输入素材、工作流与输出成品全部存于 `/MyDrive/Blaco/`，Colab 关机后依然可在网页端离线浏览与下载历史画廊。
- **零配置开箱体验**：内置离线演示模式（Mock Driver），首次运行自动生成加密主密钥与数据库，无需手写 `.env`，0 消耗即可完整体验全部交互流程。

---

## 一键部署与一键启动

### 方式一：Docker 一键启动（推荐 VPS & NAS：群晖 / 飞牛 / 绿联 / Unraid）

```bash
docker run -d \
  --name blaco \
  --restart unless-stopped \
  -p 8788:8788 \
  -v $(pwd)/data:/data \
  ghcr.io/zhenyueyue/blaco:latest
```

或使用仓库内置的 `docker-compose.yml`：

```bash
docker compose up -d
```

打开浏览器访问 `http://你的IP:8788`，按首次引导设置管理员密码即可使用。

### 方式二：本地电脑单文件启动（Windows / macOS / Linux，零依赖）

从 [Releases](https://github.com/zhenyueyue/Blaco/releases) 下载对应平台单文件，解压后直接运行：

```bash
./blaco -open
```

程序会自动在当前目录创建 `./data` 并打开浏览器 `http://127.0.0.1:8788`。

### 方式三：VPS 一键安装脚本（自动配置 systemd 托管）

```bash
curl -fsSL https://raw.githubusercontent.com/zhenyueyue/Blaco/main/scripts/install.sh | sudo sh
```

### 方式四：源码编译运行

需要 Go 1.24+ 与 Node.js 20+：

```bash
# macOS / Linux
make build
./bin/blaco -open
```

```powershell
# Windows PowerShell 一键编译并启动
.\scripts\start.ps1
```

---

## 连接真实 Google Colab 与 Google Drive

新安装默认进入**离线演示模式（Mock，0 算力消耗）**，你可以在「设置」中随时切换演示档位（Free / Pro / Pro+ / AI Ultra）体验开机与出图流程。

要连接真实 Google 账号，请参考详细教程：[docs/GOOGLE_OAUTH_SETUP.md](docs/GOOGLE_OAUTH_SETUP.md)，只需三步：
1. 在 Google Cloud Console 创建 OAuth Web 客户端并开启 **Colab API** 与 **Google Drive API**。
2. 在 Blaco 网页「设置」页粘贴 OAuth Client JSON 与 GCP Quota Project ID（使用本地 AES-256-GCM 加密存储）。
3. 点击「连接 Google 账号」完成授权，即可自动识别你的 Colab 档位与可用 GPU 规格。

---

## Google Drive 目录结构

```text
MyDrive/Blaco/
├── models/
│   ├── checkpoints/
│   ├── unet/
│   ├── loras/
│   ├── vae/
│   ├── controlnet/
│   └── clip/
├── workflows/
├── input/
├── output/
└── env/
```

---

## 环境变量（全部可选）

| 变量名 | 默认值 | 说明 |
| :--- | :--- | :--- |
| `BLACO_ADDR` | `:8788` | HTTP 监听地址 |
| `BLACO_DATA_DIR` | `./data` | SQLite 数据库与加密主密钥存放目录 |
| `BLACO_PUBLIC_URL` | *(自动推导)* | 反向代理公网 HTTPS 地址（用于 Google OAuth 回调） |
| `BLACO_DRIVE_ROOT` | `Blaco` | Google Drive 根目录名 |
| `BLACO_ADMIN_PASSWORD` | *(网页引导设置)* | 自动化部署时预设初始管理员密码 |
| `BLACO_ENCRYPTION_KEY` | *(自动生成)* | 32 字节 hex 或 base64 加密密钥 |

---

## 开发与测试

```bash
# 运行前端类型检查与构建 + Go 竞态检测全量单测
make test
```

## 开源协议

本项目基于 [MIT License](LICENSE) 开源。欢迎提交 Issue 与 PR！
