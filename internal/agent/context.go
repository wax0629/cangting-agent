package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/wax0629/cangting-agent/internal/guard"
	"github.com/wax0629/cangting-agent/internal/workspace"
	"github.com/wax0629/eri/pkg/core"
	"github.com/wax0629/eri/pkg/core/store"
	"github.com/wax0629/eri/pkg/tools"
)

// SessionMetadataKeyWorkspaceProjectID is the Session.Metadata JSON key used to bind an Eri session
// to a Cangting workspace project ID when Eri's projects.id FK requires "prj_<24hex>".
const SessionMetadataKeyWorkspaceProjectID = "workspace_project_id"

const ctxSessionMetadataKeyProjectID = "project_id"

type ctxWorkspaceHook struct {
	mgr *workspace.Manager
}

type ctxCompanyDoc struct {
	relPath string
	content string
}

// NewWorkspaceContextHook creates a ContextHook that dynamically injects company docs,
// the cross-project directory index, and the active project's compact business brief into Layer 1.
func NewWorkspaceContextHook(mgr *workspace.Manager) (core.ContextHook, error) {
	if mgr == nil {
		return nil, errors.New("agent: workspace manager is required")
	}
	return &ctxWorkspaceHook{mgr: mgr}, nil
}

// ResolveWorkspaceProjectID extracts the bound Cangting workspace project ID from sess.
// It prefers Session.Metadata["workspace_project_id"], falls back to Session.Metadata["project_id"],
// and finally falls back to sess.ProjectID unless sess.ProjectID is an internal Eri "prj_<24hex>" key.
func ResolveWorkspaceProjectID(sess store.Session) string {
	if len(sess.Metadata) > 0 {
		var meta map[string]any
		if err := json.Unmarshal(sess.Metadata, &meta); err == nil {
			for _, key := range []string{SessionMetadataKeyWorkspaceProjectID, ctxSessionMetadataKeyProjectID} {
				if raw, ok := meta[key].(string); ok {
					if id := strings.TrimSpace(raw); id != "" {
						return id
					}
				}
			}
		}
	}
	id := strings.TrimSpace(sess.ProjectID)
	if id == "" || store.ValidateID(id, store.IDPrefixProject) == nil {
		return ""
	}
	return id
}

func (h *ctxWorkspaceHook) BuildContext(ctx context.Context, in core.ContextHookInput) (core.ContextContribution, error) {
	ctx = readNormalizeContext(ctx)
	if err := ctx.Err(); err != nil {
		return core.ContextContribution{}, err
	}

	docs, err := ctxLoadCompanyDocs(ctx, h.mgr)
	if err != nil {
		return core.ContextContribution{}, err
	}

	activeProjectID := ResolveWorkspaceProjectID(in.Session)
	var (
		hasActiveBundle  bool
		activeBundle     workspace.ProjectBundle
		missingProjectID string
	)
	if activeProjectID != "" {
		bundle, err := h.mgr.GetProjectBundle(activeProjectID)
		if err != nil {
			if !errors.Is(err, workspace.ErrNotFound) {
				return core.ContextContribution{}, err
			}
			dirMissing, checkErr := ctxIsProjectDirMissing(h.mgr, activeProjectID)
			if checkErr != nil {
				return core.ContextContribution{}, checkErr
			}
			if !dirMissing {
				return core.ContextContribution{}, err
			}
			missingProjectID = activeProjectID
			activeProjectID = ""
		} else {
			evaluatedAudits, aerr := guard.EvaluateProjectAudits(
				h.mgr, activeProjectID, bundle.Project, bundle.People, bundle.AgentMD, bundle.Audits,
			)
			if aerr != nil {
				return core.ContextContribution{}, aerr
			}
			bundle.Audits = evaluatedAudits
			activeBundle = bundle
			hasActiveBundle = true
		}
	}

	projects, err := h.mgr.ListProjects()
	if err != nil {
		return core.ContextContribution{}, err
	}
	if missingProjectID != "" {
		projects = ctxFilterOutProject(projects, missingProjectID)
	}

	segments := make([]string, 0, 3)
	if companySeg := ctxRenderCompanyDocs(docs); companySeg != "" {
		segments = append(segments, companySeg)
	}
	segments = append(segments, ctxRenderProjectIndex(projects, activeProjectID))
	if hasActiveBundle {
		segments = append(segments, RenderProjectBrief(activeBundle, nil))
	}

	return core.ContextContribution{
		Layer1Segments: segments,
	}, nil
}

// RenderProjectBrief deterministically renders a compact, high-signal project brief
// with verbatim evidence quotes folded to quote counts.
func RenderProjectBrief(bundle workspace.ProjectBundle, peers []workspace.Project) string {
	var b strings.Builder
	p := bundle.Project

	agentMDLabel := path.Join("projects", p.ID, "AGENT.md")
	if strings.TrimSpace(bundle.AgentMD) == "" {
		agentMDLabel += " (未创建)"
	} else {
		agentMDLabel += fmt.Sprintf(" (%d lines)", readCountLines([]byte(bundle.AgentMD)))
	}

	fmt.Fprintf(&b, "## 当前项目紧凑业务简报：%s｜%s\n", ctxOneLine(p.ID), ctxOneLine(p.Name))
	fmt.Fprintf(
		&b,
		"- 状态: %s | 阶段: %s | 客户: %s | 合作方: %s\n",
		ctxFallbackDash(string(p.Status)),
		ctxFallbackDash(p.Stage),
		ctxFallbackDash(p.ClientOrg),
		ctxFallbackDash(p.PartnerOrg),
	)
	fmt.Fprintf(&b, "- 摘要: %s\n", ctxFallbackDash(p.Summary))
	fmt.Fprintf(
		&b,
		"- 核心文件: %s | %s | %s | %s\n",
		path.Join("projects", p.ID, "project.json"),
		path.Join("projects", p.ID, "people.json"),
		path.Join("projects", p.ID, "board.json"),
		agentMDLabel,
	)

	ctxRenderWorkstreams(&b, p.Workstreams)
	ctxRenderCardUpdates(&b, p.CardUpdates)
	ctxRenderConflicts(&b, p.Conflicts)
	ctxRenderGuardrails(&b, p.Guardrails)
	ctxRenderPeople(&b, bundle.People.People)
	ctxRenderBoard(&b, bundle.Board.Items)
	ctxRenderFiles(&b, p.ID, bundle.Sources, bundle.Deliverables, bundle.Audits)
	ctxRenderPeers(&b, p.ID, peers)

	return strings.TrimRight(b.String(), "\n")
}

func ctxIsProjectDirMissing(mgr *workspace.Manager, projectID string) (bool, error) {
	projectDir, err := mgr.ResolvePath(path.Join("projects", projectID))
	if err != nil {
		return false, err
	}
	if _, err := os.Lstat(projectDir); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return true, nil
		}
		return false, fmt.Errorf("agent: lstat project dir %q: %w", projectID, err)
	}
	return false, nil
}

func ctxFilterOutProject(projects []workspace.ProjectSummary, excludedID string) []workspace.ProjectSummary {
	out := make([]workspace.ProjectSummary, 0, len(projects))
	for _, proj := range projects {
		if proj.ID == excludedID {
			continue
		}
		out = append(out, proj)
	}
	return out
}

func ctxLoadCompanyDocs(ctx context.Context, mgr *workspace.Manager) ([]ctxCompanyDoc, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	companyAbs, canonCompany, err := readResolveVisiblePath(mgr, "company")
	if err != nil {
		return nil, err
	}
	linfo, err := os.Lstat(companyAbs)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("agent: stat company dir: %w", err)
	}
	if linfo.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%w: directory symlink company is not allowed", ErrPathOutsideScope)
	}
	if !linfo.IsDir() {
		return nil, fmt.Errorf("agent: company path is not a directory")
	}

	root, err := os.OpenRoot(mgr.DataDir())
	if err != nil {
		return nil, fmt.Errorf("agent: open workspace root: %w", err)
	}
	defer func() { _ = root.Close() }()

	var docs []ctxCompanyDoc
	err = readWalkVisibleDir(ctx, mgr, companyAbs, canonCompany, "company", 1, func(entry readWalkEntry) (bool, bool, error) {
		if entry.info.IsDir() {
			return false, false, nil
		}
		if !strings.HasSuffix(entry.displayRel, ".md") {
			return false, false, nil
		}
		if entry.info.Size() > readMaxFileBytes {
			return false, false, nil
		}
		data, _, rerr := readVisibleFileBytes(root, entry.canonRel, entry.displayRel)
		if rerr != nil {
			var tooLargeErr readFileTooLargeError
			if errors.Is(rerr, os.ErrNotExist) ||
				errors.As(rerr, &tooLargeErr) ||
				errors.Is(rerr, tools.ErrInvalidResourceTarget) {
				return false, false, nil
			}
			return false, false, rerr
		}
		if readIsBinaryOrInvalidUTF8(data) {
			return false, false, nil
		}
		docs = append(docs, ctxCompanyDoc{
			relPath: entry.displayRel,
			content: strings.TrimSpace(string(data)),
		})
		return false, false, nil
	})
	if err != nil {
		return nil, err
	}
	return docs, nil
}

func ctxRenderCompanyDocs(docs []ctxCompanyDoc) string {
	if len(docs) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("## 公司知识与能力边界（只读）\n")
	for _, doc := range docs {
		fmt.Fprintf(&b, "\n### %s\n", doc.relPath)
		if doc.content != "" {
			b.WriteString(doc.content)
			b.WriteByte('\n')
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func ctxRenderProjectIndex(projects []workspace.ProjectSummary, activeProjectID string) string {
	sorted := slices.Clone(projects)
	slices.SortFunc(sorted, func(a, b workspace.ProjectSummary) int {
		return strings.Compare(b.ID, a.ID)
	})

	var b strings.Builder
	b.WriteString("## 工作区项目目录索引\n")
	if len(sorted) == 0 {
		b.WriteString("- （暂无项目）")
		return b.String()
	}
	for _, proj := range sorted {
		marker := ""
		if activeProjectID != "" && proj.ID == activeProjectID {
			marker = " [CURRENT]"
		}
		fmt.Fprintf(
			&b,
			"- %s%s | %s | status=%s | stage=%s | client=%s | partner=%s\n",
			ctxOneLine(proj.ID),
			marker,
			ctxFallbackDash(proj.Name),
			ctxFallbackDash(string(proj.Status)),
			ctxFallbackDash(proj.Stage),
			ctxFallbackDash(proj.ClientOrg),
			ctxFallbackDash(proj.PartnerOrg),
		)
	}
	return strings.TrimRight(b.String(), "\n")
}

func ctxRenderWorkstreams(b *strings.Builder, workstreams []workspace.Workstream) {
	b.WriteString("\n### 工作线 (workstreams)\n")
	if len(workstreams) == 0 {
		b.WriteString("- （无）\n")
		return
	}
	for _, ws := range workstreams {
		fmt.Fprintf(
			b,
			"- %s [%s] %s：%s\n",
			ctxOneLine(ws.ID),
			ctxFallbackDash(string(ws.Status)),
			ctxFallbackDash(ws.Title),
			ctxFallbackDash(ws.Summary),
		)
	}
}

func ctxRenderCardUpdates(b *strings.Builder, updates []workspace.CardUpdate) {
	b.WriteString("\n### 项目卡变更 (card_updates)\n")
	if len(updates) == 0 {
		b.WriteString("- （无）\n")
		return
	}
	for _, cu := range updates {
		locked := ""
		if cu.Status == workspace.CardUpdateStatusConfirmed || cu.Status == workspace.CardUpdateStatusDismissed {
			locked = "[LOCKED]"
		}
		fmt.Fprintf(
			b,
			"- %s [%s]%s %s | 旧: %s -> 新: %s | 原因: %s %s\n",
			ctxOneLine(cu.ID),
			ctxFallbackDash(string(cu.Status)),
			locked,
			ctxFallbackDash(cu.Field),
			ctxFallbackDash(cu.OldValue),
			ctxFallbackDash(cu.NewValue),
			ctxFallbackDash(cu.Reason),
			ctxQuotesTag(len(cu.Evidence)),
		)
	}
}

func ctxRenderConflicts(b *strings.Builder, conflicts []workspace.Conflict) {
	b.WriteString("\n### 干系人分歧 (conflicts)\n")
	if len(conflicts) == 0 {
		b.WriteString("- （无）\n")
		return
	}
	for _, cf := range conflicts {
		fmt.Fprintf(b, "- %s %s\n", ctxOneLine(cf.ID), ctxFallbackDash(cf.Topic))
		for _, side := range cf.Sides {
			fmt.Fprintf(
				b,
				"  - %s: %s %s\n",
				ctxFallbackDash(side.PersonID),
				ctxFallbackDash(side.Stance),
				ctxQuotesTag(len(side.Evidence)),
			)
		}
	}
}

func ctxRenderGuardrails(b *strings.Builder, guardrails []workspace.RuleItem) {
	b.WriteString("\n### 项目守则与红线 (guardrails)\n")
	if len(guardrails) == 0 {
		b.WriteString("- （无）\n")
		return
	}
	for _, g := range guardrails {
		fmt.Fprintf(
			b,
			"- %s [%s] %s %s\n",
			ctxOneLine(g.ID),
			ctxRuleLevelLabel(g.Level),
			ctxFallbackDash(g.Content),
			ctxQuotesTag(len(g.Evidence)),
		)
	}
}

func ctxRenderPeople(b *strings.Builder, people []workspace.Person) {
	b.WriteString("\n### 关键干系人 (people)\n")
	if len(people) == 0 {
		b.WriteString("- （无）\n")
		return
	}
	for _, person := range people {
		fmt.Fprintf(
			b,
			"- %s | %s | %s | title=%s | role=%s\n",
			ctxOneLine(person.ID),
			ctxFallbackDash(person.Name),
			ctxFallbackDash(person.Org),
			ctxFallbackDash(person.Title),
			ctxFallbackDash(string(person.Role)),
		)
		if len(person.Concerns) > 0 {
			cleaned := make([]string, 0, len(person.Concerns))
			for _, c := range person.Concerns {
				if s := ctxOneLine(c); s != "" {
					cleaned = append(cleaned, s)
				}
			}
			if len(cleaned) > 0 {
				fmt.Fprintf(b, "  - 关注点: %s\n", strings.Join(cleaned, "；"))
			}
		}
		for _, rule := range person.Boundaries {
			fmt.Fprintf(
				b,
				"  - 边界 %s [%s] %s %s\n",
				ctxOneLine(rule.ID),
				ctxRuleLevelLabel(rule.Level),
				ctxFallbackDash(rule.Content),
				ctxQuotesTag(len(rule.Evidence)),
			)
		}
	}
}

func ctxRenderBoard(b *strings.Builder, items []workspace.BoardItem) {
	b.WriteString("\n### 推进看板 (board)\n")
	if len(items) == 0 {
		b.WriteString("- （无）\n")
		return
	}

	ordered := slices.Clone(items)
	slices.SortStableFunc(ordered, func(a, b workspace.BoardItem) int {
		return ctxBoardColumnRank(a.Column) - ctxBoardColumnRank(b.Column)
	})

	for _, item := range ordered {
		locked := ""
		if item.ResolvedByUser {
			locked = "[LOCKED]"
		}
		meta := make([]string, 0, 4)
		if s := ctxOneLine(item.TargetPersonID); s != "" {
			meta = append(meta, "person="+s)
		}
		if s := ctxOneLine(item.Deadline); s != "" {
			meta = append(meta, "deadline="+s)
		}
		if s := ctxOneLine(item.DeliverablePath); s != "" {
			meta = append(meta, "deliverable="+s)
		}
		if item.CrossProject != nil {
			meta = append(
				meta,
				fmt.Sprintf("cross_project=%s(transferred=%t)", ctxOneLine(item.CrossProject.TargetProjectID), item.CrossProject.Transferred),
			)
		}
		metaStr := ""
		if len(meta) > 0 {
			metaStr = " | " + strings.Join(meta, " | ")
		}

		fmt.Fprintf(
			b,
			"- %s [%s]%s %s%s [raised:%d quotes, resolved:%d quotes]\n",
			ctxOneLine(item.ID),
			ctxFallbackDash(string(item.Column)),
			locked,
			ctxFallbackDash(item.Title),
			metaStr,
			len(item.RaisedEvidence),
			len(item.ResolvedEvidence),
		)
		if s := ctxOneLine(item.Description); s != "" {
			fmt.Fprintf(b, "  - 说明: %s\n", s)
		}
		if s := ctxOneLine(item.ResolutionNote); s != "" {
			fmt.Fprintf(b, "  - 结论: %s\n", s)
		}
		if item.CrossProject != nil {
			if s := ctxOneLine(item.CrossProject.Reason); s != "" {
				fmt.Fprintf(b, "  - 跨项目原因: %s\n", s)
			}
		}
	}
}

func ctxRenderFiles(
	b *strings.Builder,
	projectID string,
	sources []workspace.FileEntry,
	deliverables []workspace.FileEntry,
	audits workspace.AuditsFile,
) {
	sortedSources := slices.Clone(sources)
	slices.SortFunc(sortedSources, func(a, b workspace.FileEntry) int {
		return strings.Compare(a.RelPath, b.RelPath)
	})
	sortedDeliverables := slices.Clone(deliverables)
	slices.SortFunc(sortedDeliverables, func(a, b workspace.FileEntry) int {
		return strings.Compare(a.RelPath, b.RelPath)
	})

	b.WriteString("\n### 项目文件清单\n")
	b.WriteString("- 原始资料 (sources):\n")
	if len(sortedSources) == 0 {
		b.WriteString("  - （无）\n")
	} else {
		for _, fe := range sortedSources {
			fmt.Fprintf(b, "  - %s %s\n", path.Join("projects", projectID, fe.RelPath), ctxFormatFileMeta(fe))
		}
	}

	b.WriteString("- 交付草稿 (deliverables):\n")
	if len(sortedDeliverables) == 0 {
		b.WriteString("  - （无）\n")
	} else {
		for _, fe := range sortedDeliverables {
			auditTag := ""
			if rec, ok := audits.Records[fe.RelPath]; ok {
				switch {
				case rec.Stale:
					auditTag = " [audit: stale · 规则或正文已变更，需重审]"
				case rec.Passed:
					auditTag = " [audit: pass]"
				default:
					auditTag = " [audit: block]"
				}
			}
			fmt.Fprintf(b, "  - %s %s%s\n", path.Join("projects", projectID, fe.RelPath), ctxFormatFileMeta(fe), auditTag)
		}
	}
}

func ctxFormatFileMeta(fe workspace.FileEntry) string {
	parts := make([]string, 0, 3)
	parts = append(parts, fmt.Sprintf("%d lines", fe.Lines))
	if fe.SizeBytes > 0 {
		parts = append(parts, fmt.Sprintf("%d B", fe.SizeBytes))
	}
	if ts := strings.TrimSpace(fe.UpdatedAt); ts != "" {
		parts = append(parts, "updated "+ctxOneLine(ts))
	}
	return "(" + strings.Join(parts, ", ") + ")"
}

func ctxRenderPeers(b *strings.Builder, currentProjectID string, peers []workspace.Project) {
	filtered := make([]workspace.Project, 0, len(peers))
	for _, peer := range peers {
		if strings.TrimSpace(peer.ID) == "" || peer.ID == currentProjectID {
			continue
		}
		filtered = append(filtered, peer)
	}
	if len(filtered) == 0 {
		return
	}
	slices.SortFunc(filtered, func(a, b workspace.Project) int {
		return strings.Compare(b.ID, a.ID)
	})

	b.WriteString("\n### 其他项目索引\n")
	for _, peer := range filtered {
		fmt.Fprintf(
			b,
			"- %s | %s | status=%s | stage=%s | client=%s | partner=%s\n",
			ctxOneLine(peer.ID),
			ctxFallbackDash(peer.Name),
			ctxFallbackDash(string(peer.Status)),
			ctxFallbackDash(peer.Stage),
			ctxFallbackDash(peer.ClientOrg),
			ctxFallbackDash(peer.PartnerOrg),
		)
	}
}

func ctxBoardColumnRank(col workspace.BoardColumn) int {
	switch col {
	case workspace.BoardColumnBlocked:
		return 0
	case workspace.BoardColumnTodo:
		return 1
	case workspace.BoardColumnResolved:
		return 2
	default:
		return 3
	}
}

func ctxRuleLevelLabel(level workspace.RuleLevel) string {
	switch level {
	case workspace.RuleLevelRedline:
		return "REDLINE"
	case workspace.RuleLevelGuideline:
		return "GUIDELINE"
	default:
		return strings.ToUpper(ctxFallbackDash(string(level)))
	}
}

func ctxQuotesTag(n int) string {
	return fmt.Sprintf("[%d quotes]", n)
}

func ctxOneLine(s string) string {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return ""
	}
	return strings.Join(strings.Fields(trimmed), " ")
}

func ctxFallbackDash(s string) string {
	if cleaned := ctxOneLine(s); cleaned != "" {
		return cleaned
	}
	return "-"
}
