package colab

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/zhenyueyue/Blaco/internal/auth"
	"github.com/zhenyueyue/Blaco/internal/drive"
	"github.com/zhenyueyue/Blaco/internal/provider"
	"github.com/zhenyueyue/Blaco/internal/store"
	colabscripts "github.com/zhenyueyue/Blaco/scripts/colab"
	"golang.org/x/oauth2"
)

const defaultColabAPIBase = "https://colaboratory.googleapis.com"

// Provider implements real Google Colab REST API (v1beta) + Jupyter Kernel bootstrap +
// ComfyUI WebSocket/HTTP API + Google Drive v3.
type Provider struct {
	store      *store.Store
	auth       *auth.Manager
	drive      *drive.Client
	apiBase    string
	httpClient *http.Client
	// tokenOverride lets unit tests supply a mock TokenSource without live Google OAuth.
	tokenOverride func(ctx context.Context) (oauth2.TokenSource, *store.Account, error)

	mu       sync.RWMutex
	sessions map[string]*runtimeSession
	logs     map[string][]provider.BootLogEntry
}

type runtimeSession struct {
	Runtime    provider.Runtime
	JupyterURL string
	ProxyToken string
	ComfyBase  string
	UseTunnel  bool
	LastActive time.Time
}

func New(st *store.Store, authMgr *auth.Manager, driveRoot string) *Provider {
	return &Provider{
		store:      st,
		auth:       authMgr,
		drive:      drive.NewClient(driveRoot),
		apiBase:    defaultColabAPIBase,
		httpClient: &http.Client{Timeout: 30 * time.Second},
		sessions:   make(map[string]*runtimeSession),
		logs:       make(map[string][]provider.BootLogEntry),
	}
}

func (p *Provider) Name() string { return "colab" }

func (p *Provider) idleTimeoutSec() int {
	mins, err := strconv.Atoi(p.store.GetSettingOr("idle_timeout_minutes", "15"))
	if err != nil || mins < 1 {
		mins = 15
	}
	return mins * 60
}

func (p *Provider) apiClient(ctx context.Context) (*http.Client, oauth2.TokenSource, *store.Account, error) {
	if p.tokenOverride != nil {
		ts, acc, err := p.tokenOverride(ctx)
		if err != nil {
			return nil, nil, acc, err
		}
		return oauth2.NewClient(ctx, ts), ts, acc, nil
	}
	ts, acc, err := p.auth.ActiveTokenSource(ctx)
	if err != nil {
		return nil, nil, acc, err
	}
	return oauth2.NewClient(ctx, ts), ts, acc, nil
}

func (p *Provider) doColabJSON(ctx context.Context, method, path string, body any, out any) error {
	hc, _, acc, err := p.apiClient(ctx)
	if err != nil {
		return err
	}
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, p.apiBase+path, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	qp := ""
	if acc != nil {
		qp = acc.QuotaProject
	}
	if qp == "" {
		qp = p.store.GetSettingOr("google_quota_project", "")
	}
	if qp != "" {
		req.Header.Set("X-Goog-User-Project", qp)
	}

	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return fmt.Errorf("colab API %s %s (%d): %s", method, path, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

func (p *Provider) AccountStatus(ctx context.Context) (*provider.AccountStatus, error) {
	acc, err := p.store.ActiveAccount()
	if err != nil {
		return nil, err
	}
	if acc == nil && p.tokenOverride != nil {
		_, acc, _ = p.tokenOverride(ctx)
	}
	if acc == nil {
		return &provider.AccountStatus{
			Mode:      "colab",
			Connected: false,
			Tier:      "unconnected",
			TierLabel: "Not Connected",
			Warning:   "Connect a Google account in Settings to query your Colab tier and GPU availability.",
		}, nil
	}

	specs, specErr := p.ListSpecs(ctx)
	tier := acc.Tier
	if specErr == nil && len(specs) > 0 {
		tier = inferTierFromSpecs(specs)
		if tier != acc.Tier && acc.ID != "" {
			_ = p.store.UpdateAccountTier(acc.ID, tier)
		}
	}

	label, warn := formatTier(tier)
	if specErr != nil && warn == "" {
		warn = fmt.Sprintf("Could not sync live Colab specs yet (%v). Ensure Colab API is enabled in your GCP Quota Project.", specErr)
	}

	qp := acc.QuotaProject
	if qp == "" {
		qp = p.store.GetSettingOr("google_quota_project", "")
	}
	return &provider.AccountStatus{
		Mode:         "colab",
		Connected:    true,
		Email:        acc.Email,
		Name:         acc.Name,
		Tier:         tier,
		TierLabel:    label,
		QuotaProject: qp,
		Warning:      warn,
	}, nil
}

func inferTierFromSpecs(specs []provider.RuntimeSpec) string {
	has := func(accel string) bool {
		for _, s := range specs {
			if strings.EqualFold(s.Accelerator, accel) && s.Eligible {
				return true
			}
		}
		return false
	}
	switch {
	case has("G4") || has("H100"):
		return "ai_ultra"
	case has("A100"):
		return "pro_plus"
	case has("L4"):
		return "pro"
	default:
		return "free"
	}
}

func formatTier(tier string) (string, string) {
	switch tier {
	case "ai_ultra":
		return "Google AI Ultra / Pro+", ""
	case "pro_plus":
		return "Colab Pro+", ""
	case "pro":
		return "Colab Pro / Pay-As-You-Go", ""
	case "free":
		return "Colab Free", "Free tier restricts background sessions and high-VRAM GPUs. Consider Colab Pro or Pay-As-You-Go for smooth ComfyUI workflows."
	default:
		return "Google Account Connected", ""
	}
}

// ListSpecs queries GET /v1beta/runtimespecs to reflect the exact hardware eligible for the logged-in user.
func (p *Provider) ListSpecs(ctx context.Context) ([]provider.RuntimeSpec, error) {
	var raw struct {
		RuntimeSpecs []struct {
			Name        string `json:"name"`
			Variant     string `json:"variant"`
			Accelerator string `json:"accelerator"`
			Shape       string `json:"shape"`
			Eligible    *bool  `json:"eligible"`
		} `json:"runtimeSpecs"`
	}
	if err := p.doColabJSON(ctx, http.MethodGet, "/v1beta/runtimespecs", nil, &raw); err != nil {
		return nil, err
	}

	specs := make([]provider.RuntimeSpec, 0, len(raw.RuntimeSpecs))
	for _, rs := range raw.RuntimeSpecs {
		accel := rs.Accelerator
		if accel == "" || accel == "ACCELERATOR_UNSPECIFIED" {
			accel = "CPU"
		}
		highMem := strings.Contains(strings.ToUpper(rs.Shape), "HIGHMEM")
		eligible := true
		if rs.Eligible != nil {
			eligible = *rs.Eligible
		}
		vram, ram, estCU, desc := specHardwareMeta(accel, highMem)
		id := strings.ToLower(fmt.Sprintf("%s-%s", rs.Variant, accel))
		if highMem {
			id += "-highmem"
		}
		label := accel
		if vram > 0 {
			label = fmt.Sprintf("NVIDIA %s · %dGB VRAM", accel, vram)
		} else {
			label = "CPU Standard (Prep)"
		}
		if highMem {
			label += " (High-RAM)"
		}
		specs = append(specs, provider.RuntimeSpec{
			ID:           id,
			Label:        label,
			Variant:      rs.Variant,
			Accelerator:  accel,
			HighMem:      highMem,
			VRAMGB:       vram,
			RAMGB:        ram,
			Eligible:     eligible,
			EstCUPerHour: estCU,
			Description:  desc,
		})
	}
	return specs, nil
}

func specHardwareMeta(accel string, highMem bool) (vram, ram int, cu float64, desc string) {
	switch strings.ToUpper(accel) {
	case "T4":
		ram = 15
		if highMem {
			ram = 51
		}
		return 16, ram, 1.96, "Value GPU for SDXL / SD1.5 with Blaco --lowvram."
	case "L4":
		return 24, 53, 4.82, "Balanced 24GB GPU ideal for Flux FP8 & SDXL."
	case "A100":
		return 40, 83, 11.77, "High-speed 40GB GPU for heavy multi-LoRA & video graphs."
	case "G4":
		return 96, 167, 10.0, "96GB workstation GPU for massive diffusion/video models."
	case "H100":
		return 80, 167, 16.0, "Flagship H100 accelerator for maximum throughput."
	case "V5E1", "V6E1":
		return 16, 47, 3.5, "Google Cloud TPU runtime."
	default:
		ram = 12
		if highMem {
			ram = 51
		}
		return 0, ram, 0.08, "Ultra-low CU CPU runtime for downloading models into Drive."
	}
}

func (p *Provider) ListRuntimes(ctx context.Context) ([]provider.Runtime, error) {
	var raw struct {
		Runtimes []apiRuntime `json:"runtimes"`
	}
	if err := p.doColabJSON(ctx, http.MethodGet, "/v1beta/runtimes", nil, &raw); err != nil {
		return p.snapshotSessions(), nil
	}

	timeout := p.idleTimeoutSec()
	p.mu.Lock()
	seen := map[string]bool{}
	var toProbe []*runtimeSession
	for _, ar := range raw.Runtimes {
		id := shortRuntimeID(ar.Name)
		seen[id] = true
		sess, exists := p.sessions[id]
		if !exists {
			vram, ram, _, _ := specHardwareMeta(ar.Accelerator, strings.Contains(strings.ToUpper(ar.Shape), "HIGHMEM"))
			sess = &runtimeSession{
				Runtime: provider.Runtime{
					ID:             id,
					Name:           "Colab " + ar.Accelerator,
					Accelerator:    ar.Accelerator,
					State:          "ready",
					ComfyProxyPath: fmt.Sprintf("/api/v1/runtimes/%s/comfy-ui/", id),
					GPUName:        ar.Accelerator,
					VRAMTotalMB:    vram * 1024,
					RAMTotalMB:     ram * 1024,
					CreatedAt:      time.Now().Unix(),
					LastActiveAt:   time.Now().Unix(),
					Mode:           "colab",
				},
				LastActive: time.Now(),
			}
			p.sessions[id] = sess
		}
		if ar.ConnectionInfo != nil && ar.ConnectionInfo.URL != "" {
			sess.JupyterURL = strings.TrimRight(ar.ConnectionInfo.URL, "/")
			sess.ProxyToken = ar.ConnectionInfo.Token
			if !sess.UseTunnel {
				sess.ComfyBase = sess.JupyterURL + "/proxy/8188"
			}
		}
		sess.Runtime.IdleTimeoutSec = timeout
		rem := timeout - int(time.Since(sess.LastActive).Seconds())
		if rem < 0 {
			rem = 0
		}
		sess.Runtime.IdleRemainingSec = rem
		if sess.ComfyBase != "" && sess.Runtime.State != "booting" {
			toProbe = append(toProbe, sess)
		}
	}

	for id, sess := range p.sessions {
		if !seen[id] && sess.Runtime.State != "booting" {
			delete(p.sessions, id)
		}
	}
	p.mu.Unlock()

	// Refresh real VRAM/RAM telemetry from ComfyUI /system_stats without holding lock.
	for _, sess := range toProbe {
		if stats, err := p.fetchComfyStats(ctx, sess); err == nil {
			p.mu.Lock()
			sess.Runtime.ComfyReady = true
			if stats.GPUName != "" {
				sess.Runtime.GPUName = stats.GPUName
			}
			if stats.VRAMTotalMB > 0 {
				sess.Runtime.VRAMTotalMB = stats.VRAMTotalMB
				sess.Runtime.VRAMUsedMB = stats.VRAMUsedMB
			}
			if stats.RAMTotalMB > 0 {
				sess.Runtime.RAMTotalMB = stats.RAMTotalMB
				sess.Runtime.RAMUsedMB = stats.RAMUsedMB
			}
			p.mu.Unlock()
		}
	}

	return p.snapshotSessions(), nil
}

func (p *Provider) snapshotSessions() []provider.Runtime {
	p.mu.RLock()
	defer p.mu.RUnlock()
	out := make([]provider.Runtime, 0, len(p.sessions))
	for _, s := range p.sessions {
		out = append(out, s.Runtime)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out
}

func (p *Provider) GetRuntime(_ context.Context, id string) (*provider.Runtime, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	s, ok := p.sessions[id]
	if !ok {
		return nil, errors.New("runtime not found")
	}
	cp := s.Runtime
	return &cp, nil
}

type apiRuntime struct {
	Name           string `json:"name"`
	Variant        string `json:"variant,omitempty"`
	Accelerator    string `json:"accelerator,omitempty"`
	Shape          string `json:"shape,omitempty"`
	ConnectionInfo *struct {
		URL   string `json:"url"`
		Token string `json:"token"`
	} `json:"connectionInfo,omitempty"`
}

func shortRuntimeID(fullName string) string {
	return strings.TrimPrefix(fullName, "runtimes/")
}

func (p *Provider) appendLog(id, level, msg string, onLog func(provider.BootLogEntry)) {
	entry := provider.BootLogEntry{Timestamp: time.Now().Unix(), Level: level, Message: msg}
	p.mu.Lock()
	p.logs[id] = append(p.logs[id], entry)
	if len(p.logs[id]) > 300 {
		p.logs[id] = p.logs[id][len(p.logs[id])-300:]
	}
	p.mu.Unlock()
	if onLog != nil {
		onLog(entry)
	}
}

func (p *Provider) currentAccessToken(ctx context.Context) string {
	_, ts, _, err := p.apiClient(ctx)
	if err != nil || ts == nil {
		return ""
	}
	tok, err := ts.Token()
	if err != nil || tok == nil {
		return ""
	}
	return tok.AccessToken
}

func (p *Provider) CreateRuntime(ctx context.Context, req provider.CreateRuntimeRequest, onLog func(provider.BootLogEntry)) (*provider.Runtime, error) {
	specs, err := p.ListSpecs(ctx)
	if err != nil {
		return nil, fmt.Errorf("fetch eligible Colab specs: %w", err)
	}
	var chosen *provider.RuntimeSpec
	for i := range specs {
		if specs[i].ID == req.SpecID {
			chosen = &specs[i]
			break
		}
	}
	if chosen == nil && len(specs) > 0 {
		chosen = &specs[0]
	}
	if chosen == nil {
		return nil, errors.New("no eligible Colab runtime specs returned for this account")
	}

	runtimeID := fmt.Sprintf("blaco-%s", uuid.NewString()[:8])
	p.appendLog(runtimeID, "info", fmt.Sprintf("Allocating Colab runtime %s (%s)...", runtimeID, chosen.Label), onLog)

	shape := "STANDARD"
	if req.HighMem || chosen.HighMem {
		shape = "HIGHMEM"
	}
	body := map[string]any{
		"variant":     chosen.Variant,
		"accelerator": chosen.Accelerator,
		"shape":       shape,
	}
	var op struct {
		Name     string          `json:"name"`
		Done     bool            `json:"done"`
		Response json.RawMessage `json:"response"`
		Error    *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}

	path := fmt.Sprintf("/v1beta/runtimes?runtimeId=%s&requestId=%s", url.QueryEscape(runtimeID), uuid.NewString())
	if err := p.doColabJSON(ctx, http.MethodPost, path, body, &op); err != nil {
		return nil, err
	}

	// Poll long-running operation until ready.
	for !op.Done {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(1500 * time.Millisecond):
			if err := p.doColabJSON(ctx, http.MethodGet, "/v1/"+strings.TrimPrefix(op.Name, "/"), nil, &op); err != nil {
				return nil, err
			}
		}
	}
	if op.Error != nil {
		return nil, fmt.Errorf("colab create runtime error (%d): %s", op.Error.Code, op.Error.Message)
	}

	var ar apiRuntime
	if err := p.doColabJSON(ctx, http.MethodGet, "/v1beta/runtimes/"+url.PathEscape(runtimeID), nil, &ar); err != nil {
		return nil, err
	}
	if ar.ConnectionInfo == nil || ar.ConnectionInfo.URL == "" {
		return nil, errors.New("Colab runtime provisioned without connectionInfo")
	}

	now := time.Now()
	sess := &runtimeSession{
		Runtime: provider.Runtime{
			ID:               runtimeID,
			Name:             firstNonEmpty(req.Name, "Blaco "+chosen.Accelerator),
			SpecID:           chosen.ID,
			Accelerator:      chosen.Accelerator,
			HighMem:          req.HighMem || chosen.HighMem,
			State:            "booting",
			ComfyReady:       false,
			ComfyProxyPath:   fmt.Sprintf("/api/v1/runtimes/%s/comfy-ui/", runtimeID),
			GPUName:          chosen.Label,
			VRAMTotalMB:      chosen.VRAMGB * 1024,
			RAMTotalMB:       chosen.RAMGB * 1024,
			CreatedAt:        now.Unix(),
			LastActiveAt:     now.Unix(),
			IdleTimeoutSec:   p.idleTimeoutSec(),
			IdleRemainingSec: p.idleTimeoutSec(),
			Mode:             "colab",
		},
		JupyterURL: strings.TrimRight(ar.ConnectionInfo.URL, "/"),
		ProxyToken: ar.ConnectionInfo.Token,
		ComfyBase:  strings.TrimRight(ar.ConnectionInfo.URL, "/") + "/proxy/8188",
		LastActive: now,
	}

	p.mu.Lock()
	p.sessions[runtimeID] = sess
	p.mu.Unlock()

	// Upload embedded headless bootstrap & idle_guard scripts via Jupyter Server API.
	p.appendLog(runtimeID, "info", "Uploading Blaco headless bootstrap & idle_guard scripts to runtime...", onLog)
	if err := p.uploadJupyterFile(ctx, sess, "blaco_idle_guard.py", colabscripts.IdleGuardPy); err != nil {
		p.appendLog(runtimeID, "warn", "Failed to upload idle_guard.py: "+err.Error(), onLog)
	}
	if err := p.uploadJupyterFile(ctx, sess, "blaco_bootstrap.py", colabscripts.BootstrapPy); err != nil {
		return nil, fmt.Errorf("upload bootstrap.py: %w", err)
	}

	driveRootName := p.store.GetSettingOr("drive_root_folder", "Blaco")
	driveRoot := "/content/drive/MyDrive/" + driveRootName
	idleMin := p.idleTimeoutSec() / 60
	tunnelMode := p.store.GetSettingOr("tunnel_mode", "jupyter_proxy")
	accessToken := p.currentAccessToken(ctx)

	launchSnippet := fmt.Sprintf(`import os, subprocess
env = os.environ.copy()
env["BLACO_DRIVE_ROOT_NAME"] = %q
env["BLACO_DRIVE_ROOT"] = %q
env["BLACO_IDLE_TIMEOUT_MIN"] = %q
env["BLACO_TUNNEL_MODE"] = %q
env["BLACO_DRIVE_ACCESS_TOKEN"] = %q
subprocess.Popen(["python3", "/content/blaco_bootstrap.py"], env=env, stdout=open("/tmp/blaco_comfy.log", "w"), stderr=subprocess.STDOUT)
print("BLACO_BOOTSTRAP_STARTED")`, driveRootName, driveRoot, strconv.Itoa(idleMin), tunnelMode, accessToken)

	p.appendLog(runtimeID, "info", "Starting ComfyUI headless bootstrap via Jupyter kernel...", onLog)
	if err := p.execJupyterCode(ctx, sess, launchSnippet, func(line string) {
		if strings.HasPrefix(line, "BLACO_TUNNEL_URL=") {
			u := strings.TrimSpace(strings.TrimPrefix(line, "BLACO_TUNNEL_URL="))
			if u != "" {
				p.mu.Lock()
				sess.ComfyBase = strings.TrimRight(u, "/")
				sess.UseTunnel = true
				p.mu.Unlock()
				p.appendLog(runtimeID, "ok", "Connected ComfyUI via cloudflared tunnel.", onLog)
				return
			}
		}
		p.appendLog(runtimeID, "info", line, onLog)
	}); err != nil {
		return nil, fmt.Errorf("execute bootstrap: %w", err)
	}

	// Poll /system_stats until ComfyUI responds (up to 3 minutes; exits immediately in tests/warm runs).
	p.appendLog(runtimeID, "info", "Waiting for ComfyUI API (:8188) readiness...", onLog)
	deadline := time.Now().Add(3 * time.Minute)
	for time.Now().Before(deadline) {
		if stats, err := p.fetchComfyStats(ctx, sess); err == nil {
			p.mu.Lock()
			sess.Runtime.State = "ready"
			sess.Runtime.ComfyReady = true
			if stats.GPUName != "" {
				sess.Runtime.GPUName = stats.GPUName
			}
			if stats.VRAMTotalMB > 0 {
				sess.Runtime.VRAMTotalMB = stats.VRAMTotalMB
				sess.Runtime.VRAMUsedMB = stats.VRAMUsedMB
			}
			if stats.RAMTotalMB > 0 {
				sess.Runtime.RAMTotalMB = stats.RAMTotalMB
				sess.Runtime.RAMUsedMB = stats.RAMUsedMB
			}
			sess.LastActive = time.Now()
			sess.Runtime.LastActiveAt = sess.LastActive.Unix()
			out := sess.Runtime
			p.mu.Unlock()
			p.appendLog(runtimeID, "ok", fmt.Sprintf("ComfyUI ready (%s).", out.GPUName), onLog)
			return &out, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}

	p.mu.Lock()
	sess.Runtime.State = "ready"
	out := sess.Runtime
	p.mu.Unlock()
	p.appendLog(runtimeID, "warn", "ComfyUI is still installing dependencies in background; check logs shortly.", onLog)
	return &out, nil
}

type comfyTelemetry struct {
	GPUName     string
	VRAMTotalMB int
	VRAMUsedMB  int
	RAMTotalMB  int
	RAMUsedMB   int
}

func (p *Provider) fetchComfyStats(ctx context.Context, sess *runtimeSession) (*comfyTelemetry, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sess.ComfyBase+"/system_stats", nil)
	if err != nil {
		return nil, err
	}
	if !sess.UseTunnel && sess.ProxyToken != "" {
		req.Header.Set("X-Colab-Runtime-Proxy-Token", sess.ProxyToken)
	}
	c := &http.Client{Timeout: 4 * time.Second}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("system_stats HTTP %d", resp.StatusCode)
	}

	var payload struct {
		System struct {
			RAMTotal int64 `json:"ram_total"`
			RAMFree  int64 `json:"ram_free"`
		} `json:"system"`
		Devices []struct {
			Name      string `json:"name"`
			VRAMTotal int64  `json:"vram_total"`
			VRAMFree  int64  `json:"vram_free"`
		} `json:"devices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return &comfyTelemetry{}, nil
	}

	tel := &comfyTelemetry{}
	if payload.System.RAMTotal > 0 {
		tel.RAMTotalMB = int(payload.System.RAMTotal / (1024 * 1024))
		tel.RAMUsedMB = int((payload.System.RAMTotal - payload.System.RAMFree) / (1024 * 1024))
	}
	if len(payload.Devices) > 0 {
		d := payload.Devices[0]
		tel.GPUName = d.Name
		if d.VRAMTotal > 0 {
			tel.VRAMTotalMB = int(d.VRAMTotal / (1024 * 1024))
			tel.VRAMUsedMB = int((d.VRAMTotal - d.VRAMFree) / (1024 * 1024))
		}
	}
	return tel, nil
}

func (p *Provider) uploadJupyterFile(ctx context.Context, sess *runtimeSession, path, content string) error {
	payload := map[string]any{
		"type":    "file",
		"format":  "base64",
		"content": base64.StdEncoding.EncodeToString([]byte(content)),
	}
	b, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, sess.JupyterURL+"/api/contents/"+url.PathEscape(path), bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Colab-Runtime-Proxy-Token", sess.ProxyToken)
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("jupyter contents PUT (%d): %s", resp.StatusCode, string(raw))
	}
	return nil
}

func (p *Provider) execJupyterCode(ctx context.Context, sess *runtimeSession, code string, onLine func(string)) error {
	kReq, err := http.NewRequestWithContext(ctx, http.MethodPost, sess.JupyterURL+"/api/kernels", bytes.NewReader([]byte(`{"name":"python3"}`)))
	if err != nil {
		return err
	}
	kReq.Header.Set("Content-Type", "application/json")
	kReq.Header.Set("X-Colab-Runtime-Proxy-Token", sess.ProxyToken)
	kResp, err := p.httpClient.Do(kReq)
	if err != nil {
		return err
	}
	defer kResp.Body.Close()
	if kResp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(kResp.Body, 2048))
		return fmt.Errorf("start jupyter kernel (%d): %s", kResp.StatusCode, string(raw))
	}
	var kernel struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(kResp.Body).Decode(&kernel); err != nil {
		return err
	}

	wsURL := httpToWS(sess.JupyterURL) + fmt.Sprintf("/api/kernels/%s/channels", url.PathEscape(kernel.ID))
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{
			"X-Colab-Runtime-Proxy-Token": []string{sess.ProxyToken},
		},
	})
	if err != nil {
		return fmt.Errorf("dial jupyter kernel ws: %w", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "done")

	msgID := uuid.NewString()
	execMsg := map[string]any{
		"header": map[string]any{
			"msg_id":   msgID,
			"username": "blaco",
			"session":  uuid.NewString(),
			"msg_type": "execute_request",
			"version":  "5.3",
		},
		"parent_header": map[string]any{},
		"metadata":      map[string]any{},
		"content": map[string]any{
			"code":          code,
			"silent":        false,
			"store_history": false,
		},
		"channel": "shell",
	}
	b, _ := json.Marshal(execMsg)
	if err := conn.Write(ctx, websocket.MessageText, b); err != nil {
		return err
	}

	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		var env struct {
			MsgType      string `json:"msg_type"`
			ParentHeader struct {
				MsgID string `json:"msg_id"`
			} `json:"parent_header"`
			Content map[string]any `json:"content"`
		}
		if err := json.Unmarshal(data, &env); err != nil || env.ParentHeader.MsgID != msgID {
			continue
		}
		switch env.MsgType {
		case "stream":
			if txt, ok := env.Content["text"].(string); ok && onLine != nil {
				for _, ln := range strings.Split(strings.TrimSpace(txt), "\n") {
					if ln != "" {
						onLine(ln)
					}
				}
			}
		case "error":
			return fmt.Errorf("remote python error: %v", env.Content["evalue"])
		case "execute_reply":
			return nil
		}
	}
}

func (p *Provider) DeleteRuntime(ctx context.Context, id string) error {
	err := p.doColabJSON(ctx, http.MethodDelete, fmt.Sprintf("/v1beta/runtimes/%s?allowMissing=true", url.PathEscape(id)), nil, nil)
	p.mu.Lock()
	delete(p.sessions, id)
	p.mu.Unlock()
	p.appendLog(id, "ok", "Colab runtime deleted via v1beta/runtimes.delete.", nil)
	return err
}

func (p *Provider) RuntimeLogs(id string) []provider.BootLogEntry {
	p.mu.RLock()
	defer p.mu.RUnlock()
	src := p.logs[id]
	out := make([]provider.BootLogEntry, len(src))
	copy(out, src)
	return out
}

func (p *Provider) TouchRuntime(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if s, ok := p.sessions[id]; ok {
		s.LastActive = time.Now()
		s.Runtime.LastActiveAt = s.LastActive.Unix()
	}
}

// ExecutePrompt submits a workflow to ComfyUI and streams live node & step progress via
// ComfyUI's /ws endpoint (falling back gracefully to /history polling if WS is blocked).
func (p *Provider) ExecutePrompt(ctx context.Context, runtimeID, jobID, workflowJSON string, _ map[string]any, onProgress func(provider.PromptUpdate)) ([]string, error) {
	p.mu.RLock()
	sess, ok := p.sessions[runtimeID]
	p.mu.RUnlock()
	if !ok {
		return nil, errors.New("runtime not found")
	}

	var graph map[string]struct {
		ClassType string `json:"class_type"`
	}
	_ = json.Unmarshal([]byte(workflowJSON), &graph)

	// Open ComfyUI WebSocket BEFORE posting /prompt so we never miss early node events.
	wsURL := fmt.Sprintf("%s/ws?clientId=%s", httpToWS(sess.ComfyBase), url.QueryEscape(jobID))
	var wsHeader http.Header
	if !sess.UseTunnel && sess.ProxyToken != "" {
		wsHeader = http.Header{"X-Colab-Runtime-Proxy-Token": []string{sess.ProxyToken}}
	}
	wsConn, _, wsErr := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: wsHeader})
	if wsConn != nil {
		defer wsConn.Close(websocket.StatusNormalClosure, "done")
	}

	var rawGraph any
	if err := json.Unmarshal([]byte(workflowJSON), &rawGraph); err != nil {
		return nil, err
	}
	payload, _ := json.Marshal(map[string]any{
		"prompt":    rawGraph,
		"client_id": jobID,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sess.ComfyBase+"/prompt", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if !sess.UseTunnel && sess.ProxyToken != "" {
		req.Header.Set("X-Colab-Runtime-Proxy-Token", sess.ProxyToken)
	}

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("submit comfy prompt: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("comfy /prompt error (%d): %s", resp.StatusCode, string(raw))
	}
	var queued struct {
		PromptID string `json:"prompt_id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&queued); err != nil {
		return nil, err
	}

	// Stream live step progress via WebSocket when connected.
	if wsErr == nil && wsConn != nil {
		currentNodeName := "Running"
		for {
			msgType, data, err := wsConn.Read(ctx)
			if err != nil {
				if ctx.Err() != nil {
					_ = p.Interrupt(context.Background(), runtimeID)
					return nil, ctx.Err()
				}
				break // Fall through to /history check if WS closes early.
			}
			if msgType != websocket.MessageText {
				continue
			}
			var ev struct {
				Type string `json:"type"`
				Data struct {
					PromptID string  `json:"prompt_id"`
					Node     *string `json:"node"`
					Value    int     `json:"value"`
					Max      int     `json:"max"`
					Message  string  `json:"exception_message"`
				} `json:"data"`
			}
			if err := json.Unmarshal(data, &ev); err != nil {
				continue
			}
			if ev.Data.PromptID != "" && ev.Data.PromptID != queued.PromptID {
				continue
			}
			p.TouchRuntime(runtimeID)

			switch ev.Type {
			case "executing":
				if ev.Data.Node == nil {
					// Execution finished cleanly.
					urls, err := p.fetchHistoryOutputs(ctx, sess, runtimeID, queued.PromptID)
					if err != nil {
						return nil, err
					}
					if onProgress != nil {
						onProgress(provider.PromptUpdate{Progress: 100, CurrentNode: "Saved to Drive", Outputs: urls})
					}
					return urls, nil
				}
				nodeID := *ev.Data.Node
				if n, exists := graph[nodeID]; exists && n.ClassType != "" {
					currentNodeName = n.ClassType
				} else {
					currentNodeName = "Node " + nodeID
				}
				if onProgress != nil {
					onProgress(provider.PromptUpdate{Progress: 15, CurrentNode: currentNodeName})
				}

			case "progress":
				if ev.Data.Max > 0 && onProgress != nil {
					pct := 15 + int(float64(ev.Data.Value)/float64(ev.Data.Max)*80.0)
					if pct > 98 {
						pct = 98
					}
					onProgress(provider.PromptUpdate{
						Progress:    pct,
						CurrentNode: fmt.Sprintf("%s (%d/%d)", currentNodeName, ev.Data.Value, ev.Data.Max),
					})
				}

			case "execution_error":
				msg := ev.Data.Message
				if msg == "" {
					msg = "ComfyUI execution error"
				}
				return nil, errors.New(msg)
			}
		}
	}

	// Resilient /history fallback loop.
	for {
		urls, done, err := p.tryFetchHistoryOutputs(ctx, sess, runtimeID, queued.PromptID)
		if err != nil {
			return nil, err
		}
		if done {
			if onProgress != nil {
				onProgress(provider.PromptUpdate{Progress: 100, CurrentNode: "Saved to Drive", Outputs: urls})
			}
			return urls, nil
		}
		select {
		case <-ctx.Done():
			_ = p.Interrupt(context.Background(), runtimeID)
			return nil, ctx.Err()
		case <-time.After(1500 * time.Millisecond):
			p.TouchRuntime(runtimeID)
			if onProgress != nil {
				onProgress(provider.PromptUpdate{Progress: 50, CurrentNode: "Running on Colab GPU"})
			}
		}
	}
}

func (p *Provider) fetchHistoryOutputs(ctx context.Context, sess *runtimeSession, runtimeID, promptID string) ([]string, error) {
	urls, _, err := p.tryFetchHistoryOutputs(ctx, sess, runtimeID, promptID)
	return urls, err
}

func (p *Provider) tryFetchHistoryOutputs(ctx context.Context, sess *runtimeSession, runtimeID, promptID string) ([]string, bool, error) {
	hReq, err := http.NewRequestWithContext(ctx, http.MethodGet, sess.ComfyBase+"/history/"+url.PathEscape(promptID), nil)
	if err != nil {
		return nil, false, err
	}
	if !sess.UseTunnel && sess.ProxyToken != "" {
		hReq.Header.Set("X-Colab-Runtime-Proxy-Token", sess.ProxyToken)
	}
	hResp, err := p.httpClient.Do(hReq)
	if err != nil {
		return nil, false, nil
	}
	defer hResp.Body.Close()

	var hist map[string]struct {
		Outputs map[string]struct {
			Images []struct {
				Filename  string `json:"filename"`
				Subfolder string `json:"subfolder"`
				Type      string `json:"type"`
			} `json:"images"`
		} `json:"outputs"`
	}
	if err := json.NewDecoder(hResp.Body).Decode(&hist); err != nil {
		return nil, false, nil
	}

	entry, done := hist[promptID]
	if !done {
		return nil, false, nil
	}
	var urls []string
	for _, nodeOut := range entry.Outputs {
		for _, img := range nodeOut.Images {
			urls = append(urls, fmt.Sprintf("/api/v1/runtimes/%s/comfy-ui/view?filename=%s&subfolder=%s&type=%s",
				url.PathEscape(runtimeID), url.QueryEscape(img.Filename), url.QueryEscape(img.Subfolder), url.QueryEscape(img.Type)))
		}
	}
	return urls, true, nil
}

func (p *Provider) Interrupt(ctx context.Context, runtimeID string) error {
	p.mu.RLock()
	sess, ok := p.sessions[runtimeID]
	p.mu.RUnlock()
	if !ok {
		return errors.New("runtime not found")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sess.ComfyBase+"/interrupt", nil)
	if err != nil {
		return err
	}
	if !sess.UseTunnel && sess.ProxyToken != "" {
		req.Header.Set("X-Colab-Runtime-Proxy-Token", sess.ProxyToken)
	}
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	return nil
}

func (p *Provider) FreeMemory(ctx context.Context, runtimeID string) error {
	p.mu.RLock()
	sess, ok := p.sessions[runtimeID]
	p.mu.RUnlock()
	if !ok {
		return errors.New("runtime not found")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sess.ComfyBase+"/free", bytes.NewReader([]byte(`{"unload_models":true,"free_memory":true}`)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if !sess.UseTunnel && sess.ProxyToken != "" {
		req.Header.Set("X-Colab-Runtime-Proxy-Token", sess.ProxyToken)
	}
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	return nil
}

func (p *Provider) ProxyComfyUI(w http.ResponseWriter, r *http.Request, runtimeID, subPath string) {
	p.mu.RLock()
	sess, ok := p.sessions[runtimeID]
	p.mu.RUnlock()
	if !ok {
		http.Error(w, "runtime not found", http.StatusNotFound)
		return
	}
	target, err := url.Parse(sess.ComfyBase)
	if err != nil {
		http.Error(w, "invalid comfy target", http.StatusBadGateway)
		return
	}
	rp := httputil.NewSingleHostReverseProxy(target)
	origDirector := rp.Director
	rp.Director = func(req *http.Request) {
		origDirector(req)
		req.URL.Path = strings.TrimRight(target.Path, "/") + "/" + strings.TrimLeft(subPath, "/")
		req.Host = target.Host
		if !sess.UseTunnel && sess.ProxyToken != "" {
			req.Header.Set("X-Colab-Runtime-Proxy-Token", sess.ProxyToken)
		}
	}
	rp.ServeHTTP(w, r)
}

func (p *Provider) RunCPUPrep(ctx context.Context, req provider.CPUPrepRequest, onLog func(provider.BootLogEntry)) (*provider.DriveFile, error) {
	rt, err := p.CreateRuntime(ctx, provider.CreateRuntimeRequest{SpecID: "default-cpu", Name: "Blaco CPU Prep"}, onLog)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = p.DeleteRuntime(context.Background(), rt.ID)
	}()

	p.mu.RLock()
	sess := p.sessions[rt.ID]
	p.mu.RUnlock()
	if sess == nil {
		return nil, errors.New("cpu prep session missing")
	}

	if err := p.uploadJupyterFile(ctx, sess, "blaco_cpu_prep.py", colabscripts.CPUPrepPy); err != nil {
		return nil, err
	}
	driveRootName := p.store.GetSettingOr("drive_root_folder", "Blaco")
	driveRoot := "/content/drive/MyDrive/" + driveRootName
	accessToken := p.currentAccessToken(ctx)

	code := fmt.Sprintf(`import os, subprocess
env = os.environ.copy()
env["BLACO_DRIVE_ROOT_NAME"] = %q
env["BLACO_DRIVE_ROOT"] = %q
env["BLACO_DRIVE_ACCESS_TOKEN"] = %q
env["HF_TOKEN"] = %q
subprocess.run(["python3", "/content/blaco_cpu_prep.py", %q, %q, %q], env=env, check=True)`,
		driveRootName, driveRoot, accessToken, req.HFToken, req.URL, req.Subdir, req.Filename)

	if err := p.execJupyterCode(ctx, sess, code, func(line string) {
		if onLog != nil {
			onLog(provider.BootLogEntry{Timestamp: time.Now().Unix(), Level: "info", Message: line})
		}
	}); err != nil {
		return nil, err
	}

	return &provider.DriveFile{
		ID:         req.Filename,
		Name:       req.Filename,
		Category:   "models",
		Subdir:     req.Subdir,
		ModifiedAt: time.Now().Unix(),
	}, nil
}

func (p *Provider) ListDriveFiles(ctx context.Context, category string) ([]provider.DriveFile, error) {
	_, ts, _, err := p.apiClient(ctx)
	if err != nil {
		return nil, err
	}
	return p.drive.ListFiles(ctx, ts, category)
}

func (p *Provider) UploadDriveFile(ctx context.Context, category, subdir, filename, mimeType string, r io.Reader) (*provider.DriveFile, error) {
	_, ts, _, err := p.apiClient(ctx)
	if err != nil {
		return nil, err
	}
	return p.drive.UploadFile(ctx, ts, category, subdir, filename, mimeType, r)
}

func (p *Provider) OpenDriveFile(ctx context.Context, fileID string) (io.ReadCloser, string, string, error) {
	_, ts, _, err := p.apiClient(ctx)
	if err != nil {
		return nil, "", "", err
	}
	return p.drive.OpenFile(ctx, ts, fileID)
}

func (p *Provider) DeleteDriveFile(ctx context.Context, fileID string) error {
	_, ts, _, err := p.apiClient(ctx)
	if err != nil {
		return err
	}
	return p.drive.DeleteFile(ctx, ts, fileID)
}

func httpToWS(u string) string {
	if strings.HasPrefix(u, "https://") {
		return "wss://" + strings.TrimPrefix(u, "https://")
	}
	if strings.HasPrefix(u, "http://") {
		return "ws://" + strings.TrimPrefix(u, "http://")
	}
	return u
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}
