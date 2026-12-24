package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/Autumn-27/artex/toolcatalog"
)

// Tool Catalog HTTP surface (B3).
//
// Catalog installs are explicit and synchronous: the request only carries
// {confirm, force}; URLs, commands and destination paths come exclusively from
// validated manifests under the catalog directory. Unknown JSON fields are
// rejected so a client cannot smuggle url/command/path parameters.
//
// Path resolution:
//
//	catalog dir : GHOUL_TOOL_CATALOG_DIR > ./packaging/tool-catalog (if it exists)
//	              > <dataDir>/tool-catalog
//	install root: GHOUL_TOOL_CATALOG_ROOT > <dataDir>/tools
//	state       : <dataDir>/.catalog/<name>.json
//	source cache: <dataDir>/tool-catalog-cache
const toolCatalogDefaultBodyLimit = 16 << 10

var toolCatalogNameRE = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$")

// toolCatalogRoutes registers the Tool Catalog endpoints. The caller wraps the
// mux with the normal auth middleware (lead wires this in server.go); a
// disabled catalog answers 404 for every endpoint.
func (s *Server) toolCatalogRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/tools/catalog", s.toolCatalogList)
	mux.HandleFunc("GET /api/tools/catalog/{name}", s.toolCatalogStatus)
	mux.HandleFunc("POST /api/tools/catalog/{name}/install", s.toolCatalogInstall)
	mux.HandleFunc("POST /api/tools/catalog/{name}/verify", s.toolCatalogVerify)
}

// toolCatalogDataDir returns the explicit server data directory (empty when
// the Server was constructed without one). Path resolution itself lives in
// toolcatalog.ResolveOptions so the HTTP layer and ghoul doctor agree.
func (s *Server) toolCatalogDataDir() string {
	if s != nil {
		if v := strings.TrimSpace(s.dataDir); v != "" {
			return v
		}
		if s.m != nil {
			if v := strings.TrimSpace(s.m.dir); v != "" {
				return v
			}
		}
	}
	return ""
}

// toolCatalogOptions resolves the effective Catalog configuration from env,
// settings and the server data directory. It delegates the path layout to
// toolcatalog.ResolveOptions so the HTTP layer and ghoul doctor agree. Called
// per request so settings changes (source-build switch) and manifest edits take
// effect immediately.
func (s *Server) toolCatalogOptions() toolcatalog.Options {
	return toolcatalog.ResolveOptions(s.toolCatalogDataDir(), s.toolCatalogSourceBuildEnabled())
}

// toolCatalog builds a fresh Catalog view for the current request.
func (s *Server) toolCatalog() *toolcatalog.Catalog {
	return toolcatalog.New(s.toolCatalogOptions())
}

// toolCatalogSummary returns the list payload shared by the HTTP list endpoint,
// the status Agent tool and hostenv/tool_probe wiring.
func (s *Server) toolCatalogSummary(ctx context.Context) (map[string]any, error) {
	items, err := s.toolCatalog().List(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"items":               items,
		"sourceBuildEnabled":  s.toolCatalogSourceBuildEnabled(),
		"agentInstallEnabled": s.toolCatalogAgentInstallEnabled(),
	}, nil
}

func (s *Server) toolCatalogAvailable(w http.ResponseWriter) bool {
	if s.toolCatalogEnabled() {
		return true
	}
	writeErr(w, http.StatusNotFound, "Tool Catalog 未启用（GHOUL_TOOL_CATALOG=off）")
	return false
}

type toolCatalogInstallRequest struct {
	Confirm bool `json:"confirm"`
	Force   bool `json:"force"`
}

// toolCatalogRequestName extracts and validates {name} from the URL path.
func toolCatalogRequestName(w http.ResponseWriter, r *http.Request) (string, bool) {
	name := strings.TrimSpace(r.PathValue("name"))
	if name == "" {
		writeErr(w, http.StatusBadRequest, "工具名称不能为空")
		return "", false
	}
	if !toolCatalogNameRE.MatchString(name) {
		writeErr(w, http.StatusBadRequest, "工具名称无效")
		return "", false
	}
	return name, true
}

// toolCatalogDecodeRequest reads a bounded JSON body with unknown fields
// rejected. When allowEmpty is true an empty body decodes to the zero value.
func toolCatalogDecodeRequest(w http.ResponseWriter, r *http.Request, dst any, allowEmpty bool) error {
	body := http.MaxBytesReader(w, r.Body, toolCatalogDefaultBodyLimit)
	raw, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		if allowEmpty {
			return nil
		}
		return fmt.Errorf("请求正文不能为空，需要 JSON 对象")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		if strings.Contains(err.Error(), "unknown field") {
			return fmt.Errorf("请求包含不支持的字段；安装仅接受 confirm 与 force，验证不接受任何参数")
		}
		return fmt.Errorf("请求格式错误: %v", err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return fmt.Errorf("请求只能包含一个 JSON 对象")
	}
	return nil
}

func toolCatalogBodyError(w http.ResponseWriter, err error) {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		writeErr(w, http.StatusRequestEntityTooLarge, "请求正文过大")
		return
	}
	writeErr(w, http.StatusBadRequest, err.Error())
}

// writeToolCatalogError maps catalog errors to readable HTTP responses:
// not found => 404, disabled source build / unsupported => 400, broken
// manifest => 500, anything else => fallback (400 for install/verify, 500 for
// status).
func writeToolCatalogError(w http.ResponseWriter, err error, prefix string, fallback int) {
	switch {
	case errors.Is(err, toolcatalog.ErrNotFound):
		msg := strings.TrimPrefix(err.Error(), toolcatalog.ErrNotFound.Error()+": ")
		writeErr(w, http.StatusNotFound, "Tool Catalog 中不存在该工具: "+msg)
	case errors.Is(err, toolcatalog.ErrBuildDisabled):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, toolcatalog.ErrUnsupported):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, toolcatalog.ErrInvalidManifest):
		writeErr(w, http.StatusInternalServerError, prefix+": "+err.Error())
	default:
		if fallback == 0 {
			fallback = http.StatusBadRequest
		}
		writeErr(w, fallback, prefix+": "+err.Error())
	}
}

func (s *Server) toolCatalogList(w http.ResponseWriter, r *http.Request) {
	if !s.toolCatalogAvailable(w) {
		return
	}
	payload, err := s.toolCatalogSummary(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取 Tool Catalog 失败: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) toolCatalogStatus(w http.ResponseWriter, r *http.Request) {
	if !s.toolCatalogAvailable(w) {
		return
	}
	name, ok := toolCatalogRequestName(w, r)
	if !ok {
		return
	}
	st, err := s.toolCatalog().Status(r.Context(), name)
	if err != nil {
		writeToolCatalogError(w, err, "读取工具状态失败", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) toolCatalogInstall(w http.ResponseWriter, r *http.Request) {
	if !s.toolCatalogAvailable(w) {
		return
	}
	name, ok := toolCatalogRequestName(w, r)
	if !ok {
		return
	}
	var req toolCatalogInstallRequest
	if err := toolCatalogDecodeRequest(w, r, &req, false); err != nil {
		toolCatalogBodyError(w, err)
		return
	}
	if !req.Confirm {
		writeErr(w, http.StatusBadRequest, "安装 Tool Catalog 工具前需要用户明确确认（confirm=true）")
		return
	}
	st, err := s.toolCatalog().Install(r.Context(), name, req.Force)
	if err != nil {
		writeToolCatalogError(w, err, "安装失败", http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) toolCatalogVerify(w http.ResponseWriter, r *http.Request) {
	if !s.toolCatalogAvailable(w) {
		return
	}
	name, ok := toolCatalogRequestName(w, r)
	if !ok {
		return
	}
	var body struct{}
	if err := toolCatalogDecodeRequest(w, r, &body, true); err != nil {
		toolCatalogBodyError(w, err)
		return
	}
	st, err := s.toolCatalog().Verify(r.Context(), name)
	if err != nil {
		writeToolCatalogError(w, err, "校验失败", http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, st)
}
