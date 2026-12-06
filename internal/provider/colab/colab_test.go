package colab

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/zhenyueyue/Blaco/internal/provider"
	"github.com/zhenyueyue/Blaco/internal/store"
	"golang.org/x/oauth2"
)

func TestColabProtocolLifecycleAndComfyWS(t *testing.T) {
	var mu sync.Mutex
	var quotaHeaderSeen string
	var createdRuntimeID string
	var uploadedBootstrap bool
	var freedCalled bool
	var deletedCalled bool
	var wsCh chan struct{} = make(chan struct{}, 1)

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1beta/runtimespecs":
			mu.Lock()
			quotaHeaderSeen = r.Header.Get("X-Goog-User-Project")
			mu.Unlock()
			tTrue := true
			tFalse := false
			_ = json.NewEncoder(w).Encode(map[string]any{
				"runtimeSpecs": []map[string]any{
					{"name": "specs/cpu", "variant": "DEFAULT", "accelerator": "ACCELERATOR_UNSPECIFIED", "shape": "STANDARD", "eligible": &tTrue},
					{"name": "specs/l4", "variant": "GPU", "accelerator": "L4", "shape": "STANDARD", "eligible": &tTrue},
					{"name": "specs/g4", "variant": "GPU", "accelerator": "G4", "shape": "HIGHMEM", "eligible": &tFalse},
				},
			})

		case r.Method == http.MethodPost && r.URL.Path == "/v1beta/runtimes":
			mu.Lock()
			createdRuntimeID = r.URL.Query().Get("runtimeId")
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name": "operations/op-1",
				"done": true,
			})

		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1beta/runtimes/"):
			mu.Lock()
			rid := createdRuntimeID
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name":        "runtimes/" + rid,
				"variant":     "GPU",
				"accelerator": "L4",
				"connectionInfo": map[string]string{
					"url":   srv.URL + "/jupyter",
					"token": "proxy-secret-token",
				},
			})

		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/v1beta/runtimes/"):
			mu.Lock()
			deletedCalled = true
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{})

		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/jupyter/api/contents/"):
			if r.Header.Get("X-Colab-Runtime-Proxy-Token") != "proxy-secret-token" {
				http.Error(w, "missing proxy token", http.StatusForbidden)
				return
			}
			if strings.HasSuffix(r.URL.Path, "blaco_bootstrap.py") {
				mu.Lock()
				uploadedBootstrap = true
				mu.Unlock()
			}
			w.WriteHeader(http.StatusCreated)

		case r.Method == http.MethodPost && r.URL.Path == "/jupyter/api/kernels":
			_ = json.NewEncoder(w).Encode(map[string]string{"id": "kern-1"})

		case r.URL.Path == "/jupyter/api/kernels/kern-1/channels":
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close(websocket.StatusNormalClosure, "")
			_, raw, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var req struct {
				Header struct {
					MsgID string `json:"msg_id"`
				} `json:"header"`
			}
			_ = json.Unmarshal(raw, &req)
			streamMsg, _ := json.Marshal(map[string]any{
				"msg_type":      "stream",
				"parent_header": map[string]string{"msg_id": req.Header.MsgID},
				"content":       map[string]string{"text": "BLACO_BOOTSTRAP_STARTED\n"},
			})
			_ = conn.Write(r.Context(), websocket.MessageText, streamMsg)
			replyMsg, _ := json.Marshal(map[string]any{
				"msg_type":      "execute_reply",
				"parent_header": map[string]string{"msg_id": req.Header.MsgID},
				"content":       map[string]string{"status": "ok"},
			})
			_ = conn.Write(r.Context(), websocket.MessageText, replyMsg)

		case r.Method == http.MethodGet && r.URL.Path == "/jupyter/proxy/8188/system_stats":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"system": map[string]int64{
					"ram_total": 53 * 1024 * 1024 * 1024,
					"ram_free":  45 * 1024 * 1024 * 1024,
				},
				"devices": []map[string]any{
					{
						"name":       "NVIDIA L4",
						"vram_total": 24 * 1024 * 1024 * 1024,
						"vram_free":  22 * 1024 * 1024 * 1024,
					},
				},
			})

		case r.URL.Path == "/jupyter/proxy/8188/ws":
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close(websocket.StatusNormalClosure, "")
			select {
			case <-wsCh:
			case <-time.After(3 * time.Second):
			}
			node3 := "3"
			events := []map[string]any{
				{"type": "executing", "data": map[string]any{"prompt_id": "prompt-42", "node": &node3}},
				{"type": "progress", "data": map[string]any{"prompt_id": "prompt-42", "value": 12, "max": 24}},
				{"type": "executing", "data": map[string]any{"prompt_id": "prompt-42", "node": nil}},
			}
			for _, ev := range events {
				b, _ := json.Marshal(ev)
				_ = conn.Write(r.Context(), websocket.MessageText, b)
			}

		case r.Method == http.MethodPost && r.URL.Path == "/jupyter/proxy/8188/prompt":
			_ = json.NewEncoder(w).Encode(map[string]string{"prompt_id": "prompt-42"})
			select {
			case wsCh <- struct{}{}:
			default:
			}

		case r.Method == http.MethodGet && r.URL.Path == "/jupyter/proxy/8188/history/prompt-42":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"prompt-42": map[string]any{
					"outputs": map[string]any{
						"9": map[string]any{
							"images": []map[string]string{
								{"filename": "blaco_out.png", "subfolder": "", "type": "output"},
							},
						},
					},
				},
			})

		case r.Method == http.MethodPost && r.URL.Path == "/jupyter/proxy/8188/free":
			mu.Lock()
			freedCalled = true
			mu.Unlock()
			w.WriteHeader(http.StatusOK)

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	p := New(st, nil, "Blaco")
	p.apiBase = srv.URL
	p.tokenOverride = func(_ context.Context) (oauth2.TokenSource, *store.Account, error) {
		return oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "live-access-token"}),
			&store.Account{
				ID:           "acc-1",
				Email:        "user@example.com",
				Name:         "Test User",
				Tier:         "detected_on_sync",
				QuotaProject: "my-gcp-project",
			}, nil
	}

	ctx := context.Background()

	// 1. AccountStatus should dynamically detect Pro tier from eligible L4 spec
	accStatus, err := p.AccountStatus(ctx)
	if err != nil {
		t.Fatalf("AccountStatus failed: %v", err)
	}
	if accStatus.Tier != "pro" {
		t.Fatalf("expected inferred tier 'pro', got %q", accStatus.Tier)
	}
	if quotaHeaderSeen != "my-gcp-project" {
		t.Fatalf("expected X-Goog-User-Project header, got %q", quotaHeaderSeen)
	}

	// 2. CreateRuntime -> polls operation, uploads bootstrap, reads real /system_stats
	rt, err := p.CreateRuntime(ctx, provider.CreateRuntimeRequest{SpecID: "gpu-l4"}, nil)
	if err != nil {
		t.Fatalf("CreateRuntime failed: %v", err)
	}
	if !uploadedBootstrap || !rt.ComfyReady || rt.GPUName != "NVIDIA L4" || rt.VRAMTotalMB != 24*1024 {
		t.Fatalf("unexpected runtime after boot: %+v (uploadedBootstrap=%v)", rt, uploadedBootstrap)
	}

	// 3. ExecutePrompt -> streams ComfyUI WebSocket progress and extracts /history outputs
	var progressUpdates []provider.PromptUpdate
	wfJSON := `{"3":{"class_type":"KSampler","inputs":{}}}`
	outputs, err := p.ExecutePrompt(ctx, rt.ID, "job-1", wfJSON, nil, func(u provider.PromptUpdate) {
		progressUpdates = append(progressUpdates, u)
	})
	if err != nil {
		t.Fatalf("ExecutePrompt failed: %v", err)
	}
	if len(outputs) != 1 || !strings.Contains(outputs[0], "blaco_out.png") {
		t.Fatalf("unexpected outputs: %+v", outputs)
	}
	sawStepProgress := false
	for _, u := range progressUpdates {
		if strings.Contains(u.CurrentNode, "KSampler (12/24)") {
			sawStepProgress = true
		}
	}
	if !sawStepProgress {
		t.Fatalf("expected live WebSocket KSampler step progress, got: %+v", progressUpdates)
	}

	// 4. FreeMemory & DeleteRuntime
	if err := p.FreeMemory(ctx, rt.ID); err != nil || !freedCalled {
		t.Fatalf("FreeMemory failed: err=%v called=%v", err, freedCalled)
	}
	if err := p.DeleteRuntime(ctx, rt.ID); err != nil || !deletedCalled {
		t.Fatalf("DeleteRuntime failed: err=%v called=%v", err, deletedCalled)
	}
}
