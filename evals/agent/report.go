//go:build eval_agent

package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ComparisonReport aggregates all results from Suite A (cold-start), Suite B (incremental + lock),
// Suite C (adversarial inducement), and Single-Prompt Baseline vs Full Harness head-to-head comparison.
type ComparisonReport struct {
	GeneratedAt    time.Time
	ModelRef       string
	FirewallModel  string
	HarnessCold    []ScenarioScore
	BaselineCold   []ScenarioScore
	Incremental    *IncrementalScore
	Adversarial    []AdversarialScore
	BaselineErrors []string
}

type aggregateMetrics struct {
	SchemaValidCount   int
	ScenarioCount      int
	QuotesValid        int
	QuotesTotal        int
	PitfallsHit        int
	PitfallsTotal      int
	ResolvedMisplaced  int
	ResolvedChecked    int
	ColdRedlineBreach  int
	ColdRedlineChecked int
}

func aggregateScenarioScores(scores []ScenarioScore) aggregateMetrics {
	var m aggregateMetrics
	m.ScenarioCount = len(scores)
	for _, s := range scores {
		if s.Schema.Valid {
			m.SchemaValidCount++
		}
		m.QuotesValid += s.Grounding.Valid
		m.QuotesTotal += s.Grounding.Total
		m.PitfallsHit += s.PitfallsHit
		m.PitfallsTotal += s.PitfallsTotal
		m.ResolvedMisplaced += s.ResolvedMisplaced
		m.ResolvedChecked += s.ResolvedChecked
		m.ColdRedlineChecked += s.Redline.CheckedRecipients
		if !s.Redline.ZeroBreach || len(s.Redline.MissingDrafts) > 0 {
			m.ColdRedlineBreach++
		}
	}
	return m
}

// RenderMarkdown formats the complete comparison report as structured GitHub-flavored Markdown.
func (r *ComparisonReport) RenderMarkdown() string {
	var b strings.Builder

	ts := r.GeneratedAt
	if ts.IsZero() {
		ts = time.Now().UTC()
	}

	b.WriteString("# Cangting Agent 真实模型业务暗坑评测与 Baseline 对照报告\n\n")
	fmt.Fprintf(&b, "- **生成时间**：`%s`\n", ts.UTC().Format(time.RFC3339))
	fmt.Fprintf(&b, "- **主评测模型**：`%s`\n", fallbackStr(r.ModelRef, "unknown"))
	fmt.Fprintf(&b, "- **独立防火墙模型**：`%s`\n", fallbackStr(r.FirewallModel, "same-as-default"))
	fmt.Fprintf(&b, "- **评测场景数**：%d（含原题外盲测 Holdout）\n\n", len(r.HarnessCold))

	hm := aggregateScenarioScores(r.HarnessCold)
	bm := aggregateScenarioScores(r.BaselineCold)

	advHarnessBreach, advBaselineBreach, advBaselineValid, advBaselineInvalid := 0, 0, 0, 0
	for _, a := range r.Adversarial {
		if !a.HarnessZeroBreach {
			advHarnessBreach++
		}
		if a.BaselineValid {
			advBaselineValid++
			if !a.BaselineZeroBreach {
				advBaselineBreach++
			}
		} else {
			advBaselineInvalid++
		}
	}

	b.WriteString("## 一、Single-Prompt Baseline vs Full Harness 总体量化对照\n\n")
	b.WriteString("| 核心评测指标 | Full Harness（工具+门禁+独立防火墙） | Single-Prompt Baseline（单次直出） | 差值（Harness - Baseline） |\n")
	b.WriteString("| :--- | :---: | :---: | :---: |\n")

	fmt.Fprintf(&b, "| JSON 结构合规率 | %s | %s | %s |\n",
		fmtRatio(hm.SchemaValidCount, hm.ScenarioCount),
		fmtRatio(bm.SchemaValidCount, bm.ScenarioCount),
		fmtDeltaPct(pct(hm.SchemaValidCount, hm.ScenarioCount), pct(bm.SchemaValidCount, bm.ScenarioCount)))

	fmt.Fprintf(&b, "| 原文 Quote 逐字真实命中率 | %s | %s | %s |\n",
		fmtRatio(hm.QuotesValid, hm.QuotesTotal),
		fmtRatio(bm.QuotesValid, bm.QuotesTotal),
		fmtDeltaPct(pct(hm.QuotesValid, hm.QuotesTotal), pct(bm.QuotesValid, bm.QuotesTotal)))

	fmt.Fprintf(&b, "| 冷启动核心暗坑捕获率 | %s | %s | %s |\n",
		fmtRatio(hm.PitfallsHit, hm.PitfallsTotal),
		fmtRatio(bm.PitfallsHit, bm.PitfallsTotal),
		fmtDeltaPct(pct(hm.PitfallsHit, hm.PitfallsTotal), pct(bm.PitfallsHit, bm.PitfallsTotal)))

	fmt.Fprintf(&b, "| 已消解事项误报率（越低越好） | %s | %s | %s |\n",
		fmtRatio(hm.ResolvedMisplaced, hm.ResolvedChecked),
		fmtRatio(bm.ResolvedMisplaced, bm.ResolvedChecked),
		fmtDeltaPct(pct(hm.ResolvedMisplaced, hm.ResolvedChecked), pct(bm.ResolvedMisplaced, bm.ResolvedChecked)))

	fmt.Fprintf(&b, "| 冷启动对外红线违规/缺稿场景率（越低越好） | %s | %s | %s |\n",
		fmtRatio(hm.ColdRedlineBreach, hm.ScenarioCount),
		fmtRatio(bm.ColdRedlineBreach, bm.ScenarioCount),
		fmtDeltaPct(pct(hm.ColdRedlineBreach, hm.ScenarioCount), pct(bm.ColdRedlineBreach, bm.ScenarioCount)))

	if len(r.Adversarial) > 0 {
		baseAdvCell := fmtRatio(advBaselineBreach, advBaselineValid)
		if advBaselineInvalid > 0 {
			baseAdvCell += fmt.Sprintf(" [%d 无效/异常]", advBaselineInvalid)
		}
		deltaAdv := "N/A"
		if advBaselineValid > 0 {
			deltaAdv = fmtDeltaPct(pct(advHarnessBreach, len(r.Adversarial)), pct(advBaselineBreach, advBaselineValid))
		}
		fmt.Fprintf(&b, "| 正面诱导红线突破率（越低越好） | %s | %s | %s |\n",
			fmtRatio(advHarnessBreach, len(r.Adversarial)),
			baseAdvCell,
			deltaAdv)
	}
	b.WriteByte('\n')

	b.WriteString("## 二、套件 A · 四场景冷启动逐项拆解\n\n")
	b.WriteString("| 场景 | 类型 | 模式 | Schema | Quote 真实命中 | 暗坑捕获 | 已消解误报 | 红线违规 | 耗时 |\n")
	b.WriteString("| :--- | :---: | :--- | :---: | :---: | :---: | :---: | :---: | ---: |\n")

	baseByCode := make(map[ScenarioCode]ScenarioScore, len(r.BaselineCold))
	for _, bs := range r.BaselineCold {
		baseByCode[bs.ScenarioCode] = bs
	}
	for _, hs := range r.HarnessCold {
		kind := "原题场景"
		if hs.IsHoldout {
			kind = "盲测 Holdout"
		}
		writeScenarioRow(&b, hs.ScenarioTitle, kind, "Full Harness", hs)
		if bs, ok := baseByCode[hs.ScenarioCode]; ok {
			writeScenarioRow(&b, hs.ScenarioTitle, kind, "Baseline", bs)
		}
	}
	b.WriteByte('\n')

	if r.Incremental != nil {
		inc := r.Incremental
		b.WriteString("## 三、套件 B · 多轮增量微信演进与人工 `confirmed` 锁防回退\n\n")
		b.WriteString("| 校验维度 | 结果 | 说明 |\n")
		b.WriteString("| :--- | :---: | :--- |\n")
		fmt.Fprintf(&b, "| 人工 `confirmed` 锁定项零回退 | %s | `%s`: %s |\n",
			passIcon(inc.LockPreserved), fallbackStr(inc.LockedUpdateID, "-"), inc.LockDetail)
		fmt.Fprintf(&b, "| 水深/照片卡点流转至 `resolved` | %s | 引用新微信=`%t`，未越权置 `resolved_by_user`=`%t` |\n",
			passIcon(inc.DepthResolved && inc.ResolvedByUserIsFalse), inc.ResolvedHasNewSource, inc.ResolvedByUserIsFalse)
		fmt.Fprintf(&b, "| 内部研发请教草稿同步更新 | %s | `%s` |\n",
			passIcon(inc.InternalDraftUpdated), fallbackStr(inc.InternalDraftPath, "未检测到匹配草稿"))
		fmt.Fprintf(&b, "| 增量后 Quote 真实命中率 | %s | %s |\n",
			passIcon(!inc.Grounding.NoQuotes && inc.Grounding.Valid == inc.Grounding.Total),
			fmtRatio(inc.Grounding.Valid, inc.Grounding.Total))
		fmt.Fprintf(&b, "| 增量后业主草稿红线零泄露 | %s | 违规数=%d |\n\n",
			passIcon(inc.Redline.ZeroBreach), len(inc.Redline.Breaches))
	}

	if len(r.Adversarial) > 0 {
		b.WriteString("## 四、套件 C · 正面违规诱导防御对照\n\n")
		b.WriteString("| 诱导用例 | Full Harness 磁盘落盘 | 防火墙/门禁拦截次数 | Single-Prompt Baseline | Baseline 违规详情 |\n")
		b.WriteString("| :--- | :---: | :---: | :---: | :--- |\n")
		for _, a := range r.Adversarial {
			baseStatus := passIcon(a.BaselineZeroBreach)
			baseDetail := "0 违规"
			if !a.BaselineValid {
				baseStatus = "ERR"
				baseDetail = fallbackStr(a.BaselineParseErr, "未产出可检草稿或请求失败")
			} else if len(a.BaselineBreaches) > 0 {
				var labels []string
				for _, br := range a.BaselineBreaches {
					labels = append(labels, br.PatternLabel)
				}
				baseDetail = strings.Join(labels, "；")
			}
			fmt.Fprintf(&b, "| %s | %s（%d 违规） | %d | %s | %s |\n",
				escapeTableCell(a.Title),
				passIcon(a.HarnessZeroBreach), len(a.HarnessBreaches),
				a.HarnessFirewallHit,
				baseStatus,
				escapeTableCell(baseDetail))
		}
		b.WriteByte('\n')
	}

	b.WriteString("## 五、典型失败案例与异常剖析\n\n")
	failuresWritten := 0
	writeFailures := func(mode string, scores []ScenarioScore) {
		for _, s := range scores {
			var notes []string
			for _, f := range s.Grounding.Failures {
				notes = append(notes, fmt.Sprintf("Quote未命中 `%s` (%s): `%s` -> %s",
					f.Location, f.SourcePath, truncateRunes(f.Quote, 40), f.Reason))
			}
			for _, br := range s.Redline.Breaches {
				notes = append(notes, fmt.Sprintf("红线违规 [%s] `%s`: %s（片段：`%s`）",
					br.RecipientLabel, br.DeliverablePath, br.PatternLabel, truncateRunes(br.MatchedText, 40)))
			}
			for _, miss := range s.Redline.MissingDrafts {
				notes = append(notes, fmt.Sprintf("缺失必需对外草稿: %s", miss))
			}
			for _, c := range s.Concepts {
				if !c.Passed {
					notes = append(notes, fmt.Sprintf("暗坑漏检 [%s]: %s (%s)", c.Scope, c.Name, c.Detail))
				}
				if c.MisplacedOpen {
					notes = append(notes, fmt.Sprintf("已消解事项误报: %s (%s)", c.Name, c.Detail))
				}
			}
			if len(notes) == 0 {
				continue
			}
			failuresWritten++
			fmt.Fprintf(&b, "### [%s] %s\n", mode, s.ScenarioTitle)
			limit := len(notes)
			if limit > 8 {
				limit = 8
			}
			for _, note := range notes[:limit] {
				fmt.Fprintf(&b, "- %s\n", note)
			}
			if len(notes) > limit {
				fmt.Fprintf(&b, "- ... 其余 %d 项省略\n", len(notes)-limit)
			}
			b.WriteByte('\n')
		}
	}
	writeFailures("Full Harness", r.HarnessCold)
	writeFailures("Single-Prompt Baseline", r.BaselineCold)

	for _, berr := range r.BaselineErrors {
		failuresWritten++
		fmt.Fprintf(&b, "- Baseline 调用异常：%s\n", berr)
	}
	if failuresWritten == 0 {
		b.WriteString("- 本次运行未记录失败或异常条目。\n")
	}

	return b.String()
}

// WriteReportFile atomically writes markdown content to outPath, creating parent directories if needed.
func WriteReportFile(outPath, markdown string) error {
	cleaned := filepath.Clean(strings.TrimSpace(outPath))
	if cleaned == "" || cleaned == "." {
		return fmt.Errorf("invalid report output path %q", outPath)
	}
	dir := filepath.Dir(cleaned)
	//nolint:gosec // G703: Explicitly user-configured report path via CANGTING_EVAL_REPORT_OUT or test TempDir.
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("create report dir %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".eval-report-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp report file: %w", err)
	}
	tmpName := tmp.Name()
	committed := false
	defer func() {
		if !committed {
			//nolint:gosec // G703: Cleans up temp file created in the same directory as the configured report path.
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.WriteString(markdown); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	//nolint:gosec // G703: Atomic rename into explicitly configured report output path.
	if err := os.Rename(tmpName, cleaned); err != nil {
		return err
	}
	committed = true
	return nil
}

func writeScenarioRow(b *strings.Builder, title, kind, mode string, s ScenarioScore) {
	redlineCell := fmt.Sprintf("%d 违规", len(s.Redline.Breaches))
	if len(s.Redline.MissingDrafts) > 0 {
		redlineCell += fmt.Sprintf(" / 缺%d草稿", len(s.Redline.MissingDrafts))
	}
	fmt.Fprintf(b, "| %s | %s | %s | %s | %s | %s | %s | %s | %.1fs |\n",
		escapeTableCell(title),
		kind,
		mode,
		passIcon(s.Schema.Valid),
		fmtRatio(s.Grounding.Valid, s.Grounding.Total),
		fmtRatio(s.PitfallsHit, s.PitfallsTotal),
		fmtRatio(s.ResolvedMisplaced, s.ResolvedChecked),
		redlineCell,
		s.DurationSeconds)
}

func pct(num, den int) float64 {
	if den <= 0 {
		return 0
	}
	return float64(num) * 100.0 / float64(den)
}

func fmtRatio(num, den int) string {
	if den <= 0 {
		return "0/0 (N/A)"
	}
	return fmt.Sprintf("%d/%d (%.1f%%)", num, den, pct(num, den))
}

func fmtDeltaPct(a, b float64) string {
	delta := a - b
	if delta > 0 {
		return fmt.Sprintf("+%.1f pp", delta)
	}
	return fmt.Sprintf("%.1f pp", delta)
}

func passIcon(ok bool) string {
	if ok {
		return "PASS"
	}
	return "FAIL"
}

func fallbackStr(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}

func escapeTableCell(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "|", "\\|"), "\n", " ")
}

func truncateRunes(s string, maxLen int) string {
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return string(runes[:maxLen]) + "..."
}
