// Ported from sharenjun/ARTEX-main@cf084b8 server/workspace.go（v0.3.17 工作区边界）
// 函数级替换：文件管理器的读写/上传/下载/删除全部经 os.Root 约束，符号链接与
// Windows junction 无法越界。wsResolve 仅供界面展示相对路径，不承担安全判定。
package server

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

// Workspace file manager — browse / view / edit / download / upload / delete the
// shared work dir (s.m.dir), where all agents write their artifacts. Every path is
// confined to an os.Root, including symlink/junction resolution during I/O. All routes sit
// behind requireAuth (see Handler()).

const (
	maxWorkspaceRead   = 2 << 20   // 2 MiB: files bigger than this aren't inlined for view/edit (download instead)
	maxWorkspaceUpload = 512 << 20 // 512 MiB per upload request
)

// wsResolve normalizes a workspace-relative path. Lexical checks reject traversal;
// os.Root enforces the actual filesystem boundary at every operation.
func (s *Server) wsResolve(rel string) (string, bool) {
	rel = strings.TrimPrefix(strings.TrimSpace(rel), "/")
	clean := filepath.Clean(filepath.FromSlash(rel))
	if !filepath.IsLocal(clean) {
		return "", false
	}
	return clean, true
}

// wsRel renders a normalized path for the frontend (forward slashes, empty root).
func (s *Server) wsRel(rel string) string {
	if rel == "." {
		return ""
	}
	return filepath.ToSlash(rel)
}

// wsRoot pins the trusted workspace directory for the lifetime of a request.
// Checking EvalSymlinks and then using absolute paths would allow link-swap races.
func (s *Server) wsRoot(w http.ResponseWriter) (*os.Root, bool) {
	root, err := os.OpenRoot(s.m.dir)
	if err != nil {
		writeErr(w, 500, "无法打开工作区："+err.Error())
		return nil, false
	}
	return root, true
}

type wsEntry struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	Dir   bool   `json:"dir"`
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"` // unix millis
}

// GET /api/workspace/list?path=<rel>
// wsSharedRel 判断工作区相对路径是否落在只读的 shared/ 子树内。
// 本仓库把 shared/ 作为对外发布区（只读），源侧没有这个概念——移植后必须保留，
// 否则写 shared/ 只会落到 os.Root 的权限错误(500)，语义从「只读拒绝」退化成「服务器故障」。
func wsSharedRel(rel string) bool {
	clean := path.Clean("/" + filepath.ToSlash(rel))
	return clean == "/shared" || strings.HasPrefix(clean, "/shared/")
}

// wsOpErr 把 os.Root 的边界/权限拒绝映射回 4xx：这类失败是客户端给的路径不可用，
// 不是服务器故障。源侧直接返回 5xx，会让越界尝试在监控里看起来像服务异常。
func wsOpErr(w http.ResponseWriter, err error) {
	if errors.Is(err, fs.ErrPermission) ||
		strings.Contains(err.Error(), "escapes from parent") ||
		strings.Contains(err.Error(), "file exists") {
		writeErr(w, 400, "非法路径")
		return
	}
	writeErr(w, 500, err.Error())
}

func (s *Server) wsList(w http.ResponseWriter, r *http.Request) {
	relPath, ok := s.wsResolve(r.URL.Query().Get("path"))
	if !ok {
		writeErr(w, 400, "非法路径")
		return
	}
	root, opened := s.wsRoot(w)
	if !opened {
		return
	}
	defer root.Close()
	dir, err := root.Open(relPath)
	if err != nil {
		writeErr(w, 404, "路径不存在")
		return
	}
	defer dir.Close()
	fi, err := dir.Stat()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if !fi.IsDir() {
		writeErr(w, 400, "不是目录")
		return
	}
	ents, err := dir.ReadDir(-1)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	out := make([]wsEntry, 0, len(ents))
	for _, e := range ents {
		info, err := root.Stat(filepath.Join(relPath, e.Name()))
		if err != nil {
			continue
		}
		out = append(out, wsEntry{
			Name:  e.Name(),
			Path:  s.wsRel(filepath.Join(relPath, e.Name())),
			Dir:   info.IsDir(),
			Size:  info.Size(),
			MTime: info.ModTime().UnixMilli(),
		})
	}
	// 目录在前，各自按名称排序。
	sort.Slice(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	writeJSON(w, 200, map[string]any{"path": s.wsRel(relPath), "entries": out})
}

// GET /api/workspace/read?path=<rel> — inline text for view/edit. Binary or oversize
// files return {binary:true}/{too_large:true} with no content (use download instead).
func (s *Server) wsRead(w http.ResponseWriter, r *http.Request) {
	relPath, ok := s.wsResolve(r.URL.Query().Get("path"))
	if !ok {
		writeErr(w, 400, "非法路径")
		return
	}
	root, opened := s.wsRoot(w)
	if !opened {
		return
	}
	defer root.Close()
	file, err := root.Open(relPath)
	if err != nil {
		writeErr(w, 404, "文件不存在")
		return
	}
	defer file.Close()
	fi, err := file.Stat()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if fi.IsDir() {
		writeErr(w, 400, "是目录，不能作为文件读取")
		return
	}
	if fi.Size() > maxWorkspaceRead {
		writeJSON(w, 200, map[string]any{"path": s.wsRel(relPath), "size": fi.Size(), "too_large": true, "binary": true})
		return
	}
	data, err := io.ReadAll(io.LimitReader(file, maxWorkspaceRead+1))
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if len(data) > maxWorkspaceRead {
		writeJSON(w, 200, map[string]any{"path": s.wsRel(relPath), "size": len(data), "too_large": true, "binary": true})
		return
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		writeJSON(w, 200, map[string]any{"path": s.wsRel(relPath), "size": fi.Size(), "binary": true})
		return
	}
	writeJSON(w, 200, map[string]any{"path": s.wsRel(relPath), "size": fi.Size(), "binary": false, "content": string(data)})
}

// POST /api/workspace/write  {path, content} — create/overwrite a text file.
func (s *Server) wsWrite(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	relPath, ok := s.wsResolve(req.Path)
	if !ok || relPath == "." || wsSharedRel(relPath) {
		writeErr(w, 400, "非法路径")
		return
	}
	root, opened := s.wsRoot(w)
	if !opened {
		return
	}
	defer root.Close()
	if fi, err := root.Stat(relPath); err == nil && fi.IsDir() {
		writeErr(w, 400, "目标是目录")
		return
	}
	if err := root.MkdirAll(filepath.Dir(relPath), 0o755); err != nil {
		wsOpErr(w, err)
		return
	}
	if err := root.WriteFile(relPath, []byte(req.Content), 0o644); err != nil {
		wsOpErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "path": s.wsRel(relPath)})
}

// POST /api/workspace/mkdir  {path}
func (s *Server) wsMkdir(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	relPath, ok := s.wsResolve(req.Path)
	if !ok || relPath == "." || wsSharedRel(relPath) {
		writeErr(w, 400, "非法路径")
		return
	}
	root, opened := s.wsRoot(w)
	if !opened {
		return
	}
	defer root.Close()
	if err := root.MkdirAll(relPath, 0o755); err != nil {
		wsOpErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "path": s.wsRel(relPath)})
}

// DELETE /api/workspace/delete?path=<rel> — removes a file or a directory tree
// (confined to the work dir; the root itself can't be deleted).
func (s *Server) wsDelete(w http.ResponseWriter, r *http.Request) {
	relPath, ok := s.wsResolve(r.URL.Query().Get("path"))
	if !ok {
		writeErr(w, 400, "非法路径")
		return
	}
	if relPath == "." {
		writeErr(w, 400, "不能删除工作区根目录")
		return
	}
	if wsSharedRel(relPath) {
		writeErr(w, 403, "共享空间为只读，请使用专用发布接口")
		return
	}
	root, opened := s.wsRoot(w)
	if !opened {
		return
	}
	defer root.Close()
	if _, err := root.Lstat(relPath); err != nil {
		writeErr(w, 404, "路径不存在")
		return
	}
	if err := root.RemoveAll(relPath); err != nil {
		wsOpErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// GET /api/workspace/download?path=<rel> — stream a file as an attachment.
func (s *Server) wsDownload(w http.ResponseWriter, r *http.Request) {
	relPath, ok := s.wsResolve(r.URL.Query().Get("path"))
	if !ok {
		writeErr(w, 400, "非法路径")
		return
	}
	root, opened := s.wsRoot(w)
	if !opened {
		return
	}
	defer root.Close()
	file, err := root.Open(relPath)
	if err != nil {
		writeErr(w, 404, "文件不存在")
		return
	}
	defer file.Close()
	fi, err := file.Stat()
	if err != nil || fi.IsDir() {
		writeErr(w, 404, "文件不存在")
		return
	}
	name := filepath.Base(relPath)
	// RFC 5987 filename* keeps non-ASCII names intact; plain filename is the fallback.
	w.Header().Set("Content-Disposition", "attachment; filename=\""+sanitizeFilename(name)+"\"; filename*=UTF-8''"+url.PathEscape(name))
	http.ServeContent(w, r, name, fi.ModTime(), file)
}

// B14（0.1.8 安全加固）：单文件上限（与请求总量上限构成双上限）；变量便于测试覆盖。
var maxWorkspaceFileSize int64 = 64 << 20 // 64 MiB per file

// POST /api/workspace/upload?path=<dir> — multipart form field "file" (one or more).
func (s *Server) wsUpload(w http.ResponseWriter, r *http.Request) {
	dirPath, ok := s.wsResolve(r.URL.Query().Get("path"))
	if !ok || wsSharedRel(dirPath) {
		writeErr(w, 400, "非法路径")
		return
	}
	root, opened := s.wsRoot(w)
	if !opened {
		return
	}
	defer root.Close()
	if fi, err := root.Stat(dirPath); err != nil || !fi.IsDir() {
		writeErr(w, 400, "目标目录不存在")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxWorkspaceUpload)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeErr(w, 400, "解析上传失败或超出大小限制："+err.Error())
		return
	}
	defer r.MultipartForm.RemoveAll()
	files := r.MultipartForm.File["file"]
	if len(files) == 0 {
		writeErr(w, 400, "缺少上传文件(表单字段 file)")
		return
	}
	saved := 0
	for _, hdr := range files {
		// B14：单文件上限（请求总量由 MaxBytesReader 限制）。
		if hdr.Size > maxWorkspaceFileSize {
			writeErr(w, http.StatusRequestEntityTooLarge, "单个文件超过 64 MiB 上限")
			return
		}
		name := filepath.Base(hdr.Filename) // strip any path component
		if name == "" || name == "." || name == ".." {
			continue
		}
		destPath, okd := s.wsResolve(filepath.Join(s.wsRel(dirPath), name))
		if !okd {
			continue
		}
		if err := saveWorkspaceUpload(root, hdr, destPath); err != nil {
			wsOpErr(w, err)
			return
		}
		saved++
	}
	writeJSON(w, 200, map[string]any{"uploaded": saved})
}

func saveWorkspaceUpload(root *os.Root, hdr *multipart.FileHeader, dest string) error {
	src, err := hdr.Open()
	if err != nil {
		return err
	}
	defer src.Close()
	out, err := root.Create(dest)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, src)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

func saveUpload(hdr *multipart.FileHeader, dest string) error {
	src, err := hdr.Open()
	if err != nil {
		return err
	}
	defer src.Close()
	out, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, src)
	return err
}

// sanitizeFilename strips characters unsafe for a Content-Disposition filename token.
func sanitizeFilename(name string) string {
	name = strings.ReplaceAll(name, "\"", "")
	name = strings.ReplaceAll(name, "\\", "")
	name = strings.ReplaceAll(name, "\n", "")
	name = strings.ReplaceAll(name, "\r", "")
	return name
}
