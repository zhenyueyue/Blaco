package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
	"time"

	"github.com/zhenyueyue/Blaco/internal/config"
	"github.com/zhenyueyue/Blaco/internal/store"
)

func TestFullLifecycleInMockMode(t *testing.T) {
	dir := t.TempDir()
	cfg, err := config.Load(":0", dir, false)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	st, err := store.Open(dir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	memFS := fstest.MapFS{
		"index.html": {Data: []byte("<html><body>Blaco Test</body></html>")},
	}
	srv := New(cfg, st, memFS)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv.StartBackground(ctx)

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Setup admin password
	setupResp, err := http.Post(ts.URL+"/api/v1/auth/setup", "application/json", bytes.NewBufferString(`{"password":"strong-password"}`))
	if err != nil || setupResp.StatusCode != http.StatusOK {
		t.Fatalf("setup failed: err=%v status=%v", err, setupResp)
	}
	cookies := setupResp.Cookies()
	setupResp.Body.Close()

	authedReq := func(method, path string, body string) *http.Response {
		req, err := http.NewRequest(method, ts.URL+path, bytes.NewBufferString(body))
		if err != nil {
			t.Fatalf("NewRequest: %v", err)
		}
		req.Header.Set("Content-Type", "application/json")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("Do %s %s: %v", method, path, err)
		}
		return resp
	}

	// 2. Boot a T4 runtime
	bootResp := authedReq(http.MethodPost, "/api/v1/runtimes", `{"spec_id":"gpu-t4"}`)
	defer bootResp.Body.Close()
	if bootResp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 on boot, got %d", bootResp.StatusCode)
	}
	var rt struct {
		ID         string `json:"id"`
		ComfyReady bool   `json:"comfy_ready"`
	}
	if err := json.NewDecoder(bootResp.Body).Decode(&rt); err != nil {
		t.Fatalf("decode runtime: %v", err)
	}
	if rt.ID == "" || !rt.ComfyReady {
		t.Fatalf("runtime not ready: %+v", rt)
	}

	// 3. Submit a ComfyUI job
	jobPayload, _ := json.Marshal(map[string]any{
		"runtime_id":  rt.ID,
		"workflow_id": "sdxl-t2i",
		"params":      map[string]any{"6.text": "minimalist glass pavilion"},
	})
	jobResp := authedReq(http.MethodPost, "/api/v1/jobs", string(jobPayload))
	defer jobResp.Body.Close()
	if jobResp.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202 on job submit, got %d", jobResp.StatusCode)
	}

	// 4. Wait for job completion and Drive output
	deadline := time.Now().Add(8 * time.Second)
	completed := false
	for time.Now().Before(deadline) {
		listResp := authedReq(http.MethodGet, "/api/v1/jobs", "")
		var payload struct {
			Jobs []store.Job `json:"jobs"`
		}
		_ = json.NewDecoder(listResp.Body).Decode(&payload)
		listResp.Body.Close()
		if len(payload.Jobs) > 0 && payload.Jobs[0].Status == "completed" && len(payload.Jobs[0].Outputs) > 0 {
			completed = true
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if !completed {
		t.Fatal("job did not complete in time")
	}

	// 5. Destroy runtime
	delResp := authedReq(http.MethodDelete, "/api/v1/runtimes/"+rt.ID, "")
	delResp.Body.Close()
	if delResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on destroy, got %d", delResp.StatusCode)
	}
}

func TestSPAStaticAssetsAndMIME(t *testing.T) {
	dir := t.TempDir()
	cfg, err := config.Load(":0", dir, false)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	st, err := store.Open(dir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	memFS := fstest.MapFS{
		"index.html":        {Data: []byte("<!doctype html><html><body>Blaco</body></html>")},
		"manifest.json":     {Data: []byte(`{"name":"Blaco"}`)},
		"assets/app.js":     {Data: []byte("console.log('blaco');")},
		"assets/styles.css": {Data: []byte("body { margin: 0; }")},
	}
	srv := New(cfg, st, memFS)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	cases := []struct {
		path     string
		wantMIME string
	}{
		{"/assets/app.js", "javascript"},
		{"/assets/styles.css", "text/css"},
		{"/manifest.json", "application/json"},
		{"/some-spa-route", "text/html"},
	}

	for _, tc := range cases {
		resp, err := http.Get(ts.URL + tc.path)
		if err != nil {
			t.Fatalf("GET %s: %v", tc.path, err)
		}
		ct := resp.Header.Get("Content-Type")
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s: status %d", tc.path, resp.StatusCode)
		}
		if !bytes.Contains([]byte(ct), []byte(tc.wantMIME)) {
			t.Fatalf("GET %s: Content-Type %q does not contain %q", tc.path, ct, tc.wantMIME)
		}
	}
}

