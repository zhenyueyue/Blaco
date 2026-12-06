package auth

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zhenyueyue/Blaco/internal/config"
	"github.com/zhenyueyue/Blaco/internal/store"
)

func TestSaveOAuthClientAutoExtractsProjectIDAndLeastPrivilegeScope(t *testing.T) {
	dir := t.TempDir()
	cfg, err := config.Load(":8788", dir, false)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	st, err := store.Open(dir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	mgr := NewManager(cfg, st)
	sampleJSON := `{
		"web": {
			"client_id": "123456.apps.googleusercontent.com",
			"project_id": "my-auto-colab-proj",
			"auth_uri": "https://accounts.google.com/o/oauth2/auth",
			"token_uri": "https://oauth2.googleapis.com/token",
			"client_secret": "GOCSPX-demo"
		}
	}`

	qp, err := mgr.SaveGoogleOAuthClient([]byte(sampleJSON), "")
	if err != nil {
		t.Fatalf("SaveGoogleOAuthClient failed: %v", err)
	}
	if qp != "my-auto-colab-proj" {
		t.Fatalf("expected auto-extracted project_id 'my-auto-colab-proj', got %q", qp)
	}

	req := httptest.NewRequest("GET", "http://127.0.0.1:8788/api/v1/oauth/start", nil)
	oc, err := mgr.GoogleOAuthConfig(req)
	if err != nil {
		t.Fatalf("GoogleOAuthConfig: %v", err)
	}
	if oc.RedirectURL != "http://127.0.0.1:8788/api/v1/oauth/callback" {
		t.Fatalf("unexpected redirect URL: %q", oc.RedirectURL)
	}
	joined := strings.Join(oc.Scopes, " ")
	if !strings.Contains(joined, "drive.file") || strings.Contains(joined, "/auth/drive ") {
		t.Fatalf("expected least-privilege drive.file scope, got: %v", oc.Scopes)
	}
}
