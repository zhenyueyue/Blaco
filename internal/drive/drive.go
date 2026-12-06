package drive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/zhenyueyue/Blaco/internal/provider"
	"golang.org/x/oauth2"
)

const driveAPIBase = "https://www.googleapis.com/drive/v3"
const driveUploadBase = "https://www.googleapis.com/upload/drive/v3"

// Client talks directly to Google Drive API v3 without buffering large binaries in RAM.
type Client struct {
	rootFolderName string
	apiBase        string
	uploadBase     string
	mu             sync.Mutex
	folderCache    map[string]string // key: "root" or "models/checkpoints" -> folderID
}

func NewClient(rootFolderName string) *Client {
	return NewClientWithEndpoints(rootFolderName, driveAPIBase, driveUploadBase)
}

func NewClientWithEndpoints(rootFolderName, apiBase, uploadBase string) *Client {
	if strings.TrimSpace(rootFolderName) == "" {
		rootFolderName = "Blaco"
	}
	return &Client{
		rootFolderName: rootFolderName,
		apiBase:        strings.TrimRight(apiBase, "/"),
		uploadBase:     strings.TrimRight(uploadBase, "/"),
		folderCache:    make(map[string]string),
	}
}

func (c *Client) httpClient(ctx context.Context, ts oauth2.TokenSource) *http.Client {
	return oauth2.NewClient(ctx, ts)
}

func (c *Client) ensureFolder(ctx context.Context, hc *http.Client, parentID, name string) (string, error) {
	cacheKey := parentID + "/" + name
	c.mu.Lock()
	if id, ok := c.folderCache[cacheKey]; ok {
		c.mu.Unlock()
		return id, nil
	}
	c.mu.Unlock()

	escaped := strings.ReplaceAll(name, "'", "\\'")
	q := fmt.Sprintf("name = '%s' and mimeType = 'application/vnd.google-apps.folder' and trashed = false", escaped)
	if parentID != "" {
		q += fmt.Sprintf(" and '%s' in parents", parentID)
	} else {
		q += " and 'root' in parents"
	}

	reqURL := fmt.Sprintf("%s/files?q=%s&fields=files(id,name)&pageSize=1", c.apiBase, url.QueryEscape(q))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", fmt.Errorf("drive list folder (%d): %s", resp.StatusCode, string(body))
	}

	var list struct {
		Files []struct {
			ID string `json:"id"`
		} `json:"files"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		return "", err
	}
	if len(list.Files) > 0 {
		id := list.Files[0].ID
		c.mu.Lock()
		c.folderCache[cacheKey] = id
		c.mu.Unlock()
		return id, nil
	}

	// Create folder if missing.
	meta := map[string]any{
		"name":     name,
		"mimeType": "application/vnd.google-apps.folder",
	}
	if parentID != "" {
		meta["parents"] = []string{parentID}
	}
	bodyBytes, _ := json.Marshal(meta)
	createReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.apiBase+"/files?fields=id", bytes.NewReader(bodyBytes))
	if err != nil {
		return "", err
	}
	createReq.Header.Set("Content-Type", "application/json")
	createResp, err := hc.Do(createReq)
	if err != nil {
		return "", err
	}
	defer createResp.Body.Close()
	if createResp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(createResp.Body, 4096))
		return "", fmt.Errorf("drive create folder (%d): %s", createResp.StatusCode, string(b))
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(createResp.Body).Decode(&created); err != nil {
		return "", err
	}
	c.mu.Lock()
	c.folderCache[cacheKey] = created.ID
	c.mu.Unlock()
	return created.ID, nil
}

func (c *Client) ensureCategoryPath(ctx context.Context, hc *http.Client, category, subdir string) (string, error) {
	rootID, err := c.ensureFolder(ctx, hc, "", c.rootFolderName)
	if err != nil {
		return "", err
	}
	catID, err := c.ensureFolder(ctx, hc, rootID, category)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(subdir) == "" {
		return catID, nil
	}
	cur := catID
	for _, seg := range strings.Split(strings.Trim(subdir, "/"), "/") {
		if seg == "" || seg == "." || seg == ".." {
			continue
		}
		cur, err = c.ensureFolder(ctx, hc, cur, seg)
		if err != nil {
			return "", err
		}
	}
	return cur, nil
}

// ListFiles lists files inside /MyDrive/<root>/<category> (including 1 level of subdirs for models).
func (c *Client) ListFiles(ctx context.Context, ts oauth2.TokenSource, category string) ([]provider.DriveFile, error) {
	hc := c.httpClient(ctx, ts)
	catID, err := c.ensureCategoryPath(ctx, hc, category, "")
	if err != nil {
		return nil, err
	}

	var out []provider.DriveFile
	if category == "models" {
		// List standard ComfyUI model subdirectories cleanly.
		for _, sub := range []string{"checkpoints", "loras", "unet", "vae", "controlnet", "clip", "embeddings", "upscale_models"} {
			subID, err := c.ensureFolder(ctx, hc, catID, sub)
			if err != nil {
				continue
			}
			files, err := c.listFolderFiles(ctx, hc, subID, category, sub)
			if err == nil {
				out = append(out, files...)
			}
		}
		return out, nil
	}

	return c.listFolderFiles(ctx, hc, catID, category, "")
}

func (c *Client) listFolderFiles(ctx context.Context, hc *http.Client, folderID, category, subdir string) ([]provider.DriveFile, error) {
	q := fmt.Sprintf("'%s' in parents and mimeType != 'application/vnd.google-apps.folder' and trashed = false", folderID)
	reqURL := fmt.Sprintf("%s/files?q=%s&orderBy=modifiedTime%%20desc&pageSize=100&fields=files(id,name,size,mimeType,modifiedTime)", c.apiBase, url.QueryEscape(q))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("drive list files (%d): %s", resp.StatusCode, string(b))
	}

	var payload struct {
		Files []struct {
			ID           string `json:"id"`
			Name         string `json:"name"`
			Size         int64  `json:"size,string"`
			MimeType     string `json:"mimeType"`
			ModifiedTime string `json:"modifiedTime"`
		} `json:"files"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}

	res := make([]provider.DriveFile, 0, len(payload.Files))
	for _, f := range payload.Files {
		modUnix := time.Now().Unix()
		if t, err := time.Parse(time.RFC3339, f.ModifiedTime); err == nil {
			modUnix = t.Unix()
		}
		res = append(res, provider.DriveFile{
			ID:         f.ID,
			Name:       f.Name,
			Category:   category,
			Subdir:     subdir,
			SizeBytes:  f.Size,
			MimeType:   f.MimeType,
			ModifiedAt: modUnix,
			ContentURL: "/api/v1/drive/content/" + url.PathEscape(f.ID),
		})
	}
	return res, nil
}

// UploadFile streams a multipart upload into /MyDrive/<root>/<category>/<subdir>/<filename>.
func (c *Client) UploadFile(ctx context.Context, ts oauth2.TokenSource, category, subdir, filename, mimeType string, r io.Reader) (*provider.DriveFile, error) {
	if filename == "" {
		return nil, errors.New("filename is required")
	}
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	hc := c.httpClient(ctx, ts)
	parentID, err := c.ensureCategoryPath(ctx, hc, category, subdir)
	if err != nil {
		return nil, err
	}

	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)

	go func() {
		defer pw.Close()
		metaHeader := textproto.MIMEHeader{}
		metaHeader.Set("Content-Type", "application/json; charset=UTF-8")
		partMeta, err := mw.CreatePart(metaHeader)
		if err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		metaBytes, _ := json.Marshal(map[string]any{
			"name":    filename,
			"parents": []string{parentID},
		})
		if _, err := partMeta.Write(metaBytes); err != nil {
			_ = pw.CloseWithError(err)
			return
		}

		mediaHeader := textproto.MIMEHeader{}
		mediaHeader.Set("Content-Type", mimeType)
		partMedia, err := mw.CreatePart(mediaHeader)
		if err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		if _, err := io.Copy(partMedia, r); err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		_ = mw.Close()
	}()

	uploadURL := c.uploadBase + "/files?uploadType=multipart&fields=id,name,size,mimeType,modifiedTime"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, uploadURL, pr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "multipart/related; boundary="+mw.Boundary())

	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("drive upload (%d): %s", resp.StatusCode, string(b))
	}
	var created struct {
		ID           string `json:"id"`
		Name         string `json:"name"`
		Size         int64  `json:"size,string"`
		MimeType     string `json:"mimeType"`
		ModifiedTime string `json:"modifiedTime"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil {
		return nil, err
	}
	return &provider.DriveFile{
		ID:         created.ID,
		Name:       created.Name,
		Category:   category,
		Subdir:     subdir,
		SizeBytes:  created.Size,
		MimeType:   created.MimeType,
		ModifiedAt: time.Now().Unix(),
		ContentURL: "/api/v1/drive/content/" + url.PathEscape(created.ID),
	}, nil
}

// OpenFile returns a streaming reader directly from Google Drive (zero full-file RAM buffering).
func (c *Client) OpenFile(ctx context.Context, ts oauth2.TokenSource, fileID string) (io.ReadCloser, string, string, error) {
	hc := c.httpClient(ctx, ts)

	metaReq, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/files/%s?fields=name,mimeType", c.apiBase, url.PathEscape(fileID)), nil)
	if err != nil {
		return nil, "", "", err
	}
	metaResp, err := hc.Do(metaReq)
	if err != nil {
		return nil, "", "", err
	}
	defer metaResp.Body.Close()
	if metaResp.StatusCode >= 400 {
		return nil, "", "", fmt.Errorf("drive metadata failed (%d)", metaResp.StatusCode)
	}
	var meta struct {
		Name     string `json:"name"`
		MimeType string `json:"mimeType"`
	}
	if err := json.NewDecoder(metaResp.Body).Decode(&meta); err != nil {
		return nil, "", "", err
	}

	dlReq, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/files/%s?alt=media", c.apiBase, url.PathEscape(fileID)), nil)
	if err != nil {
		return nil, "", "", err
	}
	dlResp, err := hc.Do(dlReq)
	if err != nil {
		return nil, "", "", err
	}
	if dlResp.StatusCode >= 400 {
		_ = dlResp.Body.Close()
		return nil, "", "", fmt.Errorf("drive download failed (%d)", dlResp.StatusCode)
	}
	return dlResp.Body, meta.Name, meta.MimeType, nil
}

func (c *Client) DeleteFile(ctx context.Context, ts oauth2.TokenSource, fileID string) error {
	hc := c.httpClient(ctx, ts)
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, fmt.Sprintf("%s/files/%s", c.apiBase, url.PathEscape(fileID)), nil)
	if err != nil {
		return err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("drive delete failed (%d)", resp.StatusCode)
	}
	return nil
}
