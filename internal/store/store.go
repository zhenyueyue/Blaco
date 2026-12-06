package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/zhenyueyue/Blaco/internal/comfy"
	_ "modernc.org/sqlite"
)

// Store wraps a pure-Go SQLite database for Blaco's persistent state.
type Store struct {
	db *sql.DB
}

// Account represents a connected Google account with encrypted OAuth2 token.
type Account struct {
	ID           string `json:"id"`
	Email        string `json:"email"`
	Name         string `json:"name"`
	Picture      string `json:"picture"`
	Tier         string `json:"tier"`
	TokenEnc     string `json:"-"`
	QuotaProject string `json:"quota_project"`
	IsActive     bool   `json:"is_active"`
	UpdatedAt    int64  `json:"updated_at"`
}

// Workflow represents a ComfyUI API-format workflow stored in SQLite.
type Workflow struct {
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	Description    string            `json:"description"`
	Category       string            `json:"category"`
	RecommendedGPU string            `json:"recommended_gpu"`
	GraphJSON      string            `json:"graph_json"`
	Fields         []comfy.FieldSpec `json:"fields"`
	IsBuiltin      bool              `json:"is_builtin"`
	CreatedAt      int64             `json:"created_at"`
	UpdatedAt      int64             `json:"updated_at"`
}

// Job represents a generation task executed against a Colab ComfyUI runtime.
type Job struct {
	ID           string         `json:"id"`
	WorkflowID   string         `json:"workflow_id"`
	WorkflowName string         `json:"workflow_name"`
	RuntimeID    string         `json:"runtime_id"`
	SpecID       string         `json:"spec_id"`
	AutoDestroy  bool           `json:"auto_destroy"`
	Status       string         `json:"status"` // queued, running, completed, failed, canceled
	Progress     int            `json:"progress"`
	CurrentNode  string         `json:"current_node"`
	Params       map[string]any `json:"params"`
	Outputs      []string       `json:"outputs"`
	ErrorMsg     string         `json:"error_msg,omitempty"`
	CreatedAt    int64          `json:"created_at"`
	UpdatedAt    int64          `json:"updated_at"`
}

// Open initializes the SQLite database inside dataDir and runs schema migrations.
func Open(dataDir string) (*Store, error) {
	dbPath := filepath.Join(dataDir, "blaco.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1) // Optimal for embedded SQLite write serialization and low RAM

	for _, pragma := range []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA synchronous=NORMAL;",
		"PRAGMA busy_timeout=5000;",
		"PRAGMA cache_size=-4000;", // Cap SQLite page cache at ~4 MB
	} {
		if _, err := db.Exec(pragma); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("sqlite pragma %s: %w", pragma, err)
		}
	}

	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := s.seedDefaults(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) migrate() error {
	schema := `
CREATE TABLE IF NOT EXISTS settings (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS accounts (
	id TEXT PRIMARY KEY,
	email TEXT UNIQUE NOT NULL,
	name TEXT NOT NULL DEFAULT '',
	picture TEXT NOT NULL DEFAULT '',
	tier TEXT NOT NULL DEFAULT 'free',
	token_enc TEXT NOT NULL DEFAULT '',
	quota_project TEXT NOT NULL DEFAULT '',
	is_active INTEGER NOT NULL DEFAULT 0,
	updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS workflows (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	category TEXT NOT NULL DEFAULT 'Custom',
	recommended_gpu TEXT NOT NULL DEFAULT 'T4',
	graph_json TEXT NOT NULL,
	is_builtin INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS jobs (
	id TEXT PRIMARY KEY,
	workflow_id TEXT NOT NULL,
	workflow_name TEXT NOT NULL,
	runtime_id TEXT NOT NULL DEFAULT '',
	spec_id TEXT NOT NULL DEFAULT '',
	auto_destroy INTEGER NOT NULL DEFAULT 1,
	status TEXT NOT NULL,
	progress INTEGER NOT NULL DEFAULT 0,
	current_node TEXT NOT NULL DEFAULT '',
	params_json TEXT NOT NULL DEFAULT '{}',
	outputs_json TEXT NOT NULL DEFAULT '[]',
	error_msg TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_jobs_created_at ON jobs(created_at DESC);
`
	if _, err := s.db.Exec(schema); err != nil {
		return err
	}
	// Backfill columns cleanly for existing v0.1 databases.
	_, _ = s.db.Exec(`ALTER TABLE jobs ADD COLUMN spec_id TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.Exec(`ALTER TABLE jobs ADD COLUMN auto_destroy INTEGER NOT NULL DEFAULT 1`)
	return nil
}

func (s *Store) seedDefaults() error {
	defaults := map[string]string{
		"active_provider":      "mock",
		"idle_timeout_minutes": "15",
		"drive_root_folder":    "Blaco",
		"mock_tier":            "pro",
	}
	for k, v := range defaults {
		if _, err := s.GetSetting(k); errors.Is(err, sql.ErrNoRows) {
			if err := s.SetSetting(k, v); err != nil {
				return err
			}
		}
	}

	if _, err := s.GetSetting("session_secret"); errors.Is(err, sql.ErrNoRows) {
		b := make([]byte, 32)
		_, _ = rand.Read(b)
		if err := s.SetSetting("session_secret", hex.EncodeToString(b)); err != nil {
			return err
		}
	}

	now := time.Now().Unix()
	for _, tpl := range comfy.BuiltinTemplates() {
		_, err := s.db.Exec(
			`INSERT OR IGNORE INTO workflows (id, name, description, category, recommended_gpu, graph_json, is_builtin, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, 1, ?, ?)`,
			tpl.ID, tpl.Name, tpl.Description, tpl.Category, tpl.RecommendedGPU, tpl.GraphJSON, now, now,
		)
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) GetSetting(key string) (string, error) {
	var val string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&val)
	return val, err
}

func (s *Store) GetSettingOr(key, fallback string) string {
	v, err := s.GetSetting(key)
	if err != nil || v == "" {
		return fallback
	}
	return v
}

func (s *Store) SetSetting(key, value string) error {
	_, err := s.db.Exec(
		`INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, value, time.Now().Unix(),
	)
	return err
}

func (s *Store) UpsertAccount(acc Account) error {
	now := time.Now().Unix()
	if acc.IsActive {
		if _, err := s.db.Exec(`UPDATE accounts SET is_active = 0`); err != nil {
			return err
		}
	}
	activeInt := 0
	if acc.IsActive {
		activeInt = 1
	}
	_, err := s.db.Exec(
		`INSERT INTO accounts (id, email, name, picture, tier, token_enc, quota_project, is_active, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(email) DO UPDATE SET
			name = excluded.name,
			picture = excluded.picture,
			tier = excluded.tier,
			token_enc = excluded.token_enc,
			quota_project = CASE WHEN excluded.quota_project != '' THEN excluded.quota_project ELSE accounts.quota_project END,
			is_active = excluded.is_active,
			updated_at = excluded.updated_at`,
		acc.ID, acc.Email, acc.Name, acc.Picture, acc.Tier, acc.TokenEnc, acc.QuotaProject, activeInt, now,
	)
	return err
}

func (s *Store) ListAccounts() ([]Account, error) {
	rows, err := s.db.Query(`SELECT id, email, name, picture, tier, token_enc, quota_project, is_active, updated_at FROM accounts ORDER BY is_active DESC, updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []Account
	for rows.Next() {
		var a Account
		var active int
		if err := rows.Scan(&a.ID, &a.Email, &a.Name, &a.Picture, &a.Tier, &a.TokenEnc, &a.QuotaProject, &active, &a.UpdatedAt); err != nil {
			return nil, err
		}
		a.IsActive = active == 1
		list = append(list, a)
	}
	return list, rows.Err()
}

func (s *Store) ActiveAccount() (*Account, error) {
	var a Account
	var active int
	err := s.db.QueryRow(
		`SELECT id, email, name, picture, tier, token_enc, quota_project, is_active, updated_at FROM accounts WHERE is_active = 1 LIMIT 1`,
	).Scan(&a.ID, &a.Email, &a.Name, &a.Picture, &a.Tier, &a.TokenEnc, &a.QuotaProject, &active, &a.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	a.IsActive = active == 1
	return &a, nil
}

func (s *Store) ActivateAccount(id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`UPDATE accounts SET is_active = 0`); err != nil {
		return err
	}
	res, err := tx.Exec(`UPDATE accounts SET is_active = 1, updated_at = ? WHERE id = ?`, time.Now().Unix(), id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return tx.Commit()
}

func (s *Store) DeleteAccount(id string) error {
	_, err := s.db.Exec(`DELETE FROM accounts WHERE id = ?`, id)
	return err
}

func (s *Store) UpdateAccountTier(id, tier string) error {
	_, err := s.db.Exec(`UPDATE accounts SET tier = ?, updated_at = ? WHERE id = ?`, tier, time.Now().Unix(), id)
	return err
}

func (s *Store) ListWorkflows() ([]Workflow, error) {
	rows, err := s.db.Query(`SELECT id, name, description, category, recommended_gpu, graph_json, is_builtin, created_at, updated_at FROM workflows ORDER BY is_builtin DESC, updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []Workflow
	for rows.Next() {
		var w Workflow
		var builtin int
		if err := rows.Scan(&w.ID, &w.Name, &w.Description, &w.Category, &w.RecommendedGPU, &w.GraphJSON, &builtin, &w.CreatedAt, &w.UpdatedAt); err != nil {
			return nil, err
		}
		w.IsBuiltin = builtin == 1
		fields, _ := comfy.ParseWorkflowFields(w.GraphJSON)
		w.Fields = fields
		list = append(list, w)
	}
	return list, rows.Err()
}

func (s *Store) GetWorkflow(id string) (*Workflow, error) {
	var w Workflow
	var builtin int
	err := s.db.QueryRow(
		`SELECT id, name, description, category, recommended_gpu, graph_json, is_builtin, created_at, updated_at FROM workflows WHERE id = ?`, id,
	).Scan(&w.ID, &w.Name, &w.Description, &w.Category, &w.RecommendedGPU, &w.GraphJSON, &builtin, &w.CreatedAt, &w.UpdatedAt)
	if err != nil {
		return nil, err
	}
	w.IsBuiltin = builtin == 1
	w.Fields, _ = comfy.ParseWorkflowFields(w.GraphJSON)
	return &w, nil
}

func (s *Store) SaveWorkflow(w Workflow) error {
	now := time.Now().Unix()
	if w.CreatedAt == 0 {
		w.CreatedAt = now
	}
	_, err := s.db.Exec(
		`INSERT INTO workflows (id, name, description, category, recommended_gpu, graph_json, is_builtin, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, 0, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET
			name = excluded.name,
			description = excluded.description,
			category = excluded.category,
			recommended_gpu = excluded.recommended_gpu,
			graph_json = excluded.graph_json,
			updated_at = excluded.updated_at`,
		w.ID, w.Name, w.Description, w.Category, w.RecommendedGPU, w.GraphJSON, w.CreatedAt, now,
	)
	return err
}

func (s *Store) DeleteWorkflow(id string) error {
	_, err := s.db.Exec(`DELETE FROM workflows WHERE id = ? AND is_builtin = 0`, id)
	return err
}

func (s *Store) UpsertJob(j Job) error {
	now := time.Now().Unix()
	if j.CreatedAt == 0 {
		j.CreatedAt = now
	}
	j.UpdatedAt = now
	paramsBytes, _ := json.Marshal(j.Params)
	outputsBytes, _ := json.Marshal(j.Outputs)
	if len(paramsBytes) == 0 || string(paramsBytes) == "null" {
		paramsBytes = []byte("{}")
	}
	if len(outputsBytes) == 0 || string(outputsBytes) == "null" {
		outputsBytes = []byte("[]")
	}
	autoDestroyInt := 0
	if j.AutoDestroy {
		autoDestroyInt = 1
	}

	_, err := s.db.Exec(
		`INSERT INTO jobs (id, workflow_id, workflow_name, runtime_id, spec_id, auto_destroy, status, progress, current_node, params_json, outputs_json, error_msg, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET
			runtime_id = excluded.runtime_id,
			spec_id = excluded.spec_id,
			auto_destroy = excluded.auto_destroy,
			status = excluded.status,
			progress = excluded.progress,
			current_node = excluded.current_node,
			params_json = excluded.params_json,
			outputs_json = excluded.outputs_json,
			error_msg = excluded.error_msg,
			updated_at = excluded.updated_at`,
		j.ID, j.WorkflowID, j.WorkflowName, j.RuntimeID, j.SpecID, autoDestroyInt, j.Status, j.Progress, j.CurrentNode,
		string(paramsBytes), string(outputsBytes), j.ErrorMsg, j.CreatedAt, j.UpdatedAt,
	)
	return err
}

func (s *Store) ListJobs(limit int) ([]Job, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.Query(
		`SELECT id, workflow_id, workflow_name, runtime_id, spec_id, auto_destroy, status, progress, current_node, params_json, outputs_json, error_msg, created_at, updated_at
		 FROM jobs ORDER BY created_at DESC LIMIT ?`, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []Job
	for rows.Next() {
		var j Job
		var autoDestroyInt int
		var paramsStr, outputsStr string
		if err := rows.Scan(&j.ID, &j.WorkflowID, &j.WorkflowName, &j.RuntimeID, &j.SpecID, &autoDestroyInt, &j.Status, &j.Progress, &j.CurrentNode, &paramsStr, &outputsStr, &j.ErrorMsg, &j.CreatedAt, &j.UpdatedAt); err != nil {
			return nil, err
		}
		j.AutoDestroy = autoDestroyInt == 1
		_ = json.Unmarshal([]byte(paramsStr), &j.Params)
		_ = json.Unmarshal([]byte(outputsStr), &j.Outputs)
		if j.Params == nil {
			j.Params = map[string]any{}
		}
		if j.Outputs == nil {
			j.Outputs = []string{}
		}
		list = append(list, j)
	}
	return list, rows.Err()
}

func (s *Store) GetJob(id string) (*Job, error) {
	var j Job
	var autoDestroyInt int
	var paramsStr, outputsStr string
	err := s.db.QueryRow(
		`SELECT id, workflow_id, workflow_name, runtime_id, spec_id, auto_destroy, status, progress, current_node, params_json, outputs_json, error_msg, created_at, updated_at
		 FROM jobs WHERE id = ?`, id,
	).Scan(&j.ID, &j.WorkflowID, &j.WorkflowName, &j.RuntimeID, &j.SpecID, &autoDestroyInt, &j.Status, &j.Progress, &j.CurrentNode, &paramsStr, &outputsStr, &j.ErrorMsg, &j.CreatedAt, &j.UpdatedAt)
	if err != nil {
		return nil, err
	}
	j.AutoDestroy = autoDestroyInt == 1
	_ = json.Unmarshal([]byte(paramsStr), &j.Params)
	_ = json.Unmarshal([]byte(outputsStr), &j.Outputs)
	return &j, nil
}
