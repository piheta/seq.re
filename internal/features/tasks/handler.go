package tasks

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/dgraph-io/badger/v4"
	"github.com/piheta/apicore/apierr"
	"github.com/piheta/apicore/response"
	"github.com/piheta/seq.re/config"
	"github.com/piheta/seq.re/internal/shared"
)

type TaskListHandler struct {
	taskListService *TaskListService
	templateService *shared.TemplateService
}

func NewTaskListHandler(taskListService *TaskListService, templateService *shared.TemplateService) *TaskListHandler {
	return &TaskListHandler{
		taskListService: taskListService,
		templateService: templateService,
	}
}

// CreateTaskList creates a new task list
// @Summary Create a task list
// @Description Creates a task list blob (optionally client-side encrypted) and returns its unguessable ID
// @Tags tasks
// @Accept json
// @Produce json
// @Param tasklist body CreateTaskListRequest true "Task list data and encryption options"
// @Success 201 {object} TaskListMetaResponse
// @Failure 400 "Invalid request"
// @Failure 500 "Internal server error"
// @Router /api/tasks [post]
func (h *TaskListHandler) CreateTaskList(w http.ResponseWriter, r *http.Request) error {
	var req CreateTaskListRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		return apierr.NewError(400, "invalid_request", "Failed to parse request body")
	}

	if err := shared.Validate.Struct(req); err != nil {
		return apierr.NewError(400, "validation", err.Error())
	}

	if req.Encrypted && (req.Salt == "" || req.KDFIterations == 0) {
		return apierr.NewError(400, "validation", "Encrypted lists require salt and kdfIterations")
	}
	if !req.Encrypted && (req.Salt != "" || req.KDFIterations != 0) {
		return apierr.NewError(400, "validation", "Unencrypted lists must not set salt or kdfIterations")
	}

	list, err := h.taskListService.CreateTaskList(req.Data, req.Encrypted, req.Salt, req.KDFIterations)
	if err != nil {
		return err
	}

	listURL := fmt.Sprintf("%s%s/t/%s", config.Config.RedirectHost, config.Config.RedirectPort, list.ID)

	return response.JSON(w, 201, TaskListMetaResponse{
		ID:        list.ID,
		URL:       listURL,
		Version:   list.Version,
		ExpiresAt: list.ExpiresAt.UTC().Format(time.RFC3339),
	})
}

// GetTaskList returns the task list blob and its current version
// @Summary Get task list by ID
// @Description Returns the task list data (opaque ciphertext if encrypted) with version for optimistic concurrency
// @Tags tasks
// @Produce json
// @Param id path string true "Task list ID (21 characters)"
// @Success 200 {object} TaskListResponse
// @Failure 404
// @Failure 422
// @Router /api/tasks/{id} [get]
func (h *TaskListHandler) GetTaskList(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")

	if len(id) != IDLength {
		return apierr.NewError(422, "validation", "Invalid task list id")
	}

	list, err := h.taskListService.GetTaskList(id)
	if err != nil {
		return apierr.NewError(404, "not_found", "Task list not found")
	}

	w.Header().Set("Cache-Control", "no-store")
	return response.JSON(w, 200, TaskListResponse{
		ID:            list.ID,
		Data:          list.Data,
		Encrypted:     list.Encrypted,
		Salt:          list.Salt,
		KDFIterations: list.KDFIterations,
		Version:       list.Version,
		ExpiresAt:     list.ExpiresAt.UTC().Format(time.RFC3339),
	})
}

// SaveTaskList replaces the task list blob if the expected version matches
// @Summary Save task list
// @Description Saves the task list data with optimistic concurrency; refreshes the 90-day expiry
// @Tags tasks
// @Accept json
// @Produce json
// @Param id path string true "Task list ID (21 characters)"
// @Param tasklist body SaveTaskListRequest true "New data and the version it was based on"
// @Success 200 {object} TaskListMetaResponse
// @Failure 404
// @Failure 409 "Version conflict - list was modified by another device"
// @Failure 422
// @Router /api/tasks/{id} [put]
func (h *TaskListHandler) SaveTaskList(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")

	if len(id) != IDLength {
		return apierr.NewError(422, "validation", "Invalid task list id")
	}

	var req SaveTaskListRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		return apierr.NewError(400, "invalid_request", "Failed to parse request body")
	}

	if err := shared.Validate.Struct(req); err != nil {
		return apierr.NewError(400, "validation", err.Error())
	}

	list, err := h.taskListService.SaveTaskList(id, req.Version, req.Data)
	if err != nil {
		switch {
		case errors.Is(err, ErrVersionConflict), errors.Is(err, badger.ErrConflict):
			return apierr.NewError(409, "version_conflict", "List was modified by another device")
		case errors.Is(err, badger.ErrKeyNotFound):
			return apierr.NewError(404, "not_found", "Task list not found")
		default:
			return err
		}
	}

	w.Header().Set("Cache-Control", "no-store")
	return response.JSON(w, 200, TaskListMetaResponse{
		ID:        list.ID,
		Version:   list.Version,
		ExpiresAt: list.ExpiresAt.UTC().Format(time.RFC3339),
	})
}

// ServeTasksPage renders the task list web app
// @Summary Task list page
// @Description Serves the task list web app with the list data embedded
// @Tags tasks
// @Produce html
// @Param id path string true "Task list ID (21 characters)"
// @Success 200 {string} string "HTML page"
// @Failure 404
// @Failure 422
// @Router /t/{id} [get]
func (h *TaskListHandler) ServeTasksPage(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")

	if len(id) != IDLength {
		return shared.MapError(w, r, apierr.NewError(422, "validation", "Invalid task list id"), h.templateService)
	}

	list, err := h.taskListService.GetTaskList(id)
	if err != nil {
		return shared.MapError(w, r, apierr.NewError(404, "not_found", "Task list not found or expired"), h.templateService)
	}

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// ListVersion, not Version: the footer's Version is the seq.re build.
	data := map[string]any{
		"ID":            list.ID,
		"Data":          list.Data,
		"Encrypted":     list.Encrypted,
		"Salt":          list.Salt,
		"KDFIterations": list.KDFIterations,
		"ListVersion":   list.Version,
		"ExpiresAt":     list.ExpiresAt.UTC().Format(time.RFC3339),
	}
	return h.templateService.RenderTasksPage(w, data)
}
