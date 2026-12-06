package drive

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"golang.org/x/oauth2"
)

func TestDriveClientProtocol(t *testing.T) {
	var mu sync.Mutex
	folders := map[string]string{}
	files := map[string][]byte{}
	nextID := 1

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()

		// Upload endpoint
		if strings.HasPrefix(r.URL.Path, "/upload/files") && r.Method == http.MethodPost {
			body, _ := io.ReadAll(r.Body)
			id := "file-uploaded-1"
			files[id] = body
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":       id,
				"name":     "ref.png",
				"size":     "12",
				"mimeType": "image/png",
			})
			return
		}

		// Single file metadata / download / delete
		if strings.HasPrefix(r.URL.Path, "/v3/files/") {
			id := strings.TrimPrefix(r.URL.Path, "/v3/files/")
			switch r.Method {
			case http.MethodGet:
				if r.URL.Query().Get("alt") == "media" {
					w.Header().Set("Content-Type", "image/png")
					_, _ = w.Write([]byte("PNGDATA"))
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"name":     "ref.png",
					"mimeType": "image/png",
				})
				return
			case http.MethodDelete:
				delete(files, id)
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}

		// List or create folder/files
		if r.URL.Path == "/v3/files" {
			if r.Method == http.MethodPost {
				var meta struct {
					Name string `json:"name"`
				}
				_ = json.NewDecoder(r.Body).Decode(&meta)
				id := "folder-" + meta.Name
				folders[meta.Name] = id
				nextID++
				_ = json.NewEncoder(w).Encode(map[string]string{"id": id})
				return
			}
			q := r.URL.Query().Get("q")
			if strings.Contains(q, "mimeType = 'application/vnd.google-apps.folder'") {
				_ = json.NewEncoder(w).Encode(map[string]any{"files": []any{}})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"files": []map[string]any{
					{
						"id":           "file-1",
						"name":         "out_001.png",
						"size":         "2048",
						"mimeType":     "image/png",
						"modifiedTime": "2026-12-05T12:00:00Z",
					},
				},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	client := NewClientWithEndpoints("Blaco", srv.URL+"/v3", srv.URL+"/upload")
	ts := oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "test-token"})
	ctx := context.Background()

	// 1. List files (auto-creates Blaco/output folders)
	list, err := client.ListFiles(ctx, ts, "output")
	if err != nil {
		t.Fatalf("ListFiles failed: %v", err)
	}
	if len(list) != 1 || list[0].Name != "out_001.png" || list[0].SizeBytes != 2048 {
		t.Fatalf("unexpected list result: %+v", list)
	}

	// 2. Upload file
	up, err := client.UploadFile(ctx, ts, "input", "", "ref.png", "image/png", strings.NewReader("PNGDATA"))
	if err != nil {
		t.Fatalf("UploadFile failed: %v", err)
	}
	if up.ID != "file-uploaded-1" {
		t.Fatalf("unexpected upload ID: %+v", up)
	}

	// 3. Stream open file
	rc, name, mimeType, err := client.OpenFile(ctx, ts, up.ID)
	if err != nil {
		t.Fatalf("OpenFile failed: %v", err)
	}
	data, _ := io.ReadAll(rc)
	_ = rc.Close()
	if name != "ref.png" || mimeType != "image/png" || string(data) != "PNGDATA" {
		t.Fatalf("unexpected open result: name=%s mime=%s data=%q", name, mimeType, string(data))
	}

	// 4. Delete file
	if err := client.DeleteFile(ctx, ts, up.ID); err != nil {
		t.Fatalf("DeleteFile failed: %v", err)
	}
}
