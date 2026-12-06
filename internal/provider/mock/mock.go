package mock

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/zhenyueyue/Blaco/internal/provider"
	"github.com/zhenyueyue/Blaco/internal/store"
)

// Provider simulates Google Colab, ComfyUI, and Google Drive completely offline
// so open-source users can test the full lifecycle at zero GPU cost.
type Provider struct {
	store     *store.Store
	driveRoot string

	mu         sync.RWMutex
	runtimes   map[string]*provider.Runtime
	logs       map[string][]provider.BootLogEntry
	cancels    map[string]context.CancelFunc
	lastActive map[string]time.Time
}

func New(st *store.Store, dataDir string) *Provider {
	driveRoot := filepath.Join(dataDir, "mock_drive")
	p := &Provider{
		store:      st,
		driveRoot:  driveRoot,
		runtimes:   make(map[string]*provider.Runtime),
		logs:       make(map[string][]provider.BootLogEntry),
		cancels:    make(map[string]context.CancelFunc),
		lastActive: make(map[string]time.Time),
	}
	p.seedMockDrive()
	return p
}

func (p *Provider) seedMockDrive() {
	for _, rel := range []string{
		"models/checkpoints",
		"models/loras",
		"models/unet",
		"models/vae",
		"models/controlnet",
		"input",
		"output",
		"workflows",
	} {
		_ = os.MkdirAll(filepath.Join(p.driveRoot, rel), 0o755)
	}

	// Seed tiny placeholder metadata files representing cached Drive models.
	samples := []struct {
		rel  string
		size string
	}{
		{"models/checkpoints/sd_xl_base_1.0.safetensors", "mock-checkpoint-sdxl-1.0"},
		{"models/unet/flux1-schnell-fp8.safetensors", "mock-unet-flux-schnell-fp8"},
		{"models/loras/detail_tweaker_xl.safetensors", "mock-lora-detail-tweaker"},
		{"models/vae/sdxl_vae.safetensors", "mock-vae-sdxl"},
	}
	for _, s := range samples {
		full := filepath.Join(p.driveRoot, s.rel)
		if _, err := os.Stat(full); os.IsNotExist(err) {
			_ = os.WriteFile(full, []byte(s.size), 0o644)
		}
	}

	// Seed one sample reference PNG in input/ so Image-to-Image works immediately.
	sampleImg := filepath.Join(p.driveRoot, "input", "sample_reference.png")
	if _, err := os.Stat(sampleImg); os.IsNotExist(err) {
		_ = writeProceduralPNG(sampleImg, "coastal sunrise greenhouse reference", 512, 512)
	}
}

func (p *Provider) Name() string { return "mock" }

func (p *Provider) currentTier() string {
	return p.store.GetSettingOr("mock_tier", "pro")
}

func (p *Provider) idleTimeoutSec() int {
	mins, err := strconv.Atoi(p.store.GetSettingOr("idle_timeout_minutes", "15"))
	if err != nil || mins < 1 {
		mins = 15
	}
	return mins * 60
}

func tierDisplay(tier string) (string, string) {
	switch tier {
	case "free":
		return "Colab Free (Demo)", "Free tier has limited GPU availability and no background execution; upgrade to Pro/Pay-As-You-Go for reliable ComfyUI sessions."
	case "pro":
		return "Colab Pro (Demo)", ""
	case "pro_plus":
		return "Colab Pro+ (Demo)", ""
	case "ai_ultra":
		return "Google AI Ultra (Demo)", ""
	default:
		return "Colab Pro (Demo)", ""
	}
}

func (p *Provider) AccountStatus(_ context.Context) (*provider.AccountStatus, error) {
	tier := p.currentTier()
	label, warn := tierDisplay(tier)
	return &provider.AccountStatus{
		Mode:         "mock",
		Connected:    true,
		Email:        "demo@blaco.local",
		Name:         "Offline Demo Mode",
		Tier:         tier,
		TierLabel:    label,
		QuotaProject: "demo-offline-project",
		Warning:      warn,
	}, nil
}

func (p *Provider) ListSpecs(_ context.Context) ([]provider.RuntimeSpec, error) {
	tier := p.currentTier()
	isPaid := tier != "free"
	isHighTier := tier == "pro_plus" || tier == "ai_ultra"
	isUltra := tier == "ai_ultra"

	return []provider.RuntimeSpec{
		{
			ID:           "cpu-standard",
			Label:        "CPU Standard (Prep)",
			Variant:      "DEFAULT",
			Accelerator:  "CPU",
			HighMem:      false,
			VRAMGB:       0,
			RAMGB:        12,
			Eligible:     true,
			EstCUPerHour: 0.08,
			Description:  "Ultra-low CU runtime ideal for downloading large models to Google Drive.",
		},
		{
			ID:           "gpu-t4",
			Label:        "NVIDIA T4 · 16GB VRAM",
			Variant:      "GPU",
			Accelerator:  "T4",
			HighMem:      false,
			VRAMGB:       16,
			RAMGB:        15,
			Eligible:     true,
			EstCUPerHour: 1.96,
			Description:  "Best value for SDXL / SD1.5 with Blaco --lowvram mode.",
		},
		{
			ID:           "gpu-l4",
			Label:        "NVIDIA L4 · 24GB VRAM",
			Variant:      "GPU",
			Accelerator:  "L4",
			HighMem:      false,
			VRAMGB:       24,
			RAMGB:        53,
			Eligible:     isPaid,
			EstCUPerHour: 4.82,
			Description:  "Sweet spot for Flux FP8, SDXL batches, and lightweight video models.",
		},
		{
			ID:           "gpu-a100",
			Label:        "NVIDIA A100 · 40GB VRAM",
			Variant:      "GPU",
			Accelerator:  "A100",
			HighMem:      true,
			VRAMGB:       40,
			RAMGB:        83,
			Eligible:     isHighTier,
			EstCUPerHour: 11.77,
			Description:  "High-throughput generation and multi-LoRA Flux / Video pipelines.",
		},
		{
			ID:           "gpu-g4",
			Label:        "NVIDIA G4 · 96GB VRAM",
			Variant:      "GPU",
			Accelerator:  "G4",
			HighMem:      true,
			VRAMGB:       96,
			RAMGB:        167,
			Eligible:     isUltra,
			EstCUPerHour: 10.0,
			Description:  "Flagship 96GB workstation GPU available on Google AI Ultra.",
		},
	}, nil
}

func (p *Provider) ListRuntimes(_ context.Context) ([]provider.Runtime, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	timeout := p.idleTimeoutSec()
	now := time.Now()
	list := make([]provider.Runtime, 0, len(p.runtimes))
	for _, rt := range p.runtimes {
		cp := *rt
		cp.IdleTimeoutSec = timeout
		if la, ok := p.lastActive[cp.ID]; ok {
			rem := timeout - int(now.Sub(la).Seconds())
			if rem < 0 {
				rem = 0
			}
			cp.IdleRemainingSec = rem
		}
		list = append(list, cp)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].CreatedAt > list[j].CreatedAt })
	return list, nil
}

func (p *Provider) GetRuntime(_ context.Context, id string) (*provider.Runtime, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	rt, ok := p.runtimes[id]
	if !ok {
		return nil, errors.New("runtime not found")
	}
	cp := *rt
	timeout := p.idleTimeoutSec()
	cp.IdleTimeoutSec = timeout
	if la, ok := p.lastActive[id]; ok {
		rem := timeout - int(time.Since(la).Seconds())
		if rem < 0 {
			rem = 0
		}
		cp.IdleRemainingSec = rem
	}
	return &cp, nil
}

func (p *Provider) appendLog(id, level, msg string, onLog func(provider.BootLogEntry)) {
	entry := provider.BootLogEntry{
		Timestamp: time.Now().Unix(),
		Level:     level,
		Message:   msg,
	}
	p.mu.Lock()
	p.logs[id] = append(p.logs[id], entry)
	if len(p.logs[id]) > 200 {
		p.logs[id] = p.logs[id][len(p.logs[id])-200:]
	}
	p.mu.Unlock()
	if onLog != nil {
		onLog(entry)
	}
}

func (p *Provider) CreateRuntime(ctx context.Context, req provider.CreateRuntimeRequest, onLog func(provider.BootLogEntry)) (*provider.Runtime, error) {
	specs, _ := p.ListSpecs(ctx)
	var chosen *provider.RuntimeSpec
	for i := range specs {
		if specs[i].ID == req.SpecID {
			chosen = &specs[i]
			break
		}
	}
	if chosen == nil {
		chosen = &specs[1] // default T4
	}
	if !chosen.Eligible {
		return nil, fmt.Errorf("spec %s is not eligible for current account tier (%s)", chosen.Label, p.currentTier())
	}

	id := fmt.Sprintf("mock-%s-%d", strings.ToLower(chosen.Accelerator), time.Now().Unix()%100000)
	name := req.Name
	if name == "" {
		name = fmt.Sprintf("Blaco %s", chosen.Accelerator)
	}
	now := time.Now()
	rt := &provider.Runtime{
		ID:               id,
		Name:             name,
		SpecID:           chosen.ID,
		Accelerator:      chosen.Accelerator,
		HighMem:          req.HighMem || chosen.HighMem,
		State:            "booting",
		ComfyReady:       false,
		ComfyProxyPath:   fmt.Sprintf("/api/v1/runtimes/%s/comfy-ui/", id),
		GPUName:          chosen.Label,
		VRAMUsedMB:       320,
		VRAMTotalMB:      chosen.VRAMGB * 1024,
		RAMUsedMB:        1450,
		RAMTotalMB:       chosen.RAMGB * 1024,
		CreatedAt:        now.Unix(),
		LastActiveAt:     now.Unix(),
		IdleTimeoutSec:   p.idleTimeoutSec(),
		IdleRemainingSec: p.idleTimeoutSec(),
		Mode:             "mock",
	}

	p.mu.Lock()
	p.runtimes[id] = rt
	p.lastActive[id] = now
	p.mu.Unlock()

	steps := []struct {
		delay time.Duration
		level string
		msg   string
	}{
		{250 * time.Millisecond, "info", fmt.Sprintf("Requesting Colab runtime (%s) via v1beta/runtimes...", chosen.Label)},
		{400 * time.Millisecond, "info", "Runtime allocated; establishing authenticated Jupyter proxy channel..."},
		{450 * time.Millisecond, "info", "Mounting Google Drive at /content/drive/MyDrive/Blaco..."},
		{400 * time.Millisecond, "info", "Writing extra_model_paths.yaml (zero-copy Drive model linking)..."},
		{500 * time.Millisecond, "info", "Launching ComfyUI (:8188) with --lowvram --cache-lru 1 --preview-method latent2rgb"},
		{350 * time.Millisecond, "ok", "ComfyUI API ready & idle_guard failsafe active."},
	}

	for _, s := range steps {
		select {
		case <-ctx.Done():
			_ = p.DeleteRuntime(context.Background(), id)
			return nil, ctx.Err()
		case <-time.After(s.delay):
			p.appendLog(id, s.level, s.msg, onLog)
		}
	}

	p.mu.Lock()
	if cur, ok := p.runtimes[id]; ok {
		cur.State = "ready"
		cur.ComfyReady = true
		cur.VRAMUsedMB = 980
		cur.RAMUsedMB = 2640
		p.lastActive[id] = time.Now()
		cur.LastActiveAt = time.Now().Unix()
	}
	res := *p.runtimes[id]
	p.mu.Unlock()
	return &res, nil
}

func (p *Provider) DeleteRuntime(_ context.Context, id string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if cancel, ok := p.cancels[id]; ok {
		cancel()
		delete(p.cancels, id)
	}
	if _, ok := p.runtimes[id]; !ok {
		return nil
	}
	delete(p.runtimes, id)
	delete(p.lastActive, id)
	p.logs[id] = append(p.logs[id], provider.BootLogEntry{
		Timestamp: time.Now().Unix(),
		Level:     "ok",
		Message:   "Colab runtime unassigned and destroyed (CU billing stopped).",
	})
	return nil
}

func (p *Provider) RuntimeLogs(id string) []provider.BootLogEntry {
	p.mu.RLock()
	defer p.mu.RUnlock()
	entries := p.logs[id]
	out := make([]provider.BootLogEntry, len(entries))
	copy(out, entries)
	return out
}

func (p *Provider) TouchRuntime(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	p.lastActive[id] = now
	if rt, ok := p.runtimes[id]; ok {
		rt.LastActiveAt = now.Unix()
	}
}

func (p *Provider) ExecutePrompt(ctx context.Context, runtimeID, jobID, _ string, params map[string]any, onProgress func(provider.PromptUpdate)) ([]string, error) {
	p.mu.Lock()
	rt, ok := p.runtimes[runtimeID]
	if !ok {
		p.mu.Unlock()
		return nil, errors.New("runtime not found; please boot a Colab instance first")
	}
	if !rt.ComfyReady {
		p.mu.Unlock()
		return nil, errors.New("ComfyUI is still booting")
	}
	rt.State = "busy"
	rt.VRAMUsedMB = int(float64(rt.VRAMTotalMB) * 0.68)
	p.lastActive[runtimeID] = time.Now()
	runCtx, cancel := context.WithCancel(ctx)
	p.cancels[runtimeID] = cancel
	p.mu.Unlock()

	defer func() {
		p.mu.Lock()
		delete(p.cancels, runtimeID)
		if cur, exists := p.runtimes[runtimeID]; exists {
			cur.State = "ready"
			cur.VRAMUsedMB = 2150
			p.lastActive[runtimeID] = time.Now()
			cur.LastActiveAt = time.Now().Unix()
		}
		p.mu.Unlock()
	}()

	stages := []struct {
		pct  int
		node string
	}{
		{10, "CheckpointLoaderSimple"},
		{25, "CLIPTextEncode"},
		{45, "KSampler (Step 8/24)"},
		{65, "KSampler (Step 16/24)"},
		{85, "KSampler (Step 24/24)"},
		{95, "VAEDecode -> SaveImage (Google Drive)"},
	}

	for _, st := range stages {
		select {
		case <-runCtx.Done():
			return nil, errors.New("generation interrupted by user")
		case <-time.After(420 * time.Millisecond):
			p.TouchRuntime(runtimeID)
			if onProgress != nil {
				onProgress(provider.PromptUpdate{Progress: st.pct, CurrentNode: st.node})
			}
		}
	}

	// Render a crisp procedural PNG seeded by prompt + jobID into mock Drive output/.
	promptText := fmt.Sprintf("%v", params)
	width, height := 768, 768
	for k, v := range params {
		if strings.HasSuffix(k, ".width") {
			if f, ok := v.(float64); ok && f >= 256 && f <= 1536 {
				width = int(f)
			}
		}
		if strings.HasSuffix(k, ".height") {
			if f, ok := v.(float64); ok && f >= 256 && f <= 1536 {
				height = int(f)
			}
		}
	}
	// Cap mock render size so PNG generation stays instant and ultra-low RAM.
	if width > 768 {
		height = height * 768 / width
		width = 768
	}
	if height > 768 {
		width = width * 768 / height
		height = 768
	}

	filename := fmt.Sprintf("blaco_%s_%d.png", jobID[:min(8, len(jobID))], time.Now().Unix()%10000)
	fullPath := filepath.Join(p.driveRoot, "output", filename)
	if err := writeProceduralPNG(fullPath, promptText+jobID, width, height); err != nil {
		return nil, err
	}

	fileID := encodeMockID("output/" + filename)
	outURL := "/api/v1/drive/content/" + fileID
	if onProgress != nil {
		onProgress(provider.PromptUpdate{Progress: 100, CurrentNode: "Saved to Drive", Outputs: []string{outURL}})
	}
	return []string{outURL}, nil
}

func (p *Provider) Interrupt(_ context.Context, runtimeID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if cancel, ok := p.cancels[runtimeID]; ok {
		cancel()
	}
	return nil
}

func (p *Provider) FreeMemory(_ context.Context, runtimeID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	rt, ok := p.runtimes[runtimeID]
	if !ok {
		return errors.New("runtime not found")
	}
	rt.VRAMUsedMB = 410
	rt.RAMUsedMB = 1820
	p.logs[runtimeID] = append(p.logs[runtimeID], provider.BootLogEntry{
		Timestamp: time.Now().Unix(),
		Level:     "ok",
		Message:   "POST /free succeeded — ComfyUI unloaded cached models from VRAM/RAM.",
	})
	return nil
}

func (p *Provider) ProxyComfyUI(w http.ResponseWriter, _ *http.Request, runtimeID, _ string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = fmt.Fprintf(w, `<!doctype html><html><body style="font-family:system-ui;background:#141517;color:#f4f4f2;padding:40px;max-width:640px;margin:auto">
<h2>ComfyUI Native Proxy (Offline Demo Mode)</h2>
<p>Runtime <code>%s</code> is running in Blaco Offline Mock Mode. Once you connect a real Google account in <b>Settings</b>, this route securely reverse-proxies your live Colab ComfyUI <code>:8188</code> node editor without exposing public ports.</p>
</body></html>`, runtimeID)
}

func (p *Provider) RunCPUPrep(ctx context.Context, req provider.CPUPrepRequest, onLog func(provider.BootLogEntry)) (*provider.DriveFile, error) {
	subdir := strings.Trim(req.Subdir, "/")
	if subdir == "" {
		subdir = "checkpoints"
	}
	filename := filepath.Base(req.Filename)
	if filename == "" || filename == "." {
		filename = fmt.Sprintf("model_%d.safetensors", time.Now().Unix()%10000)
	}

	steps := []string{
		"Booting low-cost CPU Colab runtime (est. 0.08 CU/hr)...",
		"Mounting Google Drive at /content/drive/MyDrive/Blaco...",
		fmt.Sprintf("Downloading %s -> models/%s/%s (35%%)", req.URL, subdir, filename),
		fmt.Sprintf("Downloading %s -> models/%s/%s (80%%)", req.URL, subdir, filename),
		"Download verified and synced to Google Drive.",
		"Auto-destroying temporary CPU runtime (zero idle CU waste).",
	}
	for i, msg := range steps {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(320 * time.Millisecond):
			lvl := "info"
			if i >= len(steps)-2 {
				lvl = "ok"
			}
			if onLog != nil {
				onLog(provider.BootLogEntry{Timestamp: time.Now().Unix(), Level: lvl, Message: msg})
			}
		}
	}

	destDir := filepath.Join(p.driveRoot, "models", subdir)
	_ = os.MkdirAll(destDir, 0o755)
	dest := filepath.Join(destDir, filename)
	_ = os.WriteFile(dest, []byte("mock-downloaded-from:"+req.URL), 0o644)
	rel := filepath.ToSlash(filepath.Join("models", subdir, filename))
	id := encodeMockID(rel)
	return &provider.DriveFile{
		ID:         id,
		Name:       filename,
		Category:   "models",
		Subdir:     subdir,
		SizeBytes:  int64(len(req.URL) + 21),
		MimeType:   "application/octet-stream",
		ModifiedAt: time.Now().Unix(),
		ContentURL: "/api/v1/drive/content/" + id,
	}, nil
}

func encodeMockID(rel string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(rel))
}

func decodeMockID(id string) (string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(id)
	if err != nil {
		return "", err
	}
	clean := filepath.Clean(string(raw))
	if strings.HasPrefix(clean, "..") || filepath.IsAbs(clean) {
		return "", errors.New("invalid path")
	}
	return clean, nil
}

func (p *Provider) ListDriveFiles(_ context.Context, category string) ([]provider.DriveFile, error) {
	catDir := filepath.Join(p.driveRoot, filepath.Clean(category))
	var files []provider.DriveFile
	_ = filepath.WalkDir(catDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		relFromRoot, err := filepath.Rel(p.driveRoot, path)
		if err != nil {
			return nil
		}
		relFromCat, _ := filepath.Rel(catDir, path)
		subdir := filepath.ToSlash(filepath.Dir(relFromCat))
		if subdir == "." {
			subdir = ""
		}
		id := encodeMockID(filepath.ToSlash(relFromRoot))
		mt := mime.TypeByExtension(filepath.Ext(d.Name()))
		if mt == "" {
			mt = "application/octet-stream"
		}
		files = append(files, provider.DriveFile{
			ID:         id,
			Name:       d.Name(),
			Category:   category,
			Subdir:     subdir,
			SizeBytes:  info.Size(),
			MimeType:   mt,
			ModifiedAt: info.ModTime().Unix(),
			ContentURL: "/api/v1/drive/content/" + id,
		})
		return nil
	})
	sort.Slice(files, func(i, j int) bool { return files[i].ModifiedAt > files[j].ModifiedAt })
	return files, nil
}

func (p *Provider) UploadDriveFile(_ context.Context, category, subdir, filename, mimeType string, r io.Reader) (*provider.DriveFile, error) {
	safeName := filepath.Base(filename)
	if safeName == "" || safeName == "." {
		return nil, errors.New("invalid filename")
	}
	dir := filepath.Join(p.driveRoot, filepath.Clean(category))
	if subdir != "" {
		dir = filepath.Join(dir, filepath.Clean(subdir))
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	full := filepath.Join(dir, safeName)
	f, err := os.Create(full)
	if err != nil {
		return nil, err
	}
	n, err := io.Copy(f, r)
	_ = f.Close()
	if err != nil {
		return nil, err
	}
	rel, _ := filepath.Rel(p.driveRoot, full)
	id := encodeMockID(filepath.ToSlash(rel))
	if mimeType == "" {
		mimeType = mime.TypeByExtension(filepath.Ext(safeName))
	}
	return &provider.DriveFile{
		ID:         id,
		Name:       safeName,
		Category:   category,
		Subdir:     subdir,
		SizeBytes:  n,
		MimeType:   mimeType,
		ModifiedAt: time.Now().Unix(),
		ContentURL: "/api/v1/drive/content/" + id,
	}, nil
}

func (p *Provider) OpenDriveFile(_ context.Context, fileID string) (io.ReadCloser, string, string, error) {
	rel, err := decodeMockID(fileID)
	if err != nil {
		return nil, "", "", err
	}
	full := filepath.Join(p.driveRoot, rel)
	f, err := os.Open(full)
	if err != nil {
		return nil, "", "", err
	}
	mt := mime.TypeByExtension(filepath.Ext(full))
	if mt == "" {
		mt = "application/octet-stream"
	}
	return f, filepath.Base(full), mt, nil
}

func (p *Provider) DeleteDriveFile(_ context.Context, fileID string) error {
	rel, err := decodeMockID(fileID)
	if err != nil {
		return err
	}
	return os.Remove(filepath.Join(p.driveRoot, rel))
}

// writeProceduralPNG renders a rich, harmonious studio gradient & geometric composition
// seeded by the user's prompt so offline demo mode produces real, crisp PNG gallery outputs.
func writeProceduralPNG(path, seedText string, w, h int) error {
	sum := sha256.Sum256([]byte(seedText))
	h1 := float64(binary.BigEndian.Uint16(sum[0:2])) / 65535.0
	h2 := math.Mod(h1+0.14+float64(sum[2])/700.0, 1.0)
	h3 := math.Mod(h1+0.48, 1.0)

	c1 := hslToRGBA(h1, 0.42, 0.24)
	c2 := hslToRGBA(h2, 0.56, 0.54)
	c3 := hslToRGBA(h3, 0.45, 0.78)

	cx := float64(w) * (0.32 + float64(sum[3])/500.0)
	cy := float64(h) * (0.35 + float64(sum[4])/500.0)
	radius := float64(min(w, h)) * (0.28 + float64(sum[5])/1200.0)

	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		ty := float64(y) / float64(max(1, h-1))
		for x := 0; x < w; x++ {
			tx := float64(x) / float64(max(1, w-1))
			t := 0.55*tx + 0.45*ty
			r := lerp(float64(c1.R), float64(c2.R), t)
			g := lerp(float64(c1.G), float64(c2.G), t)
			b := lerp(float64(c1.B), float64(c2.B), t)

			dx := float64(x) - cx
			dy := float64(y) - cy
			dist := math.Sqrt(dx*dx + dy*dy)
			if dist < radius {
				glow := math.Pow(1.0-dist/radius, 1.4) * 0.72
				r = lerp(r, float64(c3.R), glow)
				g = lerp(g, float64(c3.G), glow)
				b = lerp(b, float64(c3.B), glow)
			}

			// Subtle architectural horizon band.
			wave := math.Sin(tx*6.28318+float64(sum[6])/40.0)*0.04 + 0.68
			if ty > wave {
				shade := math.Min((ty-wave)*2.4, 0.45)
				r *= (1.0 - shade)
				g *= (1.0 - shade)
				b *= (1.0 - shade)
			}

			img.SetRGBA(x, y, color.RGBA{
				R: uint8(clamp255(r)),
				G: uint8(clamp255(g)),
				B: uint8(clamp255(b)),
				A: 255,
			})
		}
	}

	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}

func lerp(a, b, t float64) float64 { return a + (b-a)*t }
func clamp255(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return v
}

func hslToRGBA(h, s, l float64) color.RGBA {
	var r, g, b float64
	if s == 0 {
		r, g, b = l, l, l
	} else {
		var q float64
		if l < 0.5 {
			q = l * (1 + s)
		} else {
			q = l + s - l*s
		}
		p := 2*l - q
		r = hue2rgb(p, q, h+1.0/3.0)
		g = hue2rgb(p, q, h)
		b = hue2rgb(p, q, h-1.0/3.0)
	}
	return color.RGBA{R: uint8(r * 255), G: uint8(g * 255), B: uint8(b * 255), A: 255}
}

func hue2rgb(p, q, t float64) float64 {
	if t < 0 {
		t += 1
	}
	if t > 1 {
		t -= 1
	}
	if t < 1.0/6.0 {
		return p + (q-p)*6*t
	}
	if t < 1.0/2.0 {
		return q
	}
	if t < 2.0/3.0 {
		return p + (q-p)*(2.0/3.0-t)*6
	}
	return p
}
