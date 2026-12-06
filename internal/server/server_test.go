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

	// 2. Submit a ComfyUI job with ZERO running runtimes -> scheduler auto-boots T4, renders PNG, and auto-destroys!
	jobPayload, _ := json.Marshal(map[string]any{
		"spec_id":      "gpu-t4",
		"workflow_id":  "sdxl-t2i",
		"auto_destroy": true,
		"params":       map[string]any{"6.text": "minimalist glass pavilion"},
	})
	jobResp := authedReq(http.MethodPost, "/api/v1/jobs", string(jobPayload))
	defer jobResp.Body.Close()
	if jobResp.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202 on job submit, got %d", jobResp.StatusCode)
	}

	// 3. Wait for auto-boot + job completion + Drive output
	deadline := time.Now().Add(12 * time.Second)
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
		t.Fatal("task-driven auto-boot job did not complete in time")
	}

	// 4. Verify runtime was automatically destroyed after queue drained (0 CU burn)
	rtDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(rtDeadline) {
		rtResp := authedReq(http.MethodGet, "/api/v1/runtimes", "")
		var rtList struct {
			Runtimes []any `json:"runtimes"`
		}
		_ = json.NewDecoder(rtResp.Body).Decode(&rtList)
		rtResp.Body.Close()
		if len(rtList.Runtimes) == 0 {
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
	t.Fatal("expected runtime to be auto-destroyed after job completed")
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

