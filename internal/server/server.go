package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"reflect"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/wax0629/cangting-agent/internal/agent"
	"github.com/wax0629/cangting-agent/internal/guard"
	"github.com/wax0629/cangting-agent/internal/webui"
	"github.com/wax0629/cangting-agent/internal/workspace"
	"github.com/wax0629/eri/pkg/core"
	"github.com/wax0629/eri/pkg/core/store"
)

const (
	jsonContentType     = "application/json; charset=utf-8"
	maxJSONBodyBytes    = 10 << 20
	companyManualRel    = "company/product-manual.md"
	defaultSSEKeepAlive = 15 * time.Second
)

var staticAssetExtensions = map[string]struct{}{
	".js":          {},
	".mjs":         {},
	".cjs":         {},
	".css":         {},
	".map":         {},
	".json":        {},
	".webmanifest": {},
	".svg":         {},
	".png":         {},
	".jpg":         {},
	".jpeg":        {},
	".gif":         {},
	".webp":        {},
	".avif":        {},
	".ico":         {},
	".bmp":         {},
	".woff":        {},
	".woff2":       {},
	".ttf":         {},
	".otf":         {},
	".eot":         {},
	".wasm":        {},
	".txt":         {},
	".xml":         {},
	".pdf":         {},
	".mp3":         {},
	".mp4":         {},
	".webm":        {},
}

// Server serves the Cangting REST API, single-connection SSE stream, and optional SPA static assets.
type Server struct {
	mgr          *workspace.Manager
	reviewer     guard.Reviewer
	agent        SessionBackend
	fullAgent    AgentBackend
	webFS        fs.FS
	now          func() time.Time
	sseKeepAlive time.Duration
	resetMu      sync.RWMutex
	resetStateMu sync.Mutex
	resetGen     uint64
	resetMinSeq  uint64
	resetCh      chan struct{}
	mu           *sync.RWMutex
	apiMux       *http.ServeMux
	closeOnce    sync.Once
	closedCh     chan struct{}
}

// New constructs a Server from cfg and registers all HTTP routes.
func New(cfg Config) (*Server, error) {
	if cfg.Workspace == nil {
		return nil, errors.New("server: workspace manager is required")
	}

	webFS := cfg.WebFS
	if isNilInterface(webFS) {
		if embedded, ok := webui.DistFS(); ok {
			webFS = embedded
		} else {
			webFS = nil
		}
	}

	var reviewer guard.Reviewer
	if !isNilInterface(cfg.Reviewer) {
		reviewer = cfg.Reviewer
	}

	var agentBackend SessionBackend
	var fullAgent AgentBackend
	if !isNilInterface(cfg.Agent) {
		agentBackend = cfg.Agent
		if full, ok := cfg.Agent.(AgentBackend); ok {
			fullAgent = full
		}
	}

	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	keepAlive := cfg.SSEKeepAliveInterval
	if keepAlive <= 0 {
		keepAlive = defaultSSEKeepAlive
	}

	s := &Server{
		mgr:          cfg.Workspace,
		reviewer:     reviewer,
		agent:        agentBackend,
		fullAgent:    fullAgent,
		webFS:        webFS,
		now:          nowFn,
		sseKeepAlive: keepAlive,
		resetCh:      make(chan struct{}),
		mu:           guard.WorkspaceLock(cfg.Workspace.DataDir()),
		apiMux:       http.NewServeMux(),
		closedCh:     make(chan struct{}),
	}
	s.registerRoutes()
	return s, nil
}

func (s *Server) resetState() (gen, minSeq uint64, ch <-chan struct{}) {
	s.resetStateMu.Lock()
	gen, minSeq, ch = s.resetGen, s.resetMinSeq, s.resetCh
	s.resetStateMu.Unlock()
	return gen, minSeq, ch
}

func (s *Server) advanceResetState(minSeq uint64) uint64 {
	s.resetStateMu.Lock()
	s.resetGen++
	if minSeq > s.resetMinSeq {
		s.resetMinSeq = minSeq
	}
	oldCh := s.resetCh
	s.resetCh = make(chan struct{})
	gen := s.resetGen
	s.resetStateMu.Unlock()
	close(oldCh)
	return gen
}

// Close idempotently signals active long-lived SSE streams to terminate so http.Server.Shutdown finishes promptly.
func (s *Server) Close() {
	if s == nil {
		return
	}
	s.closeOnce.Do(func() {
		close(s.closedCh)
	})
}

// ServeHTTP dispatches incoming HTTP requests to API or SPA handlers.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	cleaned := path.Clean("/" + r.URL.Path)
	if isAPIPath(cleaned) || cleaned == "/healthz" {
		if r.URL.Path != cleaned {
			writeError(w, http.StatusNotFound, ErrCodeNotFound, fmt.Sprintf("non-canonical API path: %s", r.URL.Path))
			return
		}
		s.serveAPI(w, r)
		return
	}
	s.handleSPA(w, r)
}

func (s *Server) serveAPI(w http.ResponseWriter, r *http.Request) {
	wrapped := &apiErrorNormalizer{ResponseWriter: w}
	s.apiMux.ServeHTTP(wrapped, r)
	if wrapped.intercepted {
		writeError(w, wrapped.status, wrapped.code, wrapped.message)
	}
}

func (s *Server) registerRoutes() {
	s.apiMux.HandleFunc("GET /healthz", s.handleHealthz)

	s.apiMux.HandleFunc("GET /api/company/manual", s.handleGetCompanyManual)
	s.apiMux.HandleFunc("PUT /api/company/manual", s.handlePutCompanyManual)

	s.apiMux.HandleFunc("GET /api/projects", s.handleListProjects)
	s.apiMux.HandleFunc("POST /api/projects", s.handleCreateProject)
	s.apiMux.HandleFunc("GET /api/projects/{id}", s.handleGetProject)
	s.apiMux.HandleFunc("PATCH /api/projects/{id}", s.handlePatchProject)
	s.apiMux.HandleFunc("POST /api/projects/{id}/card-updates/{updateID}/decision", s.handleCardUpdateDecision)
	s.apiMux.HandleFunc("PUT /api/projects/{id}/people", s.handlePutPeople)
	s.apiMux.HandleFunc("PUT /api/projects/{id}/board", s.handlePutBoard)
	s.apiMux.HandleFunc("POST /api/projects/{id}/board/{itemID}/transfer", s.handleTransferBoardItem)

	s.apiMux.HandleFunc("GET /api/projects/{id}/docs", s.handleGetProjectDoc)
	s.apiMux.HandleFunc("PUT /api/projects/{id}/docs", s.handlePutProjectDoc)
	s.apiMux.HandleFunc("DELETE /api/projects/{id}/docs", s.handleDeleteProjectDoc)
	s.apiMux.HandleFunc("POST /api/projects/{id}/deliverables/review", s.handleReviewDeliverable)

	s.apiMux.HandleFunc("GET /api/models", s.handleGetModels)
	s.apiMux.HandleFunc("PUT /api/projects/{id}/session/model", s.handlePutProjectSessionModel)
	s.apiMux.HandleFunc("POST /api/projects/{id}/runs", s.handleSubmitProjectRun)
	s.apiMux.HandleFunc("POST /api/projects/{id}/runs/abort", s.handleAbortProjectRun)
	s.apiMux.HandleFunc("GET /api/events", s.handleEvents)
	s.apiMux.HandleFunc("POST /api/reset", s.handleReset)
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, HealthResponse{Status: "ok"})
}

func (s *Server) handleSPA(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if s.webFS == nil {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, "frontend static assets are not embedded; build with -tags embedweb or run the Vite dev server\n")
		}
		return
	}

	cleaned := path.Clean("/" + r.URL.Path)
	rel := strings.TrimPrefix(cleaned, "/")

	if rel != "" {
		if served := s.tryServeStaticFile(w, r, rel, path.Base(rel) == "index.html"); served {
			return
		}
		if hasStaticAssetExtension(rel) {
			http.NotFound(w, r)
			return
		}
	}

	if served := s.tryServeStaticFile(w, r, "index.html", true); served {
		return
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	if r.Method == http.MethodGet {
		_, _ = io.WriteString(w, "frontend index.html is not available\n")
	}
}

func (s *Server) tryServeStaticFile(w http.ResponseWriter, r *http.Request, rel string, noCache bool) bool {
	if !fs.ValidPath(rel) {
		return false
	}
	f, err := s.webFS.Open(rel)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return false
	}
	if info.IsDir() {
		indexRel := path.Join(rel, "index.html")
		return s.tryServeStaticFile(w, r, indexRel, true)
	}

	if noCache {
		w.Header().Set("Cache-Control", "no-cache")
	}
	if ctype := mime.TypeByExtension(path.Ext(rel)); ctype != "" {
		w.Header().Set("Content-Type", ctype)
	}

	if rs, ok := f.(io.ReadSeeker); ok {
		http.ServeContent(w, r, info.Name(), info.ModTime(), rs)
		return true
	}

	data, err := io.ReadAll(f)
	if err != nil {
		return false
	}
	http.ServeContent(w, r, info.Name(), info.ModTime(), bytes.NewReader(data))
	return true
}

func hasStaticAssetExtension(rel string) bool {
	ext := strings.ToLower(path.Ext(path.Base(rel)))
	if ext == "" {
		return false
	}
	_, ok := staticAssetExtensions[ext]
	return ok
}

func isAPIPath(p string) bool {
	return p == "/api" || strings.HasPrefix(p, "/api/")
}

// apiErrorNormalizer converts net/http ServeMux's plain-text 404/405 responses on API paths
// into the unified JSON error envelope while preserving headers such as Allow.
type apiErrorNormalizer struct {
	http.ResponseWriter
	intercepted bool
	status      int
	code        string
	message     string
}

func (a *apiErrorNormalizer) WriteHeader(status int) {
	if (status == http.StatusNotFound || status == http.StatusMethodNotAllowed) &&
		strings.HasPrefix(a.Header().Get("Content-Type"), "text/plain") {
		a.Header().Del("Content-Type")
		a.Header().Del("X-Content-Type-Options")
		a.intercepted = true
		a.status = status
		if status == http.StatusNotFound {
			a.code = ErrCodeNotFound
			a.message = "unknown API endpoint"
		} else {
			a.code = ErrCodeInvalidInput
			a.message = "method not allowed"
		}
		return
	}
	a.ResponseWriter.WriteHeader(status)
}

func (a *apiErrorNormalizer) Write(p []byte) (int, error) {
	if a.intercepted {
		return len(p), nil
	}
	return a.ResponseWriter.Write(p)
}

var _ http.Flusher = (*apiErrorNormalizer)(nil)

func (a *apiErrorNormalizer) Flush() {
	if a.intercepted {
		return
	}
	if f, ok := a.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (a *apiErrorNormalizer) Unwrap() http.ResponseWriter {
	return a.ResponseWriter
}

type apiResult struct {
	status  int
	payload any
	errCode string
	errMsg  string
	err     error
}

func writeAPIResult(w http.ResponseWriter, res apiResult) {
	if res.err != nil {
		writeMappedError(w, res.err)
		return
	}
	if res.errCode != "" {
		writeError(w, res.status, res.errCode, res.errMsg)
		return
	}
	writeJSON(w, res.status, res.payload)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	raw, err := json.Marshal(payload)
	if err != nil {
		w.Header().Set("Content-Type", jsonContentType)
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"error":{"code":"internal_error","message":"failed to encode response"}}`+"\n")
		return
	}
	raw = append(raw, '\n')
	w.Header().Set("Content-Type", jsonContentType)
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, ErrorResponse{
		Error: ErrorDetail{
			Code:    code,
			Message: message,
		},
	})
}

func writeMappedError(w http.ResponseWriter, err error) {
	if err == nil {
		return
	}
	switch {
	case errors.Is(err, workspace.ErrNotFound), errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, ErrCodeNotFound, err.Error())
	case errors.Is(err, workspace.ErrAlreadyExists), errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, ErrCodeConflict, err.Error())
	case errors.Is(err, agent.ErrModelUnavailable),
		errors.Is(err, agent.ErrServiceClosed),
		errors.Is(err, core.ErrRuntimeClosed),
		errors.Is(err, core.ErrEventBusClosed),
		errors.Is(err, store.ErrClosed):
		writeError(w, http.StatusServiceUnavailable, ErrCodeModelUnavailable, err.Error())
	case errors.Is(err, agent.ErrInvalidModel),
		errors.Is(err, agent.ErrEmptyPrompt),
		isValidationInputError(err):
		writeError(w, http.StatusBadRequest, ErrCodeInvalidInput, err.Error())
	default:
		writeError(w, http.StatusInternalServerError, ErrCodeInternal, err.Error())
	}
}

func isValidationInputError(err error) bool {
	return errors.Is(err, workspace.ErrInvalidInput) ||
		errors.Is(err, store.ErrInvalidInput) ||
		errors.Is(err, workspace.ErrInvalidPath) ||
		errors.Is(err, workspace.ErrPathEscape) ||
		errors.Is(err, workspace.ErrUnknownPerson) ||
		errors.Is(err, workspace.ErrInvalidDeliverablePath) ||
		errors.Is(err, workspace.ErrInvalidSourcePath) ||
		errors.Is(err, workspace.ErrSourceNotFound) ||
		errors.Is(err, workspace.ErrQuoteTooShort) ||
		errors.Is(err, workspace.ErrQuoteNotFound) ||
		errors.Is(err, workspace.ErrInvalidUTF8)
}

func isEvidenceBrokenError(err error) bool {
	return errors.Is(err, workspace.ErrQuoteNotFound) ||
		errors.Is(err, workspace.ErrSourceNotFound) ||
		errors.Is(err, workspace.ErrQuoteTooShort) ||
		errors.Is(err, workspace.ErrInvalidSourcePath) ||
		errors.Is(err, workspace.ErrInvalidUTF8)
}

func decodeStrictJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	if r.Body == nil {
		return errors.New("request body is required")
	}
	limited := http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	raw, err := io.ReadAll(limited)
	if err != nil {
		return fmt.Errorf("read request body: %w", err)
	}
	return decodeStrictJSONBytes(raw, dst)
}

func decodeOptionalStrictJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	if r.Body == nil {
		return nil
	}
	limited := http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	raw, err := io.ReadAll(limited)
	if err != nil {
		return fmt.Errorf("read request body: %w", err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	return decodeStrictJSONBytes(raw, dst)
}

func decodeStrictJSONBytes(raw []byte, dst any) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return errors.New("request body must be a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("invalid JSON: unexpected trailing data")
		}
		return fmt.Errorf("invalid JSON: %w", err)
	}
	return nil
}

const expectedVersionMustExist = "*"

func computeContentVersion(content string) string {
	return workspace.ContentVersion(content)
}

func extractExpectedVersion(r *http.Request, bodyExpected string) string {
	if v := strings.TrimSpace(bodyExpected); v != "" {
		return v
	}
	if r == nil {
		return ""
	}
	ifMatch := strings.TrimSpace(r.Header.Get("If-Match"))
	if ifMatch == "" {
		return ""
	}
	if ifMatch == expectedVersionMustExist {
		return expectedVersionMustExist
	}
	ifMatch = strings.TrimPrefix(ifMatch, "W/")
	return strings.Trim(ifMatch, `"`)
}

func versionConditionMatches(expected, current string, exists bool) bool {
	if expected == "" {
		return true
	}
	if !exists {
		return false
	}
	if expected == expectedVersionMustExist {
		return true
	}
	return current == expected
}

func versionConflictResult(resource, expected, current string) apiResult {
	msg := fmt.Sprintf("%s 已被后台更新（当前版本 %s，请求基于旧版本 %s），请刷新查看最新内容后再保存", resource, current, expected)
	if current == "" {
		msg = fmt.Sprintf("%s 不存在或已被移除（请求基于旧版本 %s），请刷新后再试", resource, expected)
	}
	return apiResult{
		status:  http.StatusConflict,
		errCode: ErrCodeVersionConflict,
		errMsg:  msg,
	}
}

func cardUpdateVersionsMap(updates []workspace.CardUpdate) map[string]string {
	m := make(map[string]string, len(updates))
	for _, cu := range updates {
		m[cu.ID] = workspace.CardUpdateVersion(cu)
	}
	return m
}

func validateTextUTF8(content string, requireNonEmpty bool) error {
	if !utf8.ValidString(content) {
		return errors.New("content must be valid UTF-8")
	}
	if strings.IndexByte(content, 0) >= 0 {
		return errors.New("content must not contain NUL bytes")
	}
	if requireNonEmpty && strings.TrimSpace(content) == "" {
		return errors.New("content must not be empty")
	}
	return nil
}

func validatePureMarkdown(content string, allowEmpty bool) error {
	if err := validateTextUTF8(content, false); err != nil {
		return err
	}
	trimmed := strings.TrimPrefix(content, "\uFEFF")
	trimmedLeft := strings.TrimLeftFunc(trimmed, unicode.IsSpace)
	if trimmedLeft == "" {
		if !allowEmpty {
			return errors.New("markdown content must not be empty")
		}
		return nil
	}
	firstLine, _, _ := strings.Cut(trimmedLeft, "\n")
	firstLine = strings.TrimRight(firstLine, "\r")
	if strings.TrimSpace(firstLine) == "---" {
		return errors.New("YAML frontmatter (---) is forbidden in pure Markdown files")
	}
	return nil
}

func validateProjectIDParam(projectID string) error {
	if strings.TrimSpace(projectID) == "" || projectID == "." || projectID == ".." ||
		strings.ContainsAny(projectID, "/\\\x00") {
		return fmt.Errorf("%w: invalid project id %q", workspace.ErrPathEscape, projectID)
	}
	if strings.TrimSpace(projectID) != projectID || strings.HasPrefix(projectID, ".") {
		return fmt.Errorf("%w: invalid project id %q", workspace.ErrInvalidInput, projectID)
	}
	return nil
}

// ensureExactProjectExistsLocked checks projects/ directory entries by exact casing so
// case-insensitive filesystems (e.g. macOS APFS) never alias ct-26114 onto CT-26114.
func (s *Server) ensureExactProjectExistsLocked(projectID string) error {
	if err := validateProjectIDParam(projectID); err != nil {
		return err
	}
	projectsRoot, err := s.mgr.ResolvePath("projects")
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(projectsRoot)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w: project %q", workspace.ErrNotFound, projectID)
		}
		return fmt.Errorf("server: read projects dir: %w", err)
	}
	for _, entry := range entries {
		if entry.Name() != projectID {
			continue
		}
		projectDir, rerr := s.mgr.ResolvePath(path.Join("projects", projectID))
		if rerr != nil {
			return rerr
		}
		//nolint:gosec // Path is canonicalized and confined within workspace root by workspace.Manager.ResolvePath.
		info, serr := os.Stat(projectDir)
		if serr != nil {
			if errors.Is(serr, os.ErrNotExist) {
				return fmt.Errorf("%w: project %q", workspace.ErrNotFound, projectID)
			}
			return fmt.Errorf("server: stat project %q: %w", projectID, serr)
		}
		if !info.IsDir() {
			return fmt.Errorf("%w: project %q", workspace.ErrNotFound, projectID)
		}
		return nil
	}
	return fmt.Errorf("%w: project %q", workspace.ErrNotFound, projectID)
}

func isNilInterface(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return rv.IsNil()
	default:
		return false
	}
}
