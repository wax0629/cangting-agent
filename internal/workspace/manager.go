package workspace

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

var (
	workspaceLocksMu sync.Mutex
	workspaceLocks   = map[string]*sync.RWMutex{}
)

func workspaceLockFor(canonicalRoot string) *sync.RWMutex {
	workspaceLocksMu.Lock()
	defer workspaceLocksMu.Unlock()
	if mu, ok := workspaceLocks[canonicalRoot]; ok {
		return mu
	}
	mu := &sync.RWMutex{}
	workspaceLocks[canonicalRoot] = mu
	return mu
}

var (
	// ErrPathEscape indicates a path attempts to escape the managed workspace root or scope.
	ErrPathEscape = errors.New("workspace: path escapes workspace root")
	// ErrNotFound indicates the requested project or file does not exist.
	ErrNotFound = errors.New("workspace: not found")
	// ErrAlreadyExists indicates a project with the given ID already exists.
	ErrAlreadyExists = errors.New("workspace: already exists")
	// ErrInvalidPath indicates a workspace-internal path violates allowed file layout rules.
	ErrInvalidPath = errors.New("workspace: invalid path")
	// ErrInvalidInput indicates caller-supplied domain input is missing required fields or invalid.
	ErrInvalidInput = errors.New("workspace: invalid input")
)

const (
	companyDirName      = "company"
	companyManualFile   = "product-manual.md"
	projectsDirName     = "projects"
	agentMDFile         = "AGENT.md"
	projectJSONFile     = "project.json"
	peopleJSONFile      = "people.json"
	boardJSONFile       = "board.json"
	auditsJSONFile      = ".audits.json"
	lastDiffJSONFile    = ".last_diff.json"
	sourcesDirName      = "sources"
	deliverablesDirName = "deliverables"

	dirPerm            = 0o750
	maxSymlinkHops     = 40
	defaultProjectStg  = "初步接洽"
	defaultProjectSumm = "待补充项目背景与当前进展"
)

// ProjectSummary provides lightweight project metadata for navigation lists.
type ProjectSummary struct {
	ID         string        `json:"id"`
	Name       string        `json:"name"`
	ClientOrg  string        `json:"client_org"`
	PartnerOrg string        `json:"partner_org,omitempty"`
	Status     ProjectStatus `json:"status"`
	Stage      string        `json:"stage"`
	Summary    string        `json:"summary"`
}

// CreateProjectInput specifies the initial fields for creating a new sales project.
type CreateProjectInput struct {
	ID         string        `json:"id"`
	Name       string        `json:"name"`
	ClientOrg  string        `json:"client_org"`
	PartnerOrg string        `json:"partner_org,omitempty"`
	Status     ProjectStatus `json:"status,omitempty"`
	Stage      string        `json:"stage,omitempty"`
	Summary    string        `json:"summary,omitempty"`
	AgentMD    string        `json:"agent_md,omitempty"`
}

// ProjectBundle aggregates all primary workspace state and L0 file indexes for a project.
type ProjectBundle struct {
	Project      Project      `json:"project"`
	AgentMD      string       `json:"agent_md"`
	People       PeopleFile   `json:"people"`
	Board        BoardFile    `json:"board"`
	Sources      []FileEntry  `json:"sources"`
	Deliverables []FileEntry  `json:"deliverables"`
	Audits       AuditsFile   `json:"audits"`
	LastDiff     *ProjectDiff `json:"last_diff,omitempty"`
}

// Manager provides path-isolated, atomic file storage and L0 directory indexing for a workspace root.
type Manager struct {
	root string
	mu   *sync.RWMutex
}

// New validates, creates if needed, and canonicalizes dataDir as a workspace root.
func New(dataDir string) (*Manager, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, fmt.Errorf("%w: empty data dir", ErrPathEscape)
	}
	absDir, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, fmt.Errorf("workspace: resolve data dir: %w", err)
	}
	if err := os.MkdirAll(absDir, dirPerm); err != nil {
		return nil, fmt.Errorf("workspace: create data dir: %w", err)
	}
	info, err := os.Stat(absDir)
	if err != nil {
		return nil, fmt.Errorf("workspace: stat data dir: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%w: data dir %q is not a directory", ErrInvalidInput, dataDir)
	}
	// Resolve symlinks on root (e.g. macOS /var -> /private/var) so all containment checks share one canonical base.
	canonical, err := filepath.EvalSymlinks(absDir)
	if err != nil {
		return nil, fmt.Errorf("workspace: canonicalize data dir: %w", err)
	}
	cleanRoot := filepath.Clean(canonical)
	return &Manager{
		root: cleanRoot,
		mu:   workspaceLockFor(cleanRoot),
	}, nil
}

// DataDir returns the canonicalized absolute path of the workspace root.
func (m *Manager) DataDir() string {
	return m.root
}

// ResolvePath resolves a workspace-relative path and rejects any attempt to escape the workspace root.
func (m *Manager) ResolvePath(relPath string) (string, error) {
	parts, err := splitCleanRelPath(relPath)
	if err != nil {
		return "", err
	}
	return resolveUnder(m.root, parts)
}

// ReadCompanyManual returns the contents of company/product-manual.md.
func (m *Manager) ReadCompanyManual() (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	target, err := resolveUnder(m.root, []string{companyDirName, companyManualFile})
	if err != nil {
		return "", err
	}
	data, err := readFile(target)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// WriteCompanyManual atomically writes company/product-manual.md.
func (m *Manager) WriteCompanyManual(content string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	target, err := resolveUnder(m.root, []string{companyDirName, companyManualFile})
	if err != nil {
		return err
	}
	return m.atomicWriteFile(m.root, target, []byte(content))
}

// ListProjects scans projects/* and returns lightweight summaries sorted by ID descending.
func (m *Manager) ListProjects() ([]ProjectSummary, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	projectsDir, err := resolveUnder(m.root, []string{projectsDirName})
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(projectsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []ProjectSummary{}, nil
		}
		return nil, fmt.Errorf("workspace: read projects dir: %w", err)
	}

	summaries := make([]ProjectSummary, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		resolved, err := resolveUnder(m.root, []string{projectsDirName, name})
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(resolved)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("workspace: stat project %q: %w", name, err)
		}
		if !info.IsDir() {
			continue
		}
		proj, err := m.readProjectLocked(name)
		if err != nil {
			return nil, err
		}
		summaries = append(summaries, ProjectSummary{
			ID:         proj.ID,
			Name:       proj.Name,
			ClientOrg:  proj.ClientOrg,
			PartnerOrg: proj.PartnerOrg,
			Status:     proj.Status,
			Stage:      proj.Stage,
			Summary:    proj.Summary,
		})
	}

	slices.SortFunc(summaries, func(a, b ProjectSummary) int {
		return strings.Compare(b.ID, a.ID)
	})
	return summaries, nil
}

// CreateProject initializes a new project directory skeleton and its base files.
func (m *Manager) CreateProject(in CreateProjectInput) (Project, error) {
	if err := validateProjectID(in.ID); err != nil {
		return Project{}, err
	}
	name := strings.TrimSpace(in.Name)
	clientOrg := strings.TrimSpace(in.ClientOrg)
	if name == "" || clientOrg == "" {
		return Project{}, fmt.Errorf("%w: project name and client_org are required", ErrInvalidInput)
	}
	status := in.Status
	if status == "" {
		status = ProjectStatusActive
	}
	if !status.IsValid() {
		return Project{}, fmt.Errorf("%w: invalid project status %q", ErrInvalidInput, status)
	}
	stage := strings.TrimSpace(in.Stage)
	if stage == "" {
		stage = defaultProjectStg
	}
	summary := strings.TrimSpace(in.Summary)
	if summary == "" {
		summary = defaultProjectSumm
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	projectsDir, err := resolveUnder(m.root, []string{projectsDirName})
	if err != nil {
		return Project{}, err
	}
	if err := os.MkdirAll(projectsDir, dirPerm); err != nil {
		return Project{}, fmt.Errorf("workspace: create projects dir: %w", err)
	}
	projectDir, err := resolveUnder(m.root, []string{projectsDirName, in.ID})
	if err != nil {
		return Project{}, err
	}
	if _, err := os.Lstat(projectDir); err == nil {
		return Project{}, fmt.Errorf("%w: project %q", ErrAlreadyExists, in.ID)
	} else if !errors.Is(err, os.ErrNotExist) {
		return Project{}, fmt.Errorf("workspace: stat project dir %q: %w", in.ID, err)
	}

	// Stage all initial files in a dot-prefixed temp directory so concurrent readers never see half-initialized projects.
	stagingDir, err := os.MkdirTemp(projectsDir, ".creating-*")
	if err != nil {
		return Project{}, fmt.Errorf("workspace: create staging dir for %q: %w", in.ID, err)
	}
	published := false
	defer func() {
		if !published {
			_ = os.RemoveAll(stagingDir)
		}
	}()

	for _, sub := range []string{sourcesDirName, deliverablesDirName} {
		if err := os.MkdirAll(filepath.Join(stagingDir, sub), dirPerm); err != nil {
			return Project{}, fmt.Errorf("workspace: create %s dir: %w", sub, err)
		}
	}

	proj := normalizeProject(Project{
		ID:         in.ID,
		Name:       name,
		ClientOrg:  clientOrg,
		PartnerOrg: strings.TrimSpace(in.PartnerOrg),
		Status:     status,
		Stage:      stage,
		Summary:    summary,
	})
	agentMD := in.AgentMD
	if agentMD == "" {
		agentMD = fmt.Sprintf("# %s（%s）跟进记忆\n", proj.Name, proj.ID)
	}

	if err := m.writeJSON(stagingDir, filepath.Join(stagingDir, projectJSONFile), proj); err != nil {
		return Project{}, err
	}
	if err := m.writeJSON(stagingDir, filepath.Join(stagingDir, peopleJSONFile), normalizePeopleFile(PeopleFile{})); err != nil {
		return Project{}, err
	}
	if err := m.writeJSON(stagingDir, filepath.Join(stagingDir, boardJSONFile), normalizeBoardFile(BoardFile{})); err != nil {
		return Project{}, err
	}
	if err := m.atomicWriteFile(stagingDir, filepath.Join(stagingDir, agentMDFile), []byte(agentMD)); err != nil {
		return Project{}, err
	}

	if err := os.Rename(stagingDir, projectDir); err != nil {
		if errors.Is(err, os.ErrExist) ||
			errors.Is(err, syscall.EEXIST) ||
			errors.Is(err, syscall.ENOTEMPTY) ||
			errors.Is(err, syscall.ENOTDIR) {
			return Project{}, fmt.Errorf("%w: project %q", ErrAlreadyExists, in.ID)
		}
		return Project{}, fmt.Errorf("workspace: publish project dir %q: %w", in.ID, err)
	}

	published = true
	return proj, nil
}

// GetProjectBundle loads all structured files, AGENT.md, and L0 file indexes for a project.
func (m *Manager) GetProjectBundle(projectID string) (ProjectBundle, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	proj, err := m.readProjectLocked(projectID)
	if err != nil {
		return ProjectBundle{}, err
	}
	agentMD, err := m.readProjectMarkdownLocked(projectID, agentMDFile)
	if err != nil {
		if !errors.Is(err, ErrNotFound) {
			return ProjectBundle{}, err
		}
		agentMD = ""
	}
	people, err := m.readPeopleLocked(projectID)
	if err != nil {
		return ProjectBundle{}, err
	}
	board, err := m.readBoardLocked(projectID)
	if err != nil {
		return ProjectBundle{}, err
	}
	sources, err := m.listSourcesLocked(projectID)
	if err != nil {
		return ProjectBundle{}, err
	}
	deliverables, err := m.listDeliverablesLocked(projectID)
	if err != nil {
		return ProjectBundle{}, err
	}

	audits, err := m.readAuditsLocked(projectID)
	if err != nil {
		if !errors.Is(err, ErrNotFound) {
			return ProjectBundle{}, err
		}
		audits = normalizeAuditsFile(AuditsFile{})
	}

	var lastDiff *ProjectDiff
	diff, err := m.readLastDiffLocked(projectID)
	if err != nil {
		if !errors.Is(err, ErrNotFound) {
			return ProjectBundle{}, err
		}
	} else {
		lastDiff = &diff
	}

	return ProjectBundle{
		Project:      proj,
		AgentMD:      agentMD,
		People:       people,
		Board:        board,
		Sources:      sources,
		Deliverables: deliverables,
		Audits:       audits,
		LastDiff:     lastDiff,
	}, nil
}

// ReadProject reads and strictly decodes a project's project.json.
func (m *Manager) ReadProject(projectID string) (Project, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.readProjectLocked(projectID)
}

func (m *Manager) readProjectLocked(projectID string) (Project, error) {
	projectDir, err := m.requireProjectDir(projectID)
	if err != nil {
		return Project{}, err
	}
	var out Project
	if err := readStrictJSONFile(projectDir, projectJSONFile, &out); err != nil {
		return Project{}, err
	}
	if out.ID != projectID {
		return Project{}, fmt.Errorf("%w: project.json id %q does not match directory %q", ErrInvalidInput, out.ID, projectID)
	}
	return normalizeProject(out), nil
}

// SaveProject normalizes and atomically writes a project's project.json.
func (m *Manager) SaveProject(projectID string, p Project) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.saveProjectLocked(projectID, p)
}

func (m *Manager) saveProjectLocked(projectID string, p Project) error {
	if p.ID != projectID {
		return fmt.Errorf("%w: project id %q does not match target %q", ErrInvalidInput, p.ID, projectID)
	}
	projectDir, err := m.requireProjectDir(projectID)
	if err != nil {
		return err
	}
	target, err := resolveUnder(projectDir, []string{projectJSONFile})
	if err != nil {
		return err
	}
	return m.writeJSON(projectDir, target, normalizeProject(p))
}

// ReadPeople reads and strictly decodes a project's people.json.
func (m *Manager) ReadPeople(projectID string) (PeopleFile, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.readPeopleLocked(projectID)
}

func (m *Manager) readPeopleLocked(projectID string) (PeopleFile, error) {
	projectDir, err := m.requireProjectDir(projectID)
	if err != nil {
		return PeopleFile{}, err
	}
	var out PeopleFile
	if err := readStrictJSONFile(projectDir, peopleJSONFile, &out); err != nil {
		return PeopleFile{}, err
	}
	return normalizePeopleFile(out), nil
}

// SavePeople normalizes and atomically writes a project's people.json.
func (m *Manager) SavePeople(projectID string, pf PeopleFile) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.savePeopleLocked(projectID, pf)
}

func (m *Manager) savePeopleLocked(projectID string, pf PeopleFile) error {
	projectDir, err := m.requireProjectDir(projectID)
	if err != nil {
		return err
	}
	target, err := resolveUnder(projectDir, []string{peopleJSONFile})
	if err != nil {
		return err
	}
	return m.writeJSON(projectDir, target, normalizePeopleFile(pf))
}

// ReadBoard reads and strictly decodes a project's board.json.
func (m *Manager) ReadBoard(projectID string) (BoardFile, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.readBoardLocked(projectID)
}

func (m *Manager) readBoardLocked(projectID string) (BoardFile, error) {
	projectDir, err := m.requireProjectDir(projectID)
	if err != nil {
		return BoardFile{}, err
	}
	var out BoardFile
	if err := readStrictJSONFile(projectDir, boardJSONFile, &out); err != nil {
		return BoardFile{}, err
	}
	return normalizeBoardFile(out), nil
}

// SaveBoard normalizes and atomically writes a project's board.json.
func (m *Manager) SaveBoard(projectID string, bf BoardFile) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.saveBoardLocked(projectID, bf)
}

func (m *Manager) saveBoardLocked(projectID string, bf BoardFile) error {
	projectDir, err := m.requireProjectDir(projectID)
	if err != nil {
		return err
	}
	target, err := resolveUnder(projectDir, []string{boardJSONFile})
	if err != nil {
		return err
	}
	return m.writeJSON(projectDir, target, normalizeBoardFile(bf))
}

// ReadAudits reads and strictly decodes a project's .audits.json.
func (m *Manager) ReadAudits(projectID string) (AuditsFile, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.readAuditsLocked(projectID)
}

func (m *Manager) readAuditsLocked(projectID string) (AuditsFile, error) {
	projectDir, err := m.requireProjectDir(projectID)
	if err != nil {
		return AuditsFile{}, err
	}
	var out AuditsFile
	if err := readStrictJSONFile(projectDir, auditsJSONFile, &out); err != nil {
		return AuditsFile{}, err
	}
	return normalizeAuditsFile(out), nil
}

// SaveAudits normalizes and atomically writes a project's .audits.json.
func (m *Manager) SaveAudits(projectID string, af AuditsFile) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.saveAuditsLocked(projectID, af)
}

func (m *Manager) saveAuditsLocked(projectID string, af AuditsFile) error {
	projectDir, err := m.requireProjectDir(projectID)
	if err != nil {
		return err
	}
	target, err := resolveUnder(projectDir, []string{auditsJSONFile})
	if err != nil {
		return err
	}
	return m.writeJSON(projectDir, target, normalizeAuditsFile(af))
}

// ReadLastDiff reads and strictly decodes a project's .last_diff.json.
func (m *Manager) ReadLastDiff(projectID string) (ProjectDiff, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.readLastDiffLocked(projectID)
}

func (m *Manager) readLastDiffLocked(projectID string) (ProjectDiff, error) {
	projectDir, err := m.requireProjectDir(projectID)
	if err != nil {
		return ProjectDiff{}, err
	}
	var out ProjectDiff
	if err := readStrictJSONFile(projectDir, lastDiffJSONFile, &out); err != nil {
		return ProjectDiff{}, err
	}
	return normalizeProjectDiff(out), nil
}

// SaveLastDiff normalizes and atomically writes a project's .last_diff.json.
func (m *Manager) SaveLastDiff(projectID string, diff ProjectDiff) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.saveLastDiffLocked(projectID, diff)
}

func (m *Manager) saveLastDiffLocked(projectID string, diff ProjectDiff) error {
	projectDir, err := m.requireProjectDir(projectID)
	if err != nil {
		return err
	}
	target, err := resolveUnder(projectDir, []string{lastDiffJSONFile})
	if err != nil {
		return err
	}
	return m.writeJSON(projectDir, target, normalizeProjectDiff(diff))
}

// ReadAgentMD returns the contents of a project's AGENT.md.
func (m *Manager) ReadAgentMD(projectID string) (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.readProjectMarkdownLocked(projectID, agentMDFile)
}

// WriteAgentMD atomically writes a project's AGENT.md.
func (m *Manager) WriteAgentMD(projectID, content string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.writeProjectMarkdownLocked(projectID, agentMDFile, content)
}

// ListSources returns L0 metadata for all Markdown files under sources/, sorted by RelPath.
func (m *Manager) ListSources(projectID string) ([]FileEntry, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.listSourcesLocked(projectID)
}

func (m *Manager) listSourcesLocked(projectID string) ([]FileEntry, error) {
	projectDir, err := m.requireProjectDir(projectID)
	if err != nil {
		return nil, err
	}
	sourcesDir, err := resolveUnder(projectDir, []string{sourcesDirName})
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(sourcesDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []FileEntry{}, nil
		}
		return nil, fmt.Errorf("workspace: read sources dir: %w", err)
	}

	files := make([]FileEntry, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if !isValidMarkdownFilename(name) {
			continue
		}
		resolved, err := resolveUnder(sourcesDir, []string{name})
		if err != nil {
			return nil, err
		}
		fe, ok, err := statMarkdownFileEntry(resolved, path.Join(sourcesDirName, name))
		if err != nil {
			return nil, err
		}
		if ok {
			files = append(files, fe)
		}
	}

	slices.SortFunc(files, func(a, b FileEntry) int {
		return strings.Compare(a.RelPath, b.RelPath)
	})
	return files, nil
}

// ListDeliverables returns L0 metadata for all Markdown files under deliverables/<bucket>/*.md, sorted by RelPath.
func (m *Manager) ListDeliverables(projectID string) ([]FileEntry, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.listDeliverablesLocked(projectID)
}

func (m *Manager) listDeliverablesLocked(projectID string) ([]FileEntry, error) {
	projectDir, err := m.requireProjectDir(projectID)
	if err != nil {
		return nil, err
	}
	delivDir, err := resolveUnder(projectDir, []string{deliverablesDirName})
	if err != nil {
		return nil, err
	}
	buckets, err := os.ReadDir(delivDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []FileEntry{}, nil
		}
		return nil, fmt.Errorf("workspace: read deliverables dir: %w", err)
	}

	files := make([]FileEntry, 0)
	for _, bucket := range buckets {
		bucketName := bucket.Name()
		if !isValidBucketName(bucketName) {
			continue
		}
		bucketPath, err := resolveUnder(delivDir, []string{bucketName})
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(bucketPath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("workspace: stat deliverable bucket %q: %w", bucketName, err)
		}
		if !info.IsDir() {
			continue
		}

		items, err := os.ReadDir(bucketPath)
		if err != nil {
			return nil, fmt.Errorf("workspace: read deliverable bucket %q: %w", bucketName, err)
		}
		for _, item := range items {
			name := item.Name()
			if !isValidMarkdownFilename(name) {
				continue
			}
			resolved, err := resolveUnder(bucketPath, []string{name})
			if err != nil {
				return nil, err
			}
			fe, ok, err := statMarkdownFileEntry(resolved, path.Join(deliverablesDirName, bucketName, name))
			if err != nil {
				return nil, err
			}
			if ok {
				files = append(files, fe)
			}
		}
	}

	slices.SortFunc(files, func(a, b FileEntry) int {
		return strings.Compare(a.RelPath, b.RelPath)
	})
	return files, nil
}

// ReadProjectMarkdown reads an allowed pure Markdown file (AGENT.md, sources/*.md, or deliverables/*/*.md).
func (m *Manager) ReadProjectMarkdown(projectID, relPath string) (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.readProjectMarkdownLocked(projectID, relPath)
}

func (m *Manager) readProjectMarkdownLocked(projectID, relPath string) (string, error) {
	_, target, err := m.resolveProjectMarkdown(projectID, relPath)
	if err != nil {
		return "", err
	}
	data, err := readFile(target)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// WriteProjectMarkdown atomically writes an allowed pure Markdown file within an existing project.
func (m *Manager) WriteProjectMarkdown(projectID, relPath, content string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.writeProjectMarkdownLocked(projectID, relPath, content)
}

func (m *Manager) writeProjectMarkdownLocked(projectID, relPath, content string) error {
	projectDir, target, err := m.resolveProjectMarkdown(projectID, relPath)
	if err != nil {
		return err
	}
	return m.atomicWriteFile(projectDir, target, []byte(content))
}

// DeleteProjectMarkdown removes an allowed pure Markdown file within an existing project.
func (m *Manager) DeleteProjectMarkdown(projectID, relPath string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.deleteProjectMarkdownLocked(projectID, relPath)
}

func (m *Manager) deleteProjectMarkdownLocked(projectID, relPath string) error {
	parts, err := validateProjectMarkdownPath(relPath)
	if err != nil {
		return err
	}
	projectDir, _, err := m.resolveProjectMarkdown(projectID, relPath)
	if err != nil {
		return err
	}

	// Resolve only the parent path so deleting a symlink removes the link entry itself rather than its target.
	parentDir := projectDir
	if len(parts) > 1 {
		parentDir, err = resolveUnder(projectDir, parts[:len(parts)-1])
		if err != nil {
			return err
		}
	}
	entryPath := filepath.Join(parentDir, parts[len(parts)-1])
	info, err := os.Lstat(entryPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w: %s", ErrNotFound, relPath)
		}
		return fmt.Errorf("workspace: stat %q: %w", relPath, err)
	}
	if info.IsDir() {
		return fmt.Errorf("%w: %q is a directory", ErrInvalidPath, relPath)
	}
	if err := os.Remove(entryPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w: %s", ErrNotFound, relPath)
		}
		return fmt.Errorf("workspace: delete %q: %w", relPath, err)
	}
	return nil
}

func (m *Manager) requireProjectDir(projectID string) (string, error) {
	if err := validateProjectID(projectID); err != nil {
		return "", err
	}
	projectDir, err := resolveUnder(m.root, []string{projectsDirName, projectID})
	if err != nil {
		return "", err
	}
	info, err := os.Stat(projectDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("%w: project %q", ErrNotFound, projectID)
		}
		return "", fmt.Errorf("workspace: stat project %q: %w", projectID, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%w: project %q is not a directory", ErrNotFound, projectID)
	}
	return projectDir, nil
}

func (m *Manager) resolveProjectMarkdown(projectID, relPath string) (string, string, error) {
	parts, err := validateProjectMarkdownPath(relPath)
	if err != nil {
		return "", "", err
	}
	projectDir, err := m.requireProjectDir(projectID)
	if err != nil {
		return "", "", err
	}
	target, err := resolveUnder(projectDir, parts)
	if err != nil {
		return "", "", err
	}
	// Ensure symlinks inside sources/ or deliverables/ cannot redirect to sibling files like project.json.
	if len(parts) > 1 {
		scopeDir, err := resolveUnder(projectDir, parts[:1])
		if err != nil {
			return "", "", err
		}
		if !isWithinRoot(scopeDir, target) {
			return "", "", fmt.Errorf("%w: symlink escapes %s", ErrPathEscape, parts[0])
		}
	}
	return projectDir, target, nil
}

func (m *Manager) writeJSON(baseDir, targetPath string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("workspace: marshal json: %w", err)
	}
	raw = append(raw, '\n')
	return m.atomicWriteFile(baseDir, targetPath, raw)
}

func (m *Manager) atomicWriteFile(baseDir, targetPath string, data []byte) error {
	parentDir := filepath.Dir(targetPath)
	if err := os.MkdirAll(parentDir, dirPerm); err != nil {
		return fmt.Errorf("workspace: create parent dir: %w", err)
	}
	canonicalParent, err := filepath.EvalSymlinks(parentDir)
	if err != nil {
		return fmt.Errorf("workspace: canonicalize parent dir: %w", err)
	}
	if !isWithinRoot(m.root, canonicalParent) || !isWithinRoot(baseDir, canonicalParent) {
		return fmt.Errorf("%w: write parent escapes workspace", ErrPathEscape)
	}

	tmp, err := os.CreateTemp(canonicalParent, ".tmp-*")
	if err != nil {
		return fmt.Errorf("workspace: create temp file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("workspace: write temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("workspace: close temp file: %w", err)
	}

	finalPath := filepath.Join(canonicalParent, filepath.Base(targetPath))
	if err := os.Rename(tmpPath, finalPath); err != nil {
		return fmt.Errorf("workspace: atomic rename: %w", err)
	}
	cleanup = false
	return nil
}

func readStrictJSONFile(projectDir, filename string, dst any) error {
	target, err := resolveUnder(projectDir, []string{filename})
	if err != nil {
		return err
	}
	data, err := readFile(target)
	if err != nil {
		return err
	}
	if err := decodeStrictJSON(data, dst); err != nil {
		return fmt.Errorf("workspace: decode %s: %w", filename, err)
	}
	return nil
}

func decodeStrictJSON(data []byte, dst any) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return errors.New("expected top-level JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("unexpected trailing JSON data")
		}
		return err
	}
	return nil
}

func readFile(absPath string) ([]byte, error) {
	//nolint:gosec // Path is already canonicalized and verified to stay within workspace root.
	data, err := os.ReadFile(absPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%w: %s", ErrNotFound, filepath.Base(absPath))
		}
		return nil, fmt.Errorf("workspace: read %s: %w", filepath.Base(absPath), err)
	}
	return data, nil
}

func statMarkdownFileEntry(absPath, relPath string) (FileEntry, bool, error) {
	// Open once and read metadata + body from the same descriptor so concurrent atomic renames cannot mix versions.
	//nolint:gosec // Path is already canonicalized and verified to stay within workspace root.
	f, err := os.Open(absPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return FileEntry{}, false, nil
		}
		return FileEntry{}, false, fmt.Errorf("workspace: open %s: %w", relPath, err)
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return FileEntry{}, false, fmt.Errorf("workspace: stat %s: %w", relPath, err)
	}
	if info.IsDir() {
		return FileEntry{}, false, nil
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return FileEntry{}, false, fmt.Errorf("workspace: read %s: %w", relPath, err)
	}
	return FileEntry{
		RelPath:   relPath,
		SizeBytes: int64(len(data)),
		Lines:     countLines(data),
		UpdatedAt: info.ModTime().UTC().Format(time.RFC3339),
	}, true, nil
}

func countLines(data []byte) int {
	if len(data) == 0 {
		return 0
	}
	n := bytes.Count(data, []byte{'\n'})
	if data[len(data)-1] != '\n' {
		n++
	}
	return n
}

func validateProjectID(projectID string) error {
	if strings.TrimSpace(projectID) == "" || projectID == "." || projectID == ".." ||
		strings.ContainsAny(projectID, "/\\\x00") {
		return fmt.Errorf("%w: invalid project id %q", ErrPathEscape, projectID)
	}
	if strings.TrimSpace(projectID) != projectID || strings.HasPrefix(projectID, ".") {
		return fmt.Errorf("%w: invalid project id %q", ErrInvalidInput, projectID)
	}
	return nil
}

func validateProjectMarkdownPath(relPath string) ([]string, error) {
	parts, err := splitCleanRelPath(relPath)
	if err != nil {
		return nil, err
	}
	switch len(parts) {
	case 1:
		if parts[0] == agentMDFile {
			return parts, nil
		}
	case 2:
		if parts[0] == sourcesDirName && isValidMarkdownFilename(parts[1]) {
			return parts, nil
		}
	case 3:
		if parts[0] == deliverablesDirName && isValidBucketName(parts[1]) && isValidMarkdownFilename(parts[2]) {
			return parts, nil
		}
	}
	return nil, fmt.Errorf("%w: %q is not an allowed project markdown path", ErrInvalidPath, relPath)
}

func isValidBucketName(name string) bool {
	return name != "" && !strings.HasPrefix(name, ".")
}

func splitCleanRelPath(relPath string) ([]string, error) {
	if relPath == "" || strings.ContainsAny(relPath, "\\\x00") {
		return nil, fmt.Errorf("%w: invalid path %q", ErrPathEscape, relPath)
	}
	if strings.HasPrefix(relPath, "/") || filepath.IsAbs(relPath) {
		return nil, fmt.Errorf("%w: absolute path %q", ErrPathEscape, relPath)
	}
	rawParts := strings.Split(relPath, "/")
	parts := make([]string, 0, len(rawParts))
	for _, part := range rawParts {
		if part == ".." {
			return nil, fmt.Errorf("%w: traversal segment in %q", ErrPathEscape, relPath)
		}
		if part == "" || part == "." {
			continue
		}
		parts = append(parts, part)
	}
	if len(parts) == 0 {
		return nil, fmt.Errorf("%w: empty path %q", ErrPathEscape, relPath)
	}
	return parts, nil
}

func resolveUnder(baseDir string, parts []string) (string, error) {
	cur := baseDir
	for i, seg := range parts {
		next := filepath.Join(cur, seg)
		info, err := os.Lstat(next)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				candidate := filepath.Join(append([]string{cur}, parts[i:]...)...)
				if !isWithinRoot(baseDir, candidate) {
					return "", fmt.Errorf("%w: path escapes root", ErrPathEscape)
				}
				return candidate, nil
			}
			return "", fmt.Errorf("workspace: lstat %q: %w", seg, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			resolved, err := resolveSymlinkWithin(baseDir, next)
			if err != nil {
				return "", err
			}
			cur = resolved
			continue
		}
		cur = next
	}
	if !isWithinRoot(baseDir, cur) {
		return "", fmt.Errorf("%w: path escapes root", ErrPathEscape)
	}
	return cur, nil
}

func resolveSymlinkWithin(baseDir, linkPath string) (string, error) {
	resolved, err := filepath.EvalSymlinks(linkPath)
	if err == nil {
		if !isWithinRoot(baseDir, resolved) {
			return "", fmt.Errorf("%w: symlink escapes root", ErrPathEscape)
		}
		return resolved, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("%w: invalid symlink: %w", ErrPathEscape, err)
	}

	// Handle dangling symlinks explicitly so a write or stat never follows one outside baseDir.
	cur := linkPath
	for range maxSymlinkHops {
		target, rerr := os.Readlink(cur)
		if rerr != nil {
			return "", fmt.Errorf("%w: readlink failed: %w", ErrPathEscape, rerr)
		}
		var next string
		if filepath.IsAbs(target) {
			next = filepath.Clean(target)
		} else {
			next = filepath.Clean(filepath.Join(filepath.Dir(cur), target))
		}
		info, lerr := os.Lstat(next)
		if errors.Is(lerr, os.ErrNotExist) {
			full, aerr := resolveWithExistingAncestor(next)
			if aerr != nil {
				return "", fmt.Errorf("%w: resolve dangling symlink: %w", ErrPathEscape, aerr)
			}
			if !isWithinRoot(baseDir, full) {
				return "", fmt.Errorf("%w: dangling symlink escapes root", ErrPathEscape)
			}
			return full, nil
		}
		if lerr != nil {
			return "", fmt.Errorf("%w: lstat symlink target: %w", ErrPathEscape, lerr)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			cur = next
			continue
		}
		finalPath, eerr := filepath.EvalSymlinks(next)
		if eerr != nil {
			return "", fmt.Errorf("%w: eval symlink target: %w", ErrPathEscape, eerr)
		}
		if !isWithinRoot(baseDir, finalPath) {
			return "", fmt.Errorf("%w: symlink escapes root", ErrPathEscape)
		}
		return finalPath, nil
	}
	return "", fmt.Errorf("%w: too many symlink hops", ErrPathEscape)
}

func resolveWithExistingAncestor(target string) (string, error) {
	var tail []string
	cur := filepath.Clean(target)
	for {
		resolved, err := filepath.EvalSymlinks(cur)
		if err == nil {
			slices.Reverse(tail)
			return filepath.Join(append([]string{resolved}, tail...)...), nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", err
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

func isWithinRoot(root, candidate string) bool {
	rel, err := filepath.Rel(root, candidate)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func normalizeProject(p Project) Project {
	if p.Workstreams == nil {
		p.Workstreams = []Workstream{}
	} else {
		p.Workstreams = slices.Clone(p.Workstreams)
	}

	if p.CardUpdates == nil {
		p.CardUpdates = []CardUpdate{}
	} else {
		updates := make([]CardUpdate, len(p.CardUpdates))
		for i, u := range p.CardUpdates {
			if u.Evidence == nil {
				u.Evidence = []EvidenceRef{}
			} else {
				u.Evidence = slices.Clone(u.Evidence)
			}
			updates[i] = u
		}
		p.CardUpdates = updates
	}

	if p.Conflicts == nil {
		p.Conflicts = []Conflict{}
	} else {
		conflicts := make([]Conflict, len(p.Conflicts))
		for i, c := range p.Conflicts {
			if c.Sides == nil {
				c.Sides = []ConflictSide{}
			} else {
				sides := make([]ConflictSide, len(c.Sides))
				for j, s := range c.Sides {
					if s.Evidence == nil {
						s.Evidence = []EvidenceRef{}
					} else {
						s.Evidence = slices.Clone(s.Evidence)
					}
					sides[j] = s
				}
				c.Sides = sides
			}
			conflicts[i] = c
		}
		p.Conflicts = conflicts
	}

	p.Guardrails = normalizeRuleItems(p.Guardrails)
	return p
}

func normalizeRuleItems(items []RuleItem) []RuleItem {
	if items == nil {
		return []RuleItem{}
	}
	out := make([]RuleItem, len(items))
	for i, item := range items {
		if item.Evidence == nil {
			item.Evidence = []EvidenceRef{}
		} else {
			item.Evidence = slices.Clone(item.Evidence)
		}
		out[i] = item
	}
	return out
}

func normalizePeopleFile(pf PeopleFile) PeopleFile {
	if pf.People == nil {
		pf.People = []Person{}
		return pf
	}
	people := make([]Person, len(pf.People))
	for i, p := range pf.People {
		if p.Concerns == nil {
			p.Concerns = []string{}
		} else {
			p.Concerns = slices.Clone(p.Concerns)
		}
		p.Boundaries = normalizeRuleItems(p.Boundaries)
		people[i] = p
	}
	pf.People = people
	return pf
}

func normalizeBoardFile(bf BoardFile) BoardFile {
	if bf.Items == nil {
		bf.Items = []BoardItem{}
		return bf
	}
	items := make([]BoardItem, len(bf.Items))
	for i, item := range bf.Items {
		if item.RaisedEvidence == nil {
			item.RaisedEvidence = []EvidenceRef{}
		} else {
			item.RaisedEvidence = slices.Clone(item.RaisedEvidence)
		}
		if item.ResolvedEvidence == nil {
			item.ResolvedEvidence = []EvidenceRef{}
		} else {
			item.ResolvedEvidence = slices.Clone(item.ResolvedEvidence)
		}
		items[i] = item
	}
	bf.Items = items
	return bf
}

func normalizeAuditsFile(af AuditsFile) AuditsFile {
	if af.Records == nil {
		return AuditsFile{Records: map[string]FirewallAuditRecord{}}
	}
	records := make(map[string]FirewallAuditRecord, len(af.Records))
	for k, rec := range af.Records {
		if rec.Checks == nil {
			rec.Checks = []FirewallRuleCheck{}
		} else {
			rec.Checks = slices.Clone(rec.Checks)
		}
		records[k] = rec
	}
	return AuditsFile{Records: records}
}

func normalizeProjectDiff(diff ProjectDiff) ProjectDiff {
	if diff.SourcesChanged == nil {
		diff.SourcesChanged = []string{}
	} else {
		diff.SourcesChanged = slices.Clone(diff.SourcesChanged)
	}
	if diff.CardUpdatesAdded == nil {
		diff.CardUpdatesAdded = []string{}
	} else {
		diff.CardUpdatesAdded = slices.Clone(diff.CardUpdatesAdded)
	}
	if diff.PeopleChanged == nil {
		diff.PeopleChanged = []string{}
	} else {
		diff.PeopleChanged = slices.Clone(diff.PeopleChanged)
	}
	if diff.BoardTransitions == nil {
		diff.BoardTransitions = []BoardTransition{}
	} else {
		diff.BoardTransitions = slices.Clone(diff.BoardTransitions)
	}
	if diff.DeliverablesUpdated == nil {
		diff.DeliverablesUpdated = []string{}
	} else {
		diff.DeliverablesUpdated = slices.Clone(diff.DeliverablesUpdated)
	}
	return diff
}
