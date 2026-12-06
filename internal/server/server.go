package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/zhenyueyue/Blaco/internal/auth"
	"github.com/zhenyueyue/Blaco/internal/comfy"
	"github.com/zhenyueyue/Blaco/internal/config"
	"github.com/zhenyueyue/Blaco/internal/provider"
	"github.com/zhenyueyue/Blaco/internal/provider/colab"
	"github.com/zhenyueyue/Blaco/internal/provider/mock"
	"github.com/zhenyueyue/Blaco/internal/scheduler"
	"github.com/zhenyueyue/Blaco/internal/store"
)

func init() {
	// Ensure strict web MIME types on Windows machines whose registry overrides .js/.css.
	_ = mime.AddExtensionType(".js", "application/javascript; charset=utf-8")
	_ = mime.AddExtensionType(".mjs", "application/javascript; charset=utf-8")
	_ = mime.AddExtensionType(".css", "text/css; charset=utf-8")
	_ = mime.AddExtensionType(".svg", "image/svg+xml")
	_ = mime.AddExtensionType(".json", "application/json; charset=utf-8")
	_ = mime.AddExtensionType(".webmanifest", "application/manifest+json; charset=utf-8")
	_ = mime.AddExtensionType(".wasm", "application/wasm")
}

// Server wires Blaco's HTTP API, SSE stream, and embedded SPA frontend.
type Server struct {
	cfg       *config.Config
	store     *store.Store
	auth      *auth.Manager
	mockProv  *mock.Provider
	colabProv *colab.Provider
	sched     *scheduler.Service
	webFS     fs.FS
	startedAt time.Time
}

func New(cfg *config.Config, st *store.Store, webFS fs.FS) *Server {
	authMgr := auth.NewManager(cfg, st)
	mockP := mock.New(st, cfg.DataDir)
	colabP := colab.New(st, authMgr, st.GetSettingOr("drive_root_folder", cfg.DriveRootName))

	s := &Server{
		cfg:       cfg,
		store:     st,
		auth:      authMgr,
		mockProv:  mockP,
		colabProv: colabP,
		webFS:     webFS,
		startedAt: time.Now(),
	}
	s.sched = scheduler.New(st, s.activeProvider)
	return s
}

func (s *Server) StartBackground(ctx context.Context) {
	s.sched.Start(ctx)
}

func (s *Server) activeProvider() provider.Provider {
	if s.store.GetSettingOr("active_provider", "mock") == "colab" {
		return s.colabProv
	}
	return s.mockProv
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Public endpoints
	mux.HandleFunc("GET /api/v1/health", s.handleHealth)
	mux.HandleFunc("GET /api/v1/auth/status", s.handleAuthStatus)
	mux.HandleFunc("POST /api/v1/auth/setup", s.handleAuthSetup)
	mux.HandleFunc("POST /api/v1/auth/login", s.handleAuthLogin)
	mux.HandleFunc("POST /api/v1/auth/logout", s.handleAuthLogout)
	mux.HandleFunc("GET /api/v1/oauth/callback", s.handleOAuthCallback)

	// Authenticated API endpoints
	mux.HandleFunc("GET /api/v1/events", s.requireAuth(s.handleSSE))
	mux.HandleFunc("GET /api/v1/account", s.requireAuth(s.handleAccountStatus))
	mux.HandleFunc("GET /api/v1/accounts", s.requireAuth(s.handleListAccounts))
	mux.HandleFunc("POST /api/v1/accounts/{id}/activate", s.requireAuth(s.handleActivateAccount))
	mux.HandleFunc("DELETE /api/v1/accounts/{id}", s.requireAuth(s.handleDeleteAccount))
	mux.HandleFunc("POST /api/v1/oauth/config", s.requireAuth(s.handleSaveOAuthConfig))
	mux.HandleFunc("GET /api/v1/oauth/start", s.requireAuth(s.handleOAuthStart))

	mux.HandleFunc("GET /api/v1/settings", s.requireAuth(s.handleGetSettings))
	mux.HandleFunc("PUT /api/v1/settings", s.requireAuth(s.handleUpdateSettings))

	mux.HandleFunc("GET /api/v1/specs", s.requireAuth(s.handleListSpecs))
	mux.HandleFunc("GET /api/v1/runtimes", s.requireAuth(s.handleListRuntimes))
	mux.HandleFunc("POST /api/v1/runtimes", s.requireAuth(s.handleCreateRuntime))
	mux.HandleFunc("DELETE /api/v1/runtimes/{id}", s.requireAuth(s.handleDeleteRuntime))
	mux.HandleFunc("GET /api/v1/runtimes/{id}/logs", s.requireAuth(s.handleRuntimeLogs))
	mux.HandleFunc("POST /api/v1/runtimes/{id}/free", s.requireAuth(s.handleFreeMemory))
	mux.HandleFunc("POST /api/v1/runtimes/{id}/interrupt", s.requireAuth(s.handleInterrupt))
	mux.HandleFunc("/api/v1/runtimes/{id}/comfy-ui/{path...}", s.requireAuth(s.handleComfyProxy))
	mux.HandleFunc("POST /api/v1/prep/model", s.requireAuth(s.handleCPUPrep))

	mux.HandleFunc("GET /api/v1/workflows", s.requireAuth(s.handleListWorkflows))
	mux.HandleFunc("POST /api/v1/workflows", s.requireAuth(s.handleCreateWorkflow))
	mux.HandleFunc("DELETE /api/v1/workflows/{id}", s.requireAuth(s.handleDeleteWorkflow))

	mux.HandleFunc("GET /api/v1/jobs", s.requireAuth(s.handleListJobs))
	mux.HandleFunc("POST /api/v1/jobs", s.requireAuth(s.handleCreateJob))
	mux.HandleFunc("POST /api/v1/jobs/{id}/cancel", s.requireAuth(s.handleCancelJob))

	mux.HandleFunc("GET /api/v1/drive/files", s.requireAuth(s.handleListDriveFiles))
	mux.HandleFunc("POST /api/v1/drive/upload", s.requireAuth(s.handleUploadDriveFile))
	mux.HandleFunc("GET /api/v1/drive/content/{id}", s.requireAuth(s.handleDriveContent))
	mux.HandleFunc("DELETE /api/v1/drive/files/{id}", s.requireAuth(s.handleDeleteDriveFile))

	// Embedded React SPA
	mux.Handle("/", s.spaHandler())

	return securityHeaders(mux)
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.auth.IsAuthenticated(r) {
			writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		next(w, r)
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	writeJSON(w, http.StatusOK, map[string]any{
		"status":         "ok",
		"uptime_seconds": int(time.Since(s.startedAt).Seconds()),
		"provider":       s.activeProvider().Name(),
		"memory_mb":      fmt.Sprintf("%.1f", float64(ms.Alloc)/1024/1024),
		"sys_memory_mb":  fmt.Sprintf("%.1f", float64(ms.Sys)/1024/1024),
		"goroutines":     runtime.NumGoroutine(),
		"go_version":     runtime.Version(),
	})
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"setup_complete": s.auth.IsSetupComplete(),
		"authenticated":  s.auth.IsAuthenticated(r),
	})
}

func (s *Server) handleAuthSetup(w http.ResponseWriter, r *http.Request) {
	if s.auth.IsSetupComplete() {
		writeError(w, http.StatusConflict, "setup already completed")
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := s.auth.SetAdminPassword(req.Password); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.auth.IssueSessionCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	if !s.auth.IsSetupComplete() {
		writeError(w, http.StatusPreconditionRequired, "initial setup required")
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if !s.auth.VerifyAdminPassword(req.Password) {
		writeError(w, http.StatusUnauthorized, "incorrect password")
		return
	}
	s.auth.IssueSessionCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, _ *http.Request) {
	s.auth.ClearSessionCookie(w)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSSE(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	ch, unsub := s.sched.Subscribe()
	defer unsub()

	_, _ = fmt.Fprintf(w, "data: {\"type\":\"connected\"}\n\n")
	flusher.Flush()

	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			_, _ = fmt.Fprintf(w, ": ping\n\n")
			flusher.Flush()
		case msg := <-ch:
			_, _ = fmt.Fprintf(w, "data: %s\n\n", msg)
			flusher.Flush()
		}
	}
}

func (s *Server) handleAccountStatus(w http.ResponseWriter, r *http.Request) {
	st, err := s.activeProvider().AccountStatus(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleListAccounts(w http.ResponseWriter, _ *http.Request) {
	list, err := s.store.ListAccounts()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if list == nil {
		list = []store.Account{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": list})
}

func (s *Server) handleActivateAccount(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.ActivateAccount(id); err != nil {
		writeError(w, http.StatusNotFound, "account not found")
		return
	}
	_ = s.store.SetSetting("active_provider", "colab")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeleteAccount(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.DeleteAccount(id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSaveOAuthConfig(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ClientJSON   string `json:"client_json"`
		QuotaProject string `json:"quota_project"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	qp, err := s.auth.SaveGoogleOAuthClient([]byte(req.ClientJSON), req.QuotaProject)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "quota_project": qp})
}

func (s *Server) handleOAuthStart(w http.ResponseWriter, r *http.Request) {
	authURL, err := s.auth.StartGoogleOAuth(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"auth_url": authURL})
}

func (s *Server) handleOAuthCallback(w http.ResponseWriter, r *http.Request) {
	if _, err := s.auth.HandleGoogleCallback(r.Context(), r); err != nil {
		http.Error(w, "Google OAuth failed: "+err.Error(), http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, "/?tab=settings&oauth=connected", http.StatusFound)
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	idleMin, _ := strconv.Atoi(s.store.GetSettingOr("idle_timeout_minutes", "15"))
	writeJSON(w, http.StatusOK, map[string]any{
		"active_provider":      s.store.GetSettingOr("active_provider", "mock"),
		"idle_timeout_minutes": idleMin,
		"drive_root_folder":    s.store.GetSettingOr("drive_root_folder", s.cfg.DriveRootName),
		"google_quota_project": s.store.GetSettingOr("google_quota_project", ""),
		"oauth_callback_url":   s.auth.CallbackURL(r),
		"has_oauth_client":     s.auth.HasGoogleOAuthClient(),
		"mock_tier":            s.store.GetSettingOr("mock_tier", "pro"),
		"tunnel_mode":          s.store.GetSettingOr("tunnel_mode", "jupyter_proxy"),
		"memory_mb":            fmt.Sprintf("%.1f", float64(ms.Alloc)/1024/1024),
		"sys_memory_mb":        fmt.Sprintf("%.1f", float64(ms.Sys)/1024/1024),
	})
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ActiveProvider     *string `json:"active_provider"`
		IdleTimeoutMinutes *int    `json:"idle_timeout_minutes"`
		DriveRootFolder    *string `json:"drive_root_folder"`
		GoogleQuotaProject *string `json:"google_quota_project"`
		MockTier           *string `json:"mock_tier"`
		TunnelMode         *string `json:"tunnel_mode"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if req.ActiveProvider != nil && (*req.ActiveProvider == "mock" || *req.ActiveProvider == "colab") {
		_ = s.store.SetSetting("active_provider", *req.ActiveProvider)
	}
	if req.IdleTimeoutMinutes != nil && *req.IdleTimeoutMinutes >= 1 && *req.IdleTimeoutMinutes <= 180 {
		_ = s.store.SetSetting("idle_timeout_minutes", strconv.Itoa(*req.IdleTimeoutMinutes))
	}
	if req.DriveRootFolder != nil && strings.TrimSpace(*req.DriveRootFolder) != "" {
		_ = s.store.SetSetting("drive_root_folder", strings.TrimSpace(*req.DriveRootFolder))
	}
	if req.GoogleQuotaProject != nil {
		_ = s.store.SetSetting("google_quota_project", strings.TrimSpace(*req.GoogleQuotaProject))
	}
	if req.MockTier != nil && (*req.MockTier == "free" || *req.MockTier == "pro" || *req.MockTier == "pro_plus" || *req.MockTier == "ai_ultra") {
		_ = s.store.SetSetting("mock_tier", *req.MockTier)
	}
	if req.TunnelMode != nil && (*req.TunnelMode == "jupyter_proxy" || *req.TunnelMode == "cloudflared") {
		_ = s.store.SetSetting("tunnel_mode", *req.TunnelMode)
	}
	s.handleGetSettings(w, r)
}

func (s *Server) handleListSpecs(w http.ResponseWriter, r *http.Request) {
	specs, err := s.activeProvider().ListSpecs(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"specs": specs})
}

func (s *Server) handleListRuntimes(w http.ResponseWriter, r *http.Request) {
	list, err := s.activeProvider().ListRuntimes(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if list == nil {
		list = []provider.Runtime{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"runtimes": list})
}

func (s *Server) handleCreateRuntime(w http.ResponseWriter, r *http.Request) {
	var req provider.CreateRuntimeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	prov := s.activeProvider()

	// Run boot asynchronously if client asks for async, or synchronously for quick mock / feedback.
	// Using a detached context with 5-minute ceiling so mobile screen-lock never aborts provisioning.
	bootCtx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	rt, err := prov.CreateRuntime(bootCtx, req, func(entry provider.BootLogEntry) {
		s.sched.Broadcast("runtime_log", map[string]any{"entry": entry})
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if list, err := prov.ListRuntimes(context.Background()); err == nil {
		s.sched.Broadcast("runtimes_sync", list)
	}
	writeJSON(w, http.StatusCreated, rt)
}

func (s *Server) handleDeleteRuntime(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	prov := s.activeProvider()
	if err := prov.DeleteRuntime(r.Context(), id); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	s.sched.Broadcast("runtime_destroyed", map[string]string{"id": id, "reason": "manual"})
	if list, err := prov.ListRuntimes(context.Background()); err == nil {
		s.sched.Broadcast("runtimes_sync", list)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleRuntimeLogs(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	logs := s.activeProvider().RuntimeLogs(id)
	if logs == nil {
		logs = []provider.BootLogEntry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"logs": logs})
}

func (s *Server) handleFreeMemory(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.activeProvider().FreeMemory(r.Context(), id); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if list, err := s.activeProvider().ListRuntimes(context.Background()); err == nil {
		s.sched.Broadcast("runtimes_sync", list)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleInterrupt(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.activeProvider().Interrupt(r.Context(), id); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleComfyProxy(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	subPath := r.PathValue("path")
	s.activeProvider().ProxyComfyUI(w, r, id, subPath)
}

func (s *Server) handleCPUPrep(w http.ResponseWriter, r *http.Request) {
	var req provider.CPUPrepRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if strings.TrimSpace(req.URL) == "" {
		writeError(w, http.StatusBadRequest, "download URL is required")
		return
	}
	if req.Filename == "" {
		req.Filename = path.Base(strings.Split(req.URL, "?")[0])
	}
	var logs []provider.BootLogEntry
	file, err := s.activeProvider().RunCPUPrep(r.Context(), req, func(entry provider.BootLogEntry) {
		logs = append(logs, entry)
		s.sched.Broadcast("prep_log", entry)
	})
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	s.sched.Broadcast("drive_updated", map[string]string{"category": "models"})
	writeJSON(w, http.StatusOK, map[string]any{"file": file, "logs": logs})
}

func (s *Server) handleListWorkflows(w http.ResponseWriter, _ *http.Request) {
	list, err := s.store.ListWorkflows()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if list == nil {
		list = []store.Workflow{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"workflows": list})
}

func (s *Server) handleCreateWorkflow(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name           string `json:"name"`
		Description    string `json:"description"`
		Category       string `json:"category"`
		RecommendedGPU string `json:"recommended_gpu"`
		GraphJSON      string `json:"graph_json"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		writeError(w, http.StatusBadRequest, "workflow name is required")
		return
	}
	fields, err := comfy.ParseWorkflowFields(req.GraphJSON)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	wf := store.Workflow{
		ID:             "wf-" + uuid.NewString()[:8],
		Name:           strings.TrimSpace(req.Name),
		Description:    strings.TrimSpace(req.Description),
		Category:       firstNonEmpty(req.Category, "Custom"),
		RecommendedGPU: firstNonEmpty(req.RecommendedGPU, "T4"),
		GraphJSON:      req.GraphJSON,
		Fields:         fields,
	}
	if err := s.store.SaveWorkflow(wf); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, wf)
}

func (s *Server) handleDeleteWorkflow(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.DeleteWorkflow(id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListJobs(w http.ResponseWriter, _ *http.Request) {
	jobs, err := s.store.ListJobs(50)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if jobs == nil {
		jobs = []store.Job{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": jobs})
}

func (s *Server) handleCreateJob(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RuntimeID   string         `json:"runtime_id"`
		SpecID      string         `json:"spec_id"`
		WorkflowID  string         `json:"workflow_id"`
		AutoDestroy *bool          `json:"auto_destroy"`
		Params      map[string]any `json:"params"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	autoDestroy := true
	if req.AutoDestroy != nil {
		autoDestroy = *req.AutoDestroy
	}
	job, err := s.sched.EnqueueJob(req.RuntimeID, req.SpecID, req.WorkflowID, autoDestroy, req.Params)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) handleCancelJob(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.sched.CancelJob(r.Context(), id); err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListDriveFiles(w http.ResponseWriter, r *http.Request) {
	cat := r.URL.Query().Get("category")
	if cat == "" {
		cat = "output"
	}
	if cat != "models" && cat != "input" && cat != "output" && cat != "workflows" {
		writeError(w, http.StatusBadRequest, "invalid drive category")
		return
	}
	files, err := s.activeProvider().ListDriveFiles(r.Context(), cat)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if files == nil {
		files = []provider.DriveFile{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": files})
}

func (s *Server) handleUploadDriveFile(w http.ResponseWriter, r *http.Request) {
	// Cap in-memory multipart parse at 8MB; larger uploads stream to temp files.
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "invalid multipart upload")
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "missing file field")
		return
	}
	defer file.Close()

	cat := firstNonEmpty(r.FormValue("category"), "input")
	subdir := r.FormValue("subdir")
	mimeType := header.Header.Get("Content-Type")
	df, err := s.activeProvider().UploadDriveFile(r.Context(), cat, subdir, header.Filename, mimeType, file)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	s.sched.Broadcast("drive_updated", map[string]string{"category": cat})
	writeJSON(w, http.StatusCreated, df)
}

func (s *Server) handleDriveContent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rc, name, mimeType, err := s.activeProvider().OpenDriveFile(r.Context(), id)
	if err != nil {
		http.Error(w, "file not found", http.StatusNotFound)
		return
	}
	defer rc.Close()

	if mimeType != "" {
		w.Header().Set("Content-Type", mimeType)
	}
	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	}
	w.Header().Set("Cache-Control", "private, max-age=300")
	_, _ = io.Copy(w, rc)
}

func (s *Server) handleDeleteDriveFile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.activeProvider().DeleteDriveFile(r.Context(), id); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) spaHandler() http.Handler {
	fileServer := http.FileServer(http.FS(s.webFS))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeError(w, http.StatusNotFound, "endpoint not found")
			return
		}
		// io/fs (embed.FS) always requires forward-slash paths across all OSes including Windows.
		clean := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if clean == "" || clean == "." {
			clean = "index.html"
		}
		if info, err := fs.Stat(s.webFS, clean); err == nil && !info.IsDir() {
			fileServer.ServeHTTP(w, r)
			return
		}
		// Fallback to index.html for client-side SPA routes.
		idx, err := fs.ReadFile(s.webFS, "index.html")
		if err != nil {
			http.Error(w, "Frontend bundle not built yet. Run `make build` or `.\\scripts\\start.ps1`.", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(idx)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return strings.TrimSpace(a)
	}
	return b
}
