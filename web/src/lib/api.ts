export interface AuthStatus {
  setup_complete: boolean;
  authenticated: boolean;
}

export interface AccountStatus {
  mode: 'mock' | 'colab';
  connected: boolean;
  email: string;
  name: string;
  tier: string;
  tier_label: string;
  quota_project: string;
  warning?: string;
}

export interface SavedAccount {
  id: string;
  email: string;
  name: string;
  picture: string;
  tier: string;
  quota_project: string;
  is_active: boolean;
  updated_at: number;
}

export interface RuntimeSpec {
  id: string;
  label: string;
  variant: string;
  accelerator: string;
  high_mem: boolean;
  vram_gb: number;
  ram_gb: number;
  eligible: boolean;
  est_cu_per_hour: number;
  description: string;
}

export interface Runtime {
  id: string;
  name: string;
  spec_id: string;
  accelerator: string;
  high_mem: boolean;
  state: 'booting' | 'ready' | 'busy' | 'destroying' | 'error';
  comfy_ready: boolean;
  comfy_proxy_path?: string;
  gpu_name: string;
  vram_used_mb: number;
  vram_total_mb: number;
  ram_used_mb: number;
  ram_total_mb: number;
  created_at: number;
  last_active_at: number;
  idle_timeout_sec: number;
  idle_remaining_sec: number;
  mode: string;
  error_msg?: string;
}

export interface BootLogEntry {
  timestamp: number;
  level: 'info' | 'warn' | 'error' | 'ok';
  message: string;
}

export interface FieldSpec {
  key: string;
  label: string;
  node_id: string;
  input_name: string;
  type: 'textarea' | 'text' | 'number' | 'select' | 'image' | 'seed';
  default: unknown;
  min?: number;
  max?: number;
  step?: number;
  options?: string[];
  model_group?: string;
  order: number;
}

export interface Workflow {
  id: string;
  name: string;
  description: string;
  category: string;
  recommended_gpu: string;
  graph_json: string;
  fields: FieldSpec[];
  is_builtin: boolean;
  created_at: number;
  updated_at: number;
}

export interface Job {
  id: string;
  workflow_id: string;
  workflow_name: string;
  runtime_id: string;
  spec_id: string;
  auto_destroy: boolean;
  status: 'queued' | 'running' | 'completed' | 'failed' | 'canceled';
  progress: number;
  current_node: string;
  params: Record<string, unknown>;
  outputs: string[];
  error_msg?: string;
  created_at: number;
  updated_at: number;
}

export interface DriveFile {
  id: string;
  name: string;
  category: 'models' | 'input' | 'output' | 'workflows';
  subdir: string;
  size_bytes: number;
  mime_type: string;
  modified_at: number;
  content_url: string;
}

export interface Settings {
  active_provider: 'mock' | 'colab';
  idle_timeout_minutes: number;
  drive_root_folder: string;
  google_quota_project: string;
  oauth_callback_url: string;
  has_oauth_client: boolean;
  mock_tier: 'free' | 'pro' | 'pro_plus' | 'ai_ultra';
  tunnel_mode: 'jupyter_proxy' | 'cloudflared';
  memory_mb: string;
  sys_memory_mb: string;
}

async function request<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, {
    credentials: 'same-origin',
    ...init,
    headers: {
      ...(init?.body instanceof FormData ? {} : { 'Content-Type': 'application/json' }),
      ...(init?.headers || {}),
    },
  });
  const text = await res.text();
  let data: unknown = {};
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = { error: text };
    }
  }
  if (!res.ok) {
    const errMsg = (data as { error?: string })?.error || `HTTP ${res.status}`;
    throw new Error(errMsg);
  }
  return data as T;
}

export const api = {
  authStatus: () => request<AuthStatus>('/api/v1/auth/status'),
  setup: (password: string) =>
    request<{ ok: boolean }>('/api/v1/auth/setup', {
      method: 'POST',
      body: JSON.stringify({ password }),
    }),
  login: (password: string) =>
    request<{ ok: boolean }>('/api/v1/auth/login', {
      method: 'POST',
      body: JSON.stringify({ password }),
    }),
  logout: () => request<{ ok: boolean }>('/api/v1/auth/logout', { method: 'POST' }),

  accountStatus: () => request<AccountStatus>('/api/v1/account'),
  listAccounts: () => request<{ accounts: SavedAccount[] }>('/api/v1/accounts'),
  activateAccount: (id: string) =>
    request<{ ok: boolean }>(`/api/v1/accounts/${encodeURIComponent(id)}/activate`, { method: 'POST' }),
  deleteAccount: (id: string) =>
    request<{ ok: boolean }>(`/api/v1/accounts/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  saveOAuthConfig: (client_json: string, quota_project: string) =>
    request<{ ok: boolean; quota_project: string }>('/api/v1/oauth/config', {
      method: 'POST',
      body: JSON.stringify({ client_json, quota_project }),
    }),
  startOAuth: () => request<{ auth_url: string }>('/api/v1/oauth/start'),

  getSettings: () => request<Settings>('/api/v1/settings'),
  updateSettings: (patch: Partial<Settings>) =>
    request<Settings>('/api/v1/settings', {
      method: 'PUT',
      body: JSON.stringify(patch),
    }),

  listSpecs: () => request<{ specs: RuntimeSpec[] }>('/api/v1/specs'),
  listRuntimes: () => request<{ runtimes: Runtime[] }>('/api/v1/runtimes'),
  createRuntime: (spec_id: string, name?: string, high_mem?: boolean) =>
    request<Runtime>('/api/v1/runtimes', {
      method: 'POST',
      body: JSON.stringify({ spec_id, name, high_mem }),
    }),
  deleteRuntime: (id: string) =>
    request<{ ok: boolean }>(`/api/v1/runtimes/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  runtimeLogs: (id: string) =>
    request<{ logs: BootLogEntry[] }>(`/api/v1/runtimes/${encodeURIComponent(id)}/logs`),
  freeMemory: (id: string) =>
    request<{ ok: boolean }>(`/api/v1/runtimes/${encodeURIComponent(id)}/free`, { method: 'POST' }),
  interruptRuntime: (id: string) =>
    request<{ ok: boolean }>(`/api/v1/runtimes/${encodeURIComponent(id)}/interrupt`, { method: 'POST' }),
  runCPUPrep: (payload: { url: string; subdir: string; filename: string; hf_token?: string }) =>
    request<{ file: DriveFile; logs: BootLogEntry[] }>('/api/v1/prep/model', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  listWorkflows: () => request<{ workflows: Workflow[] }>('/api/v1/workflows'),
  createWorkflow: (payload: {
    name: string;
    description: string;
    category: string;
    recommended_gpu: string;
    graph_json: string;
  }) =>
    request<Workflow>('/api/v1/workflows', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  deleteWorkflow: (id: string) =>
    request<{ ok: boolean }>(`/api/v1/workflows/${encodeURIComponent(id)}`, { method: 'DELETE' }),

  listJobs: () => request<{ jobs: Job[] }>('/api/v1/jobs'),
  createJob: (payload: {
    runtime_id?: string;
    spec_id?: string;
    workflow_id: string;
    auto_destroy: boolean;
    params: Record<string, unknown>;
  }) =>
    request<Job>('/api/v1/jobs', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  cancelJob: (id: string) =>
    request<{ ok: boolean }>(`/api/v1/jobs/${encodeURIComponent(id)}/cancel`, { method: 'POST' }),

  listDriveFiles: (category: string) =>
    request<{ files: DriveFile[] }>(`/api/v1/drive/files?category=${encodeURIComponent(category)}`),
  uploadDriveFile: (file: File, category: string, subdir = '') => {
    const fd = new FormData();
    fd.append('file', file);
    fd.append('category', category);
    if (subdir) fd.append('subdir', subdir);
    return request<DriveFile>('/api/v1/drive/upload', { method: 'POST', body: fd });
  },
  deleteDriveFile: (id: string) =>
    request<{ ok: boolean }>(`/api/v1/drive/files/${encodeURIComponent(id)}`, { method: 'DELETE' }),
};

export function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  const units = ['KB', 'MB', 'GB', 'TB'];
  let v = bytes / 1024;
  let i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v.toFixed(v >= 10 ? 1 : 2)} ${units[i]}`;
}

export function formatCountdown(sec: number): string {
  const m = Math.floor(sec / 60);
  const s = sec % 60;
  return `${m}:${s.toString().padStart(2, '0')}`;
}
