package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/zhenyueyue/Blaco/internal/comfy"
	"github.com/zhenyueyue/Blaco/internal/provider"
	"github.com/zhenyueyue/Blaco/internal/store"
)

// Event is pushed over Server-Sent Events (SSE) to connected web/mobile clients.
type Event struct {
	Type    string `json:"type"`
	Payload any    `json:"payload"`
}

// Service coordinates task-driven Colab auto-provisioning, job execution,
// automatic post-queue teardown, idle watchdog, and live SSE broadcasts.
type Service struct {
	store    *store.Store
	getProv  func() provider.Provider
	jobQueue chan queuedJob

	mu        sync.RWMutex
	subs      map[chan []byte]struct{}
	jobCancel map[string]context.CancelFunc
}

type queuedJob struct {
	Job       store.Job
	GraphJSON string
	Params    map[string]any
}

func New(st *store.Store, getProv func() provider.Provider) *Service {
	return &Service{
		store:     st,
		getProv:   getProv,
		jobQueue:  make(chan queuedJob, 64),
		subs:      make(map[chan []byte]struct{}),
		jobCancel: make(map[string]context.CancelFunc),
	}
}

// Start launches the lightweight worker and idle-watchdog goroutines inside the same Go binary.
func (s *Service) Start(ctx context.Context) {
	go s.runWorker(ctx)
	go s.runWatchdog(ctx)
}

func (s *Service) Subscribe() (chan []byte, func()) {
	ch := make(chan []byte, 32)
	s.mu.Lock()
	s.subs[ch] = struct{}{}
	s.mu.Unlock()
	return ch, func() {
		s.mu.Lock()
		delete(s.subs, ch)
		s.mu.Unlock()
	}
}

func (s *Service) Broadcast(eventType string, payload any) {
	b, err := json.Marshal(Event{Type: eventType, Payload: payload})
	if err != nil {
		return
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for ch := range s.subs {
		select {
		case ch <- b:
		default:
			// Drop if client is slow to keep server memory strictly bounded.
		}
	}
}

// EnqueueJob validates and patches a workflow, persists the job, and queues it.
// If no runtime is currently active, the worker will automatically provision one using specID.
func (s *Service) EnqueueJob(runtimeID, specID, workflowID string, autoDestroy bool, params map[string]any) (*store.Job, error) {
	wf, err := s.store.GetWorkflow(workflowID)
	if err != nil {
		return nil, fmt.Errorf("workflow not found: %w", err)
	}
	patchedJSON, resolvedParams, err := comfy.PatchWorkflow(wf.GraphJSON, params)
	if err != nil {
		return nil, err
	}

	job := store.Job{
		ID:           "job-" + uuid.NewString()[:8],
		WorkflowID:   wf.ID,
		WorkflowName: wf.Name,
		RuntimeID:    runtimeID,
		SpecID:       specID,
		AutoDestroy:  autoDestroy,
		Status:       "queued",
		Progress:     0,
		CurrentNode:  "Queued",
		Params:       resolvedParams,
		Outputs:      []string{},
		CreatedAt:    time.Now().Unix(),
		UpdatedAt:    time.Now().Unix(),
	}
	if err := s.store.UpsertJob(job); err != nil {
		return nil, err
	}
	s.Broadcast("job_update", job)

	select {
	case s.jobQueue <- queuedJob{Job: job, GraphJSON: patchedJSON, Params: resolvedParams}:
		return &job, nil
	default:
		job.Status = "failed"
		job.ErrorMsg = "job queue full"
		_ = s.store.UpsertJob(job)
		return nil, errors.New("job queue is full")
	}
}

func (s *Service) CancelJob(ctx context.Context, jobID string) error {
	s.mu.Lock()
	cancel, running := s.jobCancel[jobID]
	s.mu.Unlock()
	if running {
		cancel()
	}
	j, err := s.store.GetJob(jobID)
	if err != nil {
		return err
	}
	if j.RuntimeID != "" {
		_ = s.getProv().Interrupt(ctx, j.RuntimeID)
	}
	if j.Status == "queued" || j.Status == "running" {
		j.Status = "canceled"
		j.CurrentNode = "Canceled"
		_ = s.store.UpsertJob(*j)
		s.Broadcast("job_update", *j)
	}
	return nil
}

func (s *Service) runWorker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case item := <-s.jobQueue:
			s.executeJob(ctx, item)
		}
	}
}

func (s *Service) executeJob(parentCtx context.Context, item queuedJob) {
	// Skip if canceled while sitting in queue.
	if latest, err := s.store.GetJob(item.Job.ID); err == nil && latest.Status == "canceled" {
		return
	}

	jobCtx, cancel := context.WithCancel(parentCtx)
	s.mu.Lock()
	s.jobCancel[item.Job.ID] = cancel
	s.mu.Unlock()
	defer func() {
		cancel()
		s.mu.Lock()
		delete(s.jobCancel, item.Job.ID)
		s.mu.Unlock()
	}()

	prov := s.getProv()
	rtID := item.Job.RuntimeID

	// 1. Try to reuse an existing ready runtime (preferring matching specID if provided).
	if rtID == "" {
		if runtimes, err := prov.ListRuntimes(jobCtx); err == nil {
			for _, rt := range runtimes {
				if rt.ComfyReady && (rt.State == "ready" || rt.State == "busy") {
					if item.Job.SpecID == "" || rt.SpecID == item.Job.SpecID {
						rtID = rt.ID
						break
					}
				}
			}
			// Fallback to any ready GPU runtime if exact spec wasn't matched.
			if rtID == "" {
				for _, rt := range runtimes {
					if rt.ComfyReady && (rt.State == "ready" || rt.State == "busy") && rt.Accelerator != "CPU" {
						rtID = rt.ID
						break
					}
				}
			}
		}
	}

	// 2. Task-driven Auto-Boot: if no runtime is alive, provision one automatically now!
	if rtID == "" {
		item.Job.Status = "running"
		item.Job.Progress = 3
		item.Job.CurrentNode = "Auto-booting Colab GPU..."
		_ = s.store.UpsertJob(item.Job)
		s.Broadcast("job_update", item.Job)

		bootCtx, bootCancel := context.WithTimeout(jobCtx, 5*time.Minute)
		rt, err := prov.CreateRuntime(bootCtx, provider.CreateRuntimeRequest{
			SpecID: item.Job.SpecID,
		}, func(entry provider.BootLogEntry) {
			s.Broadcast("runtime_log", map[string]any{"entry": entry})
			item.Job.CurrentNode = entry.Message
			if item.Job.Progress < 12 {
				item.Job.Progress += 2
			}
			_ = s.store.UpsertJob(item.Job)
			s.Broadcast("job_update", item.Job)
		})
		bootCancel()
		if err != nil {
			if latest, lerr := s.store.GetJob(item.Job.ID); lerr == nil && latest.Status == "canceled" {
				return
			}
			item.Job.Status = "failed"
			item.Job.ErrorMsg = "Auto-boot failed: " + err.Error()
			_ = s.store.UpsertJob(item.Job)
			s.Broadcast("job_update", item.Job)
			return
		}
		rtID = rt.ID
		if list, err := prov.ListRuntimes(context.Background()); err == nil {
			s.Broadcast("runtimes_sync", list)
		}
	}

	// 3. Dispatch workflow to ComfyUI on the live runtime.
	item.Job.RuntimeID = rtID
	item.Job.Status = "running"
	if item.Job.Progress < 12 {
		item.Job.Progress = 12
	}
	item.Job.CurrentNode = "Dispatching to ComfyUI"
	_ = s.store.UpsertJob(item.Job)
	s.Broadcast("job_update", item.Job)

	outputs, err := prov.ExecutePrompt(jobCtx, rtID, item.Job.ID, item.GraphJSON, item.Params, func(u provider.PromptUpdate) {
		item.Job.Progress = u.Progress
		item.Job.CurrentNode = u.CurrentNode
		if len(u.Outputs) > 0 {
			item.Job.Outputs = u.Outputs
		}
		_ = s.store.UpsertJob(item.Job)
		s.Broadcast("job_update", item.Job)
	})
	if err != nil {
		if latest, lerr := s.store.GetJob(item.Job.ID); lerr == nil && latest.Status == "canceled" {
			return
		}
		item.Job.Status = "failed"
		item.Job.ErrorMsg = err.Error()
		_ = s.store.UpsertJob(item.Job)
		s.Broadcast("job_update", item.Job)
		return
	}

	item.Job.Status = "completed"
	item.Job.Progress = 100
	item.Job.CurrentNode = "Saved to Drive"
	item.Job.Outputs = outputs
	_ = s.store.UpsertJob(item.Job)
	s.Broadcast("job_update", item.Job)
	s.Broadcast("drive_updated", map[string]string{"category": "output"})

	// 4. Auto-Destroy after queue drains (zero idle CU burn!).
	if item.Job.AutoDestroy && len(s.jobQueue) == 0 {
		log.Printf("[scheduler] job %s completed and queue is empty; auto-destroying runtime %s to save CU", item.Job.ID, rtID)
		if err := prov.DeleteRuntime(context.Background(), rtID); err != nil {
			log.Printf("[scheduler] auto-destroy runtime %s error: %v", rtID, err)
		} else {
			s.Broadcast("runtime_destroyed", map[string]string{
				"id":     rtID,
				"reason": "job_completed",
			})
			if list, err := prov.ListRuntimes(context.Background()); err == nil {
				s.Broadcast("runtimes_sync", list)
			}
		}
	}
}

func (s *Service) runWatchdog(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			prov := s.getProv()
			runtimes, err := prov.ListRuntimes(ctx)
			if err != nil || len(runtimes) == 0 {
				continue
			}
			for _, rt := range runtimes {
				if rt.State == "ready" && rt.IdleTimeoutSec > 0 && rt.IdleRemainingSec <= 0 {
					log.Printf("[watchdog] runtime %s exceeded idle timeout (%ds), auto-destroying to save CU", rt.ID, rt.IdleTimeoutSec)
					if err := prov.DeleteRuntime(ctx, rt.ID); err != nil {
						log.Printf("[watchdog] delete runtime %s error: %v", rt.ID, err)
					} else {
						s.Broadcast("runtime_destroyed", map[string]string{
							"id":     rt.ID,
							"reason": "idle_timeout",
						})
					}
				}
			}
			if updated, err := prov.ListRuntimes(ctx); err == nil {
				s.Broadcast("runtimes_sync", updated)
			}
		}
	}
}
