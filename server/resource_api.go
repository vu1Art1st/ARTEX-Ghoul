package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Autumn-27/artex/resource"
)

const resourceReviewBodyLimit = 16 << 10

func (s *Server) resourceManager(w http.ResponseWriter) *resource.Manager {
	if s == nil || s.m == nil || s.m.resources == nil {
		writeErr(w, http.StatusServiceUnavailable, "资源回收台账未初始化")
		return nil
	}
	return s.m.resources
}

func resourceReviewTarget(r *http.Request) string {
	if ref := strings.TrimSpace(r.URL.Query().Get("ref")); ref != "" {
		return ref
	}
	return strings.TrimSpace(r.PathValue("id"))
}

func writeResourceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, resource.ErrResourceNotFound), errors.Is(err, resource.ErrActionNotFound):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, resource.ErrResourceConflict), errors.Is(err, resource.ErrActionAlreadyEnded), errors.Is(err, resource.ErrActionExists):
		writeErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, resource.ErrInvalidResource), errors.Is(err, resource.ErrInvalidAction), errors.Is(err, resource.ErrInvalidRevocation):
		writeErr(w, http.StatusBadRequest, err.Error())
	default:
		writeErr(w, http.StatusInternalServerError, err.Error())
	}
}

func decodeOptionalResourceBody(w http.ResponseWriter, r *http.Request, v any) error {
	if r.Body == nil {
		return nil
	}
	r.Body = http.MaxBytesReader(w, r.Body, resourceReviewBodyLimit)
	err := decode(r, v)
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

// GET /api/resources/review
func (s *Server) resourceReviewList(w http.ResponseWriter, r *http.Request) {
	rm := s.resourceManager(w)
	if rm == nil {
		return
	}
	writeJSON(w, http.StatusOK, rm.Report())
}

// GET /api/resources/review/{id} (or ?ref=<review-ref>)
func (s *Server) resourceReviewGet(w http.ResponseWriter, r *http.Request) {
	rm := s.resourceManager(w)
	if rm == nil {
		return
	}
	target := resourceReviewTarget(r)
	if target == "" {
		writeErr(w, http.StatusBadRequest, "缺少资源或复核条目 id")
		return
	}
	item, ok := rm.Review(target)
	if !ok {
		writeErr(w, http.StatusNotFound, "复核条目不存在")
		return
	}
	writeJSON(w, http.StatusOK, item)
}

// POST /api/resources/review/{id}/retry
func (s *Server) resourceReviewRetry(w http.ResponseWriter, r *http.Request) {
	rm := s.resourceManager(w)
	if rm == nil {
		return
	}
	target := resourceReviewTarget(r)
	if target == "" {
		writeErr(w, http.StatusBadRequest, "缺少复核条目 id")
		return
	}
	item, ok := rm.Review(target)
	if !ok {
		writeErr(w, http.StatusNotFound, "复核条目不存在")
		return
	}
	if item.Type != "resource" {
		writeErr(w, http.StatusBadRequest, "只有资源条目支持重试释放")
		return
	}
	var req struct {
		Reason string `json:"reason"`
		Actor  string `json:"actor"`
	}
	if err := decodeOptionalResourceBody(w, r, &req); err != nil {
		writeJSONBodyError(w, err)
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		reason = "manual release retry"
	}
	if actor := strings.TrimSpace(req.Actor); actor != "" {
		reason += " (actor=" + actor + ")"
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	out, err := rm.RetryRelease(ctx, item.ID, reason)
	if err != nil {
		if errors.Is(err, resource.ErrReleaseFailed) {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "outcome": out})
			return
		}
		writeResourceError(w, err)
		return
	}
	if out.Skipped {
		writeJSON(w, http.StatusConflict, map[string]any{"error": out.SkipReason, "outcome": out})
		return
	}
	updated, _ := rm.Review(item.ID)
	writeJSON(w, http.StatusOK, map[string]any{"outcome": out, "item": updated})
}

// POST /api/resources/review/{id}/resolve
func (s *Server) resourceReviewResolve(w http.ResponseWriter, r *http.Request) {
	rm := s.resourceManager(w)
	if rm == nil {
		return
	}
	target := resourceReviewTarget(r)
	if target == "" {
		writeErr(w, http.StatusBadRequest, "缺少复核条目 id")
		return
	}
	item, ok := rm.Review(target)
	if !ok {
		writeErr(w, http.StatusNotFound, "复核条目不存在")
		return
	}
	var req struct {
		Status   string `json:"status"`
		Released *bool  `json:"released"`
		Reviewer string `json:"reviewer"`
		Note     string `json:"note"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, resourceReviewBodyLimit)
	if err := decode(r, &req); err != nil {
		writeJSONBodyError(w, err)
		return
	}
	reviewer := strings.TrimSpace(req.Reviewer)
	if reviewer == "" {
		reviewer = "operator"
	}
	note := strings.TrimSpace(req.Note)
	switch item.Type {
	case "action":
		status := resource.ActionStatus(strings.ToLower(strings.TrimSpace(req.Status)))
		if status != resource.ActionCompleted && status != resource.ActionFailed {
			writeErr(w, http.StatusBadRequest, "action 复核需要 status=completed|failed")
			return
		}
		reason := note
		if reason == "" {
			reason = "confirmed by " + reviewer
		} else {
			reason = reviewer + ": " + reason
		}
		if err := rm.ResolveAction(item.ID, status, reason); err != nil {
			writeResourceError(w, err)
			return
		}
	case "resource":
		if req.Released == nil {
			writeErr(w, http.StatusBadRequest, "resource 复核需要 released=true|false")
			return
		}
		if item.State != string(resource.StateUncertain) {
			writeErr(w, http.StatusConflict, "只有 release_uncertain 资源需要 resolve；失败项请用 retry，归属不明项请用 assign-owner")
			return
		}
		if err := rm.ResolveUncertainRelease(item.ID, *req.Released, reviewer, note); err != nil {
			writeResourceError(w, err)
			return
		}
	default:
		writeErr(w, http.StatusBadRequest, "不支持的复核条目类型")
		return
	}
	updated, _ := rm.Review(item.ID)
	writeJSON(w, http.StatusOK, updated)
}

// POST /api/resources/review/{id}/assign-owner
func (s *Server) resourceReviewAssignOwner(w http.ResponseWriter, r *http.Request) {
	rm := s.resourceManager(w)
	if rm == nil {
		return
	}
	target := resourceReviewTarget(r)
	if target == "" {
		writeErr(w, http.StatusBadRequest, "缺少复核条目 id")
		return
	}
	item, ok := rm.Review(target)
	if !ok {
		writeErr(w, http.StatusNotFound, "复核条目不存在")
		return
	}
	if item.Type != "resource" {
		writeErr(w, http.StatusBadRequest, "只有资源条目支持归属复核")
		return
	}
	var req struct {
		OwnerKind   string `json:"owner_kind"`
		OwnerID     string `json:"owner_id"`
		Responsible string `json:"responsible"`
		Actor       string `json:"actor"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, resourceReviewBodyLimit)
	if err := decode(r, &req); err != nil {
		writeJSONBodyError(w, err)
		return
	}
	owner := resource.Owner{Kind: strings.TrimSpace(req.OwnerKind), ID: strings.TrimSpace(req.OwnerID)}
	if !owner.Valid() {
		writeErr(w, http.StatusBadRequest, "owner_kind 和 owner_id 必填")
		return
	}
	if err := rm.AssignOwner(item.ID, owner, req.Responsible, strings.TrimSpace(req.Actor)); err != nil {
		writeResourceError(w, err)
		return
	}
	updated, _ := rm.Review(item.ID)
	writeJSON(w, http.StatusOK, updated)
}
