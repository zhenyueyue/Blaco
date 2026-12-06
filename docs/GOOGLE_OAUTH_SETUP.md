# Google OAuth2 & Colab API 配置指南

Blaco 使用你自己的 Google Cloud OAuth2 客户端直接连接 Google Colab REST API (`v1beta`) 与 Google Drive API (`v3`)，所有令牌均通过本地 `AES-256-GCM` 密钥加密存储在 `./data/blaco.db` 中，不会上传至任何第三方服务器。

## 1. 创建 Google Cloud 项目并开启 API

1. 打开 [Google Cloud Console](https://console.cloud.google.com/)，新建或选择一个项目，记下你的 **Project ID**（后续作为 `GCP Quota Project ID` 填写）。
2. 在 **APIs & Services → Library** 中搜索并启用以下两个 API：
   - **Google Drive API**
   - **Colab API** (`colaboratory.googleapis.com`)

## 2. 配置 OAuth 同意屏幕（Consent Screen）

1. 进入 **APIs & Services → OAuth consent screen**（或 Google Auth Platform）。
2. 选择 **External**，填写应用名称（如 `Blaco`）与联系邮箱。
3. 在 **Scopes** 中添加以下权限（或在授权时由 Blaco 自动请求）：
   - `https://www.googleapis.com/auth/colaboratory`（管理 Colab 运行时）
   - `https://www.googleapis.com/auth/drive.file`（仅访问 Blaco 创建的目录和作品，不会读取你网盘中的其他私人文件）
   - `https://www.googleapis.com/auth/userinfo.email`
   - `https://www.googleapis.com/auth/userinfo.profile`
4. 在 **Test users** 中添加你要登录的 Google 账号邮箱。

## 3. 创建 OAuth Web 客户端凭据

1. 进入 **APIs & Services → Credentials → Create Credentials → OAuth client ID**。
2. 应用类型选择 **Web application**。
3. 在 **Authorized redirect URIs** 中填入 Blaco 设置页显示的回调地址（可直接点一键复制）：
   - 本地电脑默认：`http://127.0.0.1:8788/api/v1/oauth/callback`
   - VPS / NAS 公网域名：`https://你的域名/api/v1/oauth/callback`（并在环境变量中设置 `BLACO_PUBLIC_URL=https://你的域名`）
4. 创建完成后，下载 `.json` 文件。

## 4. 在 Blaco 网页端一键导入并授权

1. 打开 Blaco → 进入 **设置（Settings）**。
2. 直接拖拽或选择上传刚才下载的 `client_secret_*.json` 文件（Blaco 会自动识别其中的 `project_id` 作为 Quota Project，并通过本地 `AES-256-GCM` 加密保存）。
3. 点击 **连接 Google 账号**，完成授权后自动跳回 Blaco，即可自动识别你的 Colab 档位（Free / Pro / Pro+ / AI Ultra）与可用 GPU 规格。
