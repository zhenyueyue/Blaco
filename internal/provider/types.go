package provider

import (
	"context"
	"io"
	"net/http"
)

// AccountStatus summarizes the currently active Colab account and subscription tier.
type AccountStatus struct {
	Mode         string `json:"mode"` // "mock" or "colab"
	Connected    bool   `json:"connected"`
	Email        string `json:"email"`
	Name         string `json:"name"`
	Tier         string `json:"tier"`       // "free", "pro", "pro_plus", "ai_ultra", "demo"
	TierLabel    string `json:"tier_label"` // Human-readable label
	QuotaProject string `json:"quota_project"`
	Warning      string `json:"warning,omitempty"`
}

// RuntimeSpec describes a Colab hardware configuration eligible for the signed-in account.
type RuntimeSpec struct {
	ID           string  `json:"id"`
	Label        string  `json:"label"`
	Variant      string  `json:"variant"`     // DEFAULT, GPU, TPU
	Accelerator  string  `json:"accelerator"` // CPU, T4, L4, G4, A100, H100, V5E1
	HighMem      bool    `json:"high_mem"`
	VRAMGB       int     `json:"vram_gb"`
	RAMGB        int     `json:"ram_gb"`
	Eligible     bool    `json:"eligible"`
	EstCUPerHour float64 `json:"est_cu_per_hour"`
	Description  string  `json:"description"`
}

// Runtime represents a live Colab runtime instance running ComfyUI.
type Runtime struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	SpecID           string `json:"spec_id"`
	Accelerator      string `json:"accelerator"`
	HighMem          bool   `json:"high_mem"`
	State            string `json:"state"` // booting, ready, busy, destroying, error
	ComfyReady       bool   `json:"comfy_ready"`
	ComfyProxyPath   string `json:"comfy_proxy_path,omitempty"`
	GPUName          string `json:"gpu_name"`
	VRAMUsedMB       int    `json:"vram_used_mb"`
	VRAMTotalMB      int    `json:"vram_total_mb"`
	RAMUsedMB        int    `json:"ram_used_mb"`
	RAMTotalMB       int    `json:"ram_total_mb"`
	CreatedAt        int64  `json:"created_at"`
	LastActiveAt     int64  `json:"last_active_at"`
	IdleTimeoutSec   int    `json:"idle_timeout_sec"`
	IdleRemainingSec int    `json:"idle_remaining_sec"`
	Mode             string `json:"mode"`
	ErrorMsg         string `json:"error_msg,omitempty"`
}

// BootLogEntry is a timestamped console log line from runtime bootstrap or CPU prep.
type BootLogEntry struct {
	Timestamp int64  `json:"timestamp"`
	Level     string `json:"level"` // info, warn, error, ok
	Message   string `json:"message"`
}

// CreateRuntimeRequest specifies hardware options when booting a Colab runtime.
type CreateRuntimeRequest struct {
	SpecID  string `json:"spec_id"`
	Name    string `json:"name,omitempty"`
	HighMem bool   `json:"high_mem,omitempty"`
}

// CPUPrepRequest downloads a model file into Google Drive on a low-cost CPU runtime.
type CPUPrepRequest struct {
	URL      string `json:"url"`
	Subdir   string `json:"subdir"` // checkpoints, loras, vae, unet, controlnet
	Filename string `json:"filename"`
	HFToken  string `json:"hf_token,omitempty"`
}

// DriveFile represents a file stored inside Google Drive /Blaco/{models,input,output,workflows}.
type DriveFile struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Category   string `json:"category"` // models, input, output, workflows
	Subdir     string `json:"subdir"`
	SizeBytes  int64  `json:"size_bytes"`
	MimeType   string `json:"mime_type"`
	ModifiedAt int64  `json:"modified_at"`
	ContentURL string `json:"content_url"`
}

// PromptUpdate reports incremental progress while ComfyUI executes a workflow.
type PromptUpdate struct {
	Progress    int      `json:"progress"`
	CurrentNode string   `json:"current_node"`
	Outputs     []string `json:"outputs,omitempty"`
}

// Provider abstracts Colab runtime lifecycle, ComfyUI execution, and Google Drive storage.
type Provider interface {
	Name() string
	AccountStatus(ctx context.Context) (*AccountStatus, error)
	ListSpecs(ctx context.Context) ([]RuntimeSpec, error)
	ListRuntimes(ctx context.Context) ([]Runtime, error)
	GetRuntime(ctx context.Context, id string) (*Runtime, error)
	CreateRuntime(ctx context.Context, req CreateRuntimeRequest, onLog func(BootLogEntry)) (*Runtime, error)
	DeleteRuntime(ctx context.Context, id string) error
	RuntimeLogs(id string) []BootLogEntry
	TouchRuntime(id string)

	// ComfyUI controls
	ExecutePrompt(ctx context.Context, runtimeID, jobID, workflowJSON string, params map[string]any, onProgress func(PromptUpdate)) ([]string, error)
	Interrupt(ctx context.Context, runtimeID string) error
	FreeMemory(ctx context.Context, runtimeID string) error
	ProxyComfyUI(w http.ResponseWriter, r *http.Request, runtimeID, subPath string)

	// CPU Prep (save GPU Compute Units)
	RunCPUPrep(ctx context.Context, req CPUPrepRequest, onLog func(BootLogEntry)) (*DriveFile, error)

	// Google Drive asset operations (available even when all Colab runtimes are off)
	ListDriveFiles(ctx context.Context, category string) ([]DriveFile, error)
	UploadDriveFile(ctx context.Context, category, subdir, filename, mimeType string, r io.Reader) (*DriveFile, error)
	OpenDriveFile(ctx context.Context, fileID string) (io.ReadCloser, string, string, error)
	DeleteDriveFile(ctx context.Context, fileID string) error
}
