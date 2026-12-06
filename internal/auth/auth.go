package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/zhenyueyue/Blaco/internal/config"
	"github.com/zhenyueyue/Blaco/internal/store"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

const (
	SessionCookieName = "blaco_session"
	sessionTTL        = 7 * 24 * time.Hour
)

// RequiredGoogleScopes cover Colab runtime management, least-privilege Drive app folder access, and account identity.
var RequiredGoogleScopes = []string{
	"https://www.googleapis.com/auth/colaboratory",
	"https://www.googleapis.com/auth/drive.file",
	"https://www.googleapis.com/auth/userinfo.email",
	"https://www.googleapis.com/auth/userinfo.profile",
}

// Manager handles panel authentication and encrypted Google OAuth2 flows.
type Manager struct {
	cfg   *config.Config
	store *store.Store

	mu          sync.Mutex
	oauthStates map[string]time.Time
}

func NewManager(cfg *config.Config, st *store.Store) *Manager {
	m := &Manager{
		cfg:         cfg,
		store:       st,
		oauthStates: make(map[string]time.Time),
	}
	// If BLACO_ADMIN_PASSWORD env var is provided and no password is set yet, initialize automatically.
	if cfg.AdminPassword != "" && !m.IsSetupComplete() {
		_ = m.SetAdminPassword(cfg.AdminPassword)
	}
	return m
}

func (m *Manager) IsSetupComplete() bool {
	hash, err := m.store.GetSetting("admin_password_hash")
	return err == nil && strings.TrimSpace(hash) != ""
}

func (m *Manager) SetAdminPassword(password string) error {
	if len(password) < 6 {
		return errors.New("password must be at least 6 characters")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	return m.store.SetSetting("admin_password_hash", string(hash))
}

func (m *Manager) VerifyAdminPassword(password string) bool {
	hash, err := m.store.GetSetting("admin_password_hash")
	if err != nil || hash == "" {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

func (m *Manager) sessionSecret() []byte {
	sec := m.store.GetSettingOr("session_secret", "fallback-dev-secret")
	return []byte(sec)
}

func (m *Manager) IssueSessionCookie(w http.ResponseWriter, r *http.Request) {
	exp := time.Now().Add(sessionTTL).Unix()
	nonceBytes := make([]byte, 12)
	_, _ = rand.Read(nonceBytes)
	payload := fmt.Sprintf("admin|%d|%s", exp, hex.EncodeToString(nonceBytes))
	sig := m.sign(payload)
	token := base64.RawURLEncoding.EncodeToString([]byte(payload + "|" + sig))

	isSecure := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isSecure,
		MaxAge:   int(sessionTTL.Seconds()),
	})
}

func (m *Manager) ClearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

func (m *Manager) IsAuthenticated(r *http.Request) bool {
	if !m.IsSetupComplete() {
		return false
	}
	c, err := r.Cookie(SessionCookieName)
	if err != nil || c.Value == "" {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil {
		return false
	}
	parts := strings.Split(string(raw), "|")
	if len(parts) != 4 {
		return false
	}
	payload := strings.Join(parts[:3], "|")
	if !hmac.Equal([]byte(m.sign(payload)), []byte(parts[3])) {
		return false
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return false
	}
	return true
}

func (m *Manager) sign(payload string) string {
	mac := hmac.New(sha256.New, m.sessionSecret())
	mac.Write([]byte(payload))
	return hex.EncodeToString(mac.Sum(nil))
}

// SaveGoogleOAuthClient validates and encrypts a Google Cloud OAuth2 Web Client JSON.
// If quotaProject is omitted, project_id is automatically extracted from the JSON file.
func (m *Manager) SaveGoogleOAuthClient(clientJSON []byte, quotaProject string) (string, error) {
	if _, err := parseGoogleOAuthConfig(clientJSON, RequiredGoogleScopes...); err != nil {
		return "", fmt.Errorf("invalid Google OAuth client JSON: %w", err)
	}
	qp := strings.TrimSpace(quotaProject)
	if qp == "" {
		qp = extractProjectID(clientJSON)
	}
	enc, err := m.cfg.Encrypt(clientJSON)
	if err != nil {
		return "", err
	}
	if err := m.store.SetSetting("google_oauth_client_enc", enc); err != nil {
		return "", err
	}
	if qp != "" {
		if err := m.store.SetSetting("google_quota_project", qp); err != nil {
			return "", err
		}
	}
	return qp, nil
}

func parseGoogleOAuthConfig(raw []byte, scopes ...string) (*oauth2.Config, error) {
	if oc, err := google.ConfigFromJSON(raw, scopes...); err == nil {
		return oc, nil
	}
	// Fallback when user downloads a Web client JSON before adding redirect_uris;
	// Blaco populates RedirectURL dynamically per request host / BLACO_PUBLIC_URL.
	var parsed struct {
		Web *struct {
			ClientID     string   `json:"client_id"`
			ClientSecret string   `json:"client_secret"`
			RedirectURIs []string `json:"redirect_uris"`
		} `json:"web"`
		Installed *struct {
			ClientID     string   `json:"client_id"`
			ClientSecret string   `json:"client_secret"`
			RedirectURIs []string `json:"redirect_uris"`
		} `json:"installed"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, err
	}
	cred := parsed.Web
	if cred == nil {
		cred = parsed.Installed
	}
	if cred == nil || strings.TrimSpace(cred.ClientID) == "" {
		return nil, errors.New("missing web/installed client_id in OAuth JSON")
	}
	redir := ""
	if len(cred.RedirectURIs) > 0 {
		redir = cred.RedirectURIs[0]
	}
	return &oauth2.Config{
		ClientID:     strings.TrimSpace(cred.ClientID),
		ClientSecret: strings.TrimSpace(cred.ClientSecret),
		RedirectURL:  redir,
		Scopes:       scopes,
		Endpoint:     google.Endpoint,
	}, nil
}

func extractProjectID(raw []byte) string {
	var parsed struct {
		Web *struct {
			ProjectID string `json:"project_id"`
		} `json:"web"`
		Installed *struct {
			ProjectID string `json:"project_id"`
		} `json:"installed"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return ""
	}
	if parsed.Web != nil && parsed.Web.ProjectID != "" {
		return strings.TrimSpace(parsed.Web.ProjectID)
	}
	if parsed.Installed != nil && parsed.Installed.ProjectID != "" {
		return strings.TrimSpace(parsed.Installed.ProjectID)
	}
	return ""
}

func (m *Manager) HasGoogleOAuthClient() bool {
	v, err := m.store.GetSetting("google_oauth_client_enc")
	return err == nil && v != ""
}

func (m *Manager) GoogleOAuthConfig(r *http.Request) (*oauth2.Config, error) {
	enc, err := m.store.GetSetting("google_oauth_client_enc")
	if err != nil || enc == "" {
		return nil, errors.New("Google OAuth client JSON not configured yet")
	}
	raw, err := m.cfg.Decrypt(enc)
	if err != nil {
		return nil, fmt.Errorf("decrypt OAuth config: %w", err)
	}
	oc, err := parseGoogleOAuthConfig(raw, RequiredGoogleScopes...)
	if err != nil {
		return nil, err
	}
	if r != nil {
		oc.RedirectURL = m.CallbackURL(r)
	}
	return oc, nil
}

// CallbackURL returns the exact Authorized Redirect URI users should register in Google Cloud Console.
func (m *Manager) CallbackURL(r *http.Request) string {
	if m.cfg.PublicURL != "" {
		return m.cfg.PublicURL + "/api/v1/oauth/callback"
	}
	if r == nil {
		return "http://127.0.0.1:8788/api/v1/oauth/callback"
	}
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	return fmt.Sprintf("%s://%s/api/v1/oauth/callback", scheme, r.Host)
}

func (m *Manager) StartGoogleOAuth(r *http.Request) (string, error) {
	oc, err := m.GoogleOAuthConfig(r)
	if err != nil {
		return "", err
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	state := hex.EncodeToString(b)

	m.mu.Lock()
	// Prune stale states
	now := time.Now()
	for k, exp := range m.oauthStates {
		if now.After(exp) {
			delete(m.oauthStates, k)
		}
	}
	m.oauthStates[state] = now.Add(15 * time.Minute)
	m.mu.Unlock()

	return oc.AuthCodeURL(state, oauth2.AccessTypeOffline, oauth2.ApprovalForce), nil
}

type googleUserInfo struct {
	ID      string `json:"id"`
	Email   string `json:"email"`
	Name    string `json:"name"`
	Picture string `json:"picture"`
}

func (m *Manager) HandleGoogleCallback(ctx context.Context, r *http.Request) (*store.Account, error) {
	state := r.URL.Query().Get("state")
	code := r.URL.Query().Get("code")
	if state == "" || code == "" {
		return nil, errors.New("missing OAuth state or code")
	}

	m.mu.Lock()
	exp, ok := m.oauthStates[state]
	if ok {
		delete(m.oauthStates, state)
	}
	m.mu.Unlock()
	if !ok || time.Now().After(exp) {
		return nil, errors.New("invalid or expired OAuth state")
	}

	oc, err := m.GoogleOAuthConfig(r)
	if err != nil {
		return nil, err
	}
	tok, err := oc.Exchange(ctx, code)
	if err != nil {
		return nil, fmt.Errorf("oauth token exchange: %w", err)
	}

	client := oc.Client(ctx, tok)
	resp, err := client.Get("https://www.googleapis.com/oauth2/v2/userinfo")
	if err != nil {
		return nil, fmt.Errorf("fetch google userinfo: %w", err)
	}
	defer resp.Body.Close()

	var info googleUserInfo
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return nil, fmt.Errorf("decode userinfo: %w", err)
	}
	if info.Email == "" {
		return nil, errors.New("google userinfo returned empty email")
	}

	tokJSON, err := json.Marshal(tok)
	if err != nil {
		return nil, err
	}
	tokEnc, err := m.cfg.Encrypt(tokJSON)
	if err != nil {
		return nil, err
	}

	accID := info.ID
	if accID == "" {
		accID = info.Email
	}
	acc := store.Account{
		ID:           accID,
		Email:        info.Email,
		Name:         info.Name,
		Picture:      info.Picture,
		Tier:         "detected_on_sync",
		TokenEnc:     tokEnc,
		QuotaProject: m.store.GetSettingOr("google_quota_project", ""),
		IsActive:     true,
	}
	if err := m.store.UpsertAccount(acc); err != nil {
		return nil, err
	}
	_ = m.store.SetSetting("active_provider", "colab")
	return &acc, nil
}

// ActiveTokenSource returns an auto-refreshing OAuth2 TokenSource for the active Google account
// and persists refreshed tokens back into encrypted SQLite storage.
func (m *Manager) ActiveTokenSource(ctx context.Context) (oauth2.TokenSource, *store.Account, error) {
	acc, err := m.store.ActiveAccount()
	if err != nil {
		return nil, nil, err
	}
	if acc == nil {
		return nil, nil, errors.New("no connected Google account")
	}
	oc, err := m.GoogleOAuthConfig(nil)
	if err != nil {
		return nil, acc, err
	}
	rawTok, err := m.cfg.Decrypt(acc.TokenEnc)
	if err != nil {
		return nil, acc, fmt.Errorf("decrypt account token: %w", err)
	}
	var tok oauth2.Token
	if err := json.Unmarshal(rawTok, &tok); err != nil {
		return nil, acc, err
	}
	ts := oc.TokenSource(ctx, &tok)
	return &persistingTokenSource{
		base:  ts,
		last:  tok.AccessToken,
		cfg:   m.cfg,
		store: m.store,
		acc:   *acc,
	}, acc, nil
}

type persistingTokenSource struct {
	mu    sync.Mutex
	base  oauth2.TokenSource
	last  string
	cfg   *config.Config
	store *store.Store
	acc   store.Account
}

func (p *persistingTokenSource) Token() (*oauth2.Token, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	tok, err := p.base.Token()
	if err != nil {
		return nil, err
	}
	if tok.AccessToken != p.last {
		p.last = tok.AccessToken
		if b, err := json.Marshal(tok); err == nil {
			if enc, err := p.cfg.Encrypt(b); err == nil {
				p.acc.TokenEnc = enc
				_ = p.store.UpsertAccount(p.acc)
			}
		}
	}
	return tok, nil
}
