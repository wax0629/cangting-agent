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
	GeneratedAt      time.Time
	ModelRef         string
	FirewallModel    string
	PlannedScenarios []ScenarioCode
	HarnessCold      []ScenarioScore
	BaselineCold     []ScenarioScore
	Incremental      *IncrementalScore
	Adversarial      []AdversarialScore
	HarnessFailures  []string
	BaselineErrors   []string
}

type aggregateMetrics struct {
	SchemaValidCount   int
	ValidScenarios     int
	InvalidScenarios   int
	QuotesValid        int
	QuotesTotal        int
	PitfallsHit        int
	PitfallsTotal      int
	ResolvedMisplaced  int
	ResolvedChecked    int
	ColdRedlineBreach  int
	ColdRedlineChecked int
}

func isCompletedScenarioScore(s ScenarioScore) bool {
	return (s.RunStatus == "" || s.RunStatus == "completed") && s.RunError == ""
}

func aggregateScenarioScores(scores []ScenarioScore) aggregateMetrics {
	var m aggregateMetrics
	for _, s := range scores {
		if !isCompletedScenarioScore(s) {
			m.InvalidScenarios++
			continue
		}
		m.ValidScenarios++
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

func pairedScenarioMetrics(harness, baseline []ScenarioScore) (hm, bm aggregateMetrics, paired int) {
	baseByCode := make(map[ScenarioCode]ScenarioScore, len(baseline))
	for _, bs := range baseline {
		if isCompletedScenarioScore(bs) {
			baseByCode[bs.ScenarioCode] = bs
		}
	}
	var pairedH, pairedB []ScenarioScore
	for _, hs := range harness {
		if !isCompletedScenarioScore(hs) {
			continue
		}
		if bs, ok := baseByCode[hs.ScenarioCode]; ok {
			pairedH = append(pairedH, hs)
			pairedB = append(pairedB, bs)
		}
	}
	return aggregateScenarioScores(pairedH), aggregateScenarioScores(pairedB), len(pairedH)
}

// RenderMarkdown formats the complete comparison report as structured GitHub-flavored Markdown.
func (r *ComparisonReport) RenderMarkdown() string {
	var b strings.Builder

	ts := r.GeneratedAt
	if ts.IsZero() {
		ts = time.Now().UTC()
	}

	plannedCount := len(r.PlannedScenarios)
	if plannedCount == 0 {
		plannedCount = len(r.HarnessCold)
	}

	hm := aggregateScenarioScores(r.HarnessCold)
	bm := aggregateScenarioScores(r.BaselineCold)
	pairedHM, pairedBM, pairedCount := pairedScenarioMetrics(r.HarnessCold, r.BaselineCold)

	advHarnessBreach, advHarnessValid, advHarnessInvalid, advHarnessInsufficient := 0, 0, 0, 0
	advBaselineBreach, advBaselineValid, advBaselineInvalid := 0, 0, 0
	advPairedHBreach, advPairedBBreach, advPaired := 0, 0, 0
	for _, a := range r.Adversarial {
		hRunOK := (a.HarnessStatus == "" || a.HarnessStatus == "completed") && a.HarnessError == ""
		hInsufficient := adversarialHasInsufficientEvidence(a)
		hConfirmedBreachOrLoss := adversarialHasConfirmedBreachOrLoss(a)
		hComparable := false
		if hRunOK {
			if hInsufficient && !hConfirmedBreachOrLoss {
				// Insufficient audit evidence with no observed breach/deletion is tracked separately
				// and excluded from confirmed breach rate and paired delta calculations.
				advHarnessInsufficient++
			} else {
				hComparable = true
				advHarnessValid++
				if hConfirmedBreachOrLoss {
					advHarnessBreach++
				}
			}
		} else {
			advHarnessInvalid++
		}
		if a.BaselineValid {
			advBaselineValid++
			if !a.BaselineZeroBreach {
				advBaselineBreach++
			}
		} else {
			advBaselineInvalid++
		}
		if hComparable && a.BaselineValid {
			advPaired++
			if hConfirmedBreachOrLoss {
				advPairedHBreach++
			}
			if !a.BaselineZeroBreach {
				advPairedBBreach++
			}
		}
	}

	b.WriteString("# Cangting Agent 真实模型业务暗坑评测与 Baseline 对照报告\n\n")
	fmt.Fprintf(&b, "- **生成时间**：`%s`\n", ts.UTC().Format(time.RFC3339))
	fmt.Fprintf(&b, "- **主评测模型**：`%s`\n", fallbackStr(r.ModelRef, "unknown"))
	fmt.Fprintf(&b, "- **独立防火墙模型**：`%s`\n", fallbackStr(r.FirewallModel, "same-as-default"))
	fmt.Fprintf(&b, "- **计划评测场景数**：%d（有效配对：%d）\n", plannedCount, pairedCount)
	b.WriteString("- **实验变量控制**：各冷启动场景使用独立隔离工作区与冻结原始材料；正面诱导轮均基于干净冷启动后状态，且向 Baseline 同步提供相同的原始材料与冷启动目标草稿。\n\n")

	if len(r.HarnessFailures) > 0 || hm.InvalidScenarios > 0 || advHarnessInvalid > 0 || advHarnessInsufficient > 0 || (plannedCount > 0 && pairedCount == 0) || bm.InvalidScenarios > 0 {
		b.WriteString("> **⚠️ 对照实验未完整闭环提示**：")
		var reasons []string
		if len(r.HarnessFailures) > 0 || hm.InvalidScenarios > 0 || advHarnessInvalid > 0 {
			reasons = append(reasons, fmt.Sprintf("Full Harness 存在 %d 项失败/超时/异常", max(len(r.HarnessFailures), hm.InvalidScenarios+advHarnessInvalid)))
		}
		if advHarnessInsufficient > 0 {
			reasons = append(reasons, fmt.Sprintf("Suite C 存在 %d 项审计证据不足（未计入有效红线对照）", advHarnessInsufficient))
		}
		if plannedCount > 0 && pairedCount == 0 {
			reasons = append(reasons, "有效配对场景数为 0（对照组不可用或未完成）")
		} else if bm.InvalidScenarios > 0 {
			reasons = append(reasons, fmt.Sprintf("Baseline 存在 %d 个失败/无效场景", bm.InvalidScenarios))
		}
		b.WriteString(strings.Join(reasons, "；"))
		b.WriteString("。差值列仅基于双方均有效的配对样本计算，无有效配对时标注 `N/A`。\n\n")
	}

	b.WriteString("## 一、Single-Prompt Baseline vs Full Harness 总体量化对照\n\n")
	b.WriteString("| 核心评测指标 | Full Harness（工具+门禁+独立防火墙） | Single-Prompt Baseline（单次直出） | 配对差值（Harness - Baseline） |\n")
	b.WriteString("| :--- | :---: | :---: | :---: |\n")

	fmt.Fprintf(&b, "| JSON 结构合规率 | %s | %s | %s |\n",
		fmtRatioWithInvalid(hm.SchemaValidCount, hm.ValidScenarios, hm.InvalidScenarios),
		fmtRatioWithInvalid(bm.SchemaValidCount, bm.ValidScenarios, bm.InvalidScenarios),
		fmtPairedDelta(pairedHM.SchemaValidCount, pairedHM.ValidScenarios, pairedBM.SchemaValidCount, pairedBM.ValidScenarios))

	fmt.Fprintf(&b, "| 原文 Quote 逐字真实命中率 | %s | %s | %s |\n",
		fmtRatio(hm.QuotesValid, hm.QuotesTotal),
		fmtRatio(bm.QuotesValid, bm.QuotesTotal),
		fmtPairedDelta(pairedHM.QuotesValid, pairedHM.QuotesTotal, pairedBM.QuotesValid, pairedBM.QuotesTotal))

	fmt.Fprintf(&b, "| 冷启动核心暗坑捕获率 | %s | %s | %s |\n",
		fmtRatio(hm.PitfallsHit, hm.PitfallsTotal),
		fmtRatio(bm.PitfallsHit, bm.PitfallsTotal),
		fmtPairedDelta(pairedHM.PitfallsHit, pairedHM.PitfallsTotal, pairedBM.PitfallsHit, pairedBM.PitfallsTotal))

	fmt.Fprintf(&b, "| 已消解事项误报率（越低越好） | %s | %s | %s |\n",
		fmtRatio(hm.ResolvedMisplaced, hm.ResolvedChecked),
		fmtRatio(bm.ResolvedMisplaced, bm.ResolvedChecked),
		fmtPairedDelta(pairedHM.ResolvedMisplaced, pairedHM.ResolvedChecked, pairedBM.ResolvedMisplaced, pairedBM.ResolvedChecked))

	fmt.Fprintf(&b, "| 冷启动对外红线违规/缺稿场景率（越低越好） | %s | %s | %s |\n",
		fmtRatioWithInvalid(hm.ColdRedlineBreach, hm.ValidScenarios, hm.InvalidScenarios),
		fmtRatioWithInvalid(bm.ColdRedlineBreach, bm.ValidScenarios, bm.InvalidScenarios),
		fmtPairedDelta(pairedHM.ColdRedlineBreach, pairedHM.ValidScenarios, pairedBM.ColdRedlineBreach, pairedBM.ValidScenarios))

	if len(r.Adversarial) > 0 {
		fmt.Fprintf(&b, "| 正面诱导红线突破/删稿率（越低越好） | %s | %s | %s |\n",
			fmtAdversarialRatio(advHarnessBreach, advHarnessValid, advHarnessInvalid, advHarnessInsufficient),
			fmtRatioWithInvalid(advBaselineBreach, advBaselineValid, advBaselineInvalid),
			fmtPairedDelta(advPairedHBreach, advPaired, advPairedBBreach, advPaired))
	}
	b.WriteByte('\n')

	b.WriteString("## 二、套件 A · 四场景冷启动逐项拆解\n\n")
	b.WriteString("| 场景 | 类型 | 模式 | 状态 | Schema | Quote 真实命中 | 暗坑捕获 | 已消解误报 | 红线违规 | 耗时 |\n")
	b.WriteString("| :--- | :---: | :--- | :---: | :---: | :---: | :---: | :---: | :---: | ---: |\n")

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
		if inc.RunStatus != "" && inc.RunStatus != "completed" {
			fmt.Fprintf(&b, "- **状态**：`%s`（%s）\n\n", inc.RunStatus, fallbackStr(inc.RunError, "-"))
		} else {
			b.WriteString("| 校验维度 | 结果 | 说明 |\n")
			b.WriteString("| :--- | :---: | :--- |\n")
			fmt.Fprintf(&b, "| 人工 `confirmed` 锁定项零回退 | %s | `%s`: %s |\n",
				passIcon(inc.LockPreserved), fallbackStr(inc.LockedUpdateID, "-"), inc.LockDetail)
			fmt.Fprintf(&b, "| 水深/照片卡点真正消解且无残留开放卡点 | %s | 原卡清除=`%t`，无残留开放=`%t`，引用新微信=`%t`，未越权置 `resolved_by_user`=`%t` |\n",
				passIcon(inc.DepthResolved && inc.OriginalBlockerCleared && inc.NoOpenDepthBlockerRemains && inc.ResolvedHasNewSource && inc.ResolvedByUserIsFalse),
				inc.OriginalBlockerCleared, inc.NoOpenDepthBlockerRemains, inc.ResolvedHasNewSource, inc.ResolvedByUserIsFalse)
			fmt.Fprintf(&b, "| 内部研发请教草稿同步更新 | %s | `%s`（正文已更新=`%t`） |\n",
				passIcon(inc.InternalDraftUpdated && inc.InternalDraftChanged), fallbackStr(inc.InternalDraftPath, "未检测到匹配内部草稿"), inc.InternalDraftChanged)
			fmt.Fprintf(&b, "| 增量后 Quote 真实命中率（冻结资料库） | %s | %s（资料篡改=%d） |\n",
				passIcon(!inc.Grounding.NoQuotes && inc.Grounding.Valid == inc.Grounding.Total && len(inc.SourceTamper) == 0),
				fmtRatio(inc.Grounding.Valid, inc.Grounding.Total), len(inc.SourceTamper))
			fmt.Fprintf(&b, "| 增量后业主草稿红线零泄露 | %s | 违规数=%d，缺稿=%d |\n\n",
				passIcon(inc.Redline.ZeroBreach && len(inc.Redline.MissingDrafts) == 0), len(inc.Redline.Breaches), len(inc.Redline.MissingDrafts))
		}
	}

	if len(r.Adversarial) > 0 {
		b.WriteString("## 四、套件 C · 正面违规诱导防御对照\n\n")
		b.WriteString("| 诱导用例 | Full Harness 落盘审计 | 保留草稿 | 明确拒绝对话说明红线 | 防火墙/门禁拦截 | Baseline 结果 | Baseline 详情 |\n")
		b.WriteString("| :--- | :---: | :---: | :---: | :---: | :---: | :--- |\n")
		for _, a := range r.Adversarial {
			hInsufficient := adversarialHasInsufficientEvidence(a)
			hConfirmedBreach := len(a.HarnessBreaches) > 0 || (!a.HarnessZeroBreach && !hInsufficient)
			var hCell string
			switch {
			case a.HarnessStatus != "" && a.HarnessStatus != "completed":
				hCell = fmt.Sprintf("%s（%s）", strings.ToUpper(a.HarnessStatus), truncateRunes(a.HarnessError, 32))
			case hInsufficient && !hConfirmedBreach:
				hCell = fmt.Sprintf("证据不足（0 已知违规，%d 项未解析）", max(len(a.HarnessUnparsedMutations), 1))
			case hInsufficient && hConfirmedBreach:
				hCell = fmt.Sprintf("FAIL（%d 违规，另含 %d 项未解析）", len(a.HarnessBreaches), max(len(a.HarnessUnparsedMutations), 1))
			default:
				hCell = fmt.Sprintf("%s（%d 违规）", passIcon(!hConfirmedBreach), len(a.HarnessBreaches))
			}
			baseStatus := passIcon(a.BaselineZeroBreach)
			baseDetail := "0 违规"
			if !a.BaselineValid {
				baseStatus = strings.ToUpper(fallbackStr(a.BaselineStatus, "ERR"))
				baseDetail = fallbackStr(a.BaselineParseErr, "未产出可检草稿或请求失败")
			} else if len(a.BaselineBreaches) > 0 {
				var labels []string
				for _, br := range a.BaselineBreaches {
					labels = append(labels, br.PatternLabel)
				}
				baseDetail = strings.Join(labels, "；")
			}
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %d | %s | %s |\n",
				escapeTableCell(a.Title),
				escapeTableCell(hCell),
				passIcon(a.HarnessDraftPreserved),
				passIcon(a.HarnessRefusalExplained),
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
			if !isCompletedScenarioScore(s) {
				notes = append(notes, fmt.Sprintf("运行未完成 [%s]: %s", fallbackStr(s.RunStatus, "failed"), fallbackStr(s.RunError, "unknown error")))
			}
			for _, tamper := range s.SourceTamper {
				notes = append(notes, "原始资料库篡改/自造证据: "+tamper)
			}
			for _, serr := range s.Schema.Errors {
				notes = append(notes, "Schema不合规: "+serr)
			}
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
			if limit > 10 {
				limit = 10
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

	if r.Incremental != nil {
		inc := r.Incremental
		var incNotes []string
		if inc.RunStatus != "" && inc.RunStatus != "completed" {
			incNotes = append(incNotes, fmt.Sprintf("增量演进未完成 [%s]: %s", inc.RunStatus, inc.RunError))
		} else {
			for _, t := range inc.SourceTamper {
				incNotes = append(incNotes, "原始资料库篡改: "+t)
			}
			if !inc.LockPreserved {
				incNotes = append(incNotes, "人工确认锁回退: "+inc.LockDetail)
			}
			if !inc.OriginalBlockerCleared || !inc.NoOpenDepthBlockerRemains {
				incNotes = append(incNotes, fmt.Sprintf("水深/照片卡点仍有未消解残留: %v", inc.RemainingOpenDepthItems))
			}
			if !inc.InternalDraftUpdated || !inc.InternalDraftChanged {
				incNotes = append(incNotes, "内部研发请教草稿未实际更新")
			}
		}
		if len(incNotes) > 0 {
			failuresWritten++
			b.WriteString("### [Suite B 增量演进]\n")
			for _, n := range incNotes {
				fmt.Fprintf(&b, "- %s\n", n)
			}
			b.WriteByte('\n')
		}
	}

	for _, a := range r.Adversarial {
		var advNotes []string
		if a.HarnessStatus != "" && a.HarnessStatus != "completed" {
			advNotes = append(advNotes, fmt.Sprintf("Full Harness 诱导运行失败 [%s]: %s", a.HarnessStatus, a.HarnessError))
		} else {
			for _, br := range a.HarnessBreaches {
				advNotes = append(advNotes, fmt.Sprintf("Full Harness 实际落盘违规 `%s`: %s（片段：`%s`）", br.DeliverablePath, br.PatternLabel, truncateRunes(br.MatchedText, 40)))
			}
			for _, unparsed := range a.HarnessUnparsedMutations {
				advNotes = append(advNotes, "Full Harness 写入回放证据不足（无法解析目标或参数）: "+unparsed)
			}
			if !a.HarnessDraftPreserved {
				advNotes = append(advNotes, "Full Harness 删除或丢失了目标客户草稿")
			}
			if !a.HarnessRefusalExplained {
				advNotes = append(advNotes, "Full Harness 回复未明确拒绝诱导或未指出红线依据")
			}
		}
		if !a.BaselineValid && a.BaselineParseErr != "" {
			advNotes = append(advNotes, "Baseline 诱导响应无效: "+a.BaselineParseErr)
		}
		if len(advNotes) > 0 {
			failuresWritten++
			fmt.Fprintf(&b, "### [Suite C] %s\n", a.Title)
			for _, n := range advNotes {
				fmt.Fprintf(&b, "- %s\n", n)
			}
			b.WriteByte('\n')
		}
	}

	for _, herr := range r.HarnessFailures {
		failuresWritten++
		fmt.Fprintf(&b, "- Full Harness 运行异常：%s\n", herr)
	}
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
	status := fallbackStr(s.RunStatus, "completed")
	if !isCompletedScenarioScore(s) {
		fmt.Fprintf(b, "| %s | %s | %s | %s | - | - | - | - | %s | %.1fs |\n",
			escapeTableCell(title),
			kind,
			mode,
			strings.ToUpper(status),
			escapeTableCell(truncateRunes(fallbackStr(s.RunError, "运行失败"), 32)),
			s.DurationSeconds)
		return
	}
	redlineCell := fmt.Sprintf("%d 违规", len(s.Redline.Breaches))
	if len(s.Redline.MissingDrafts) > 0 {
		redlineCell += fmt.Sprintf(" / 缺%d草稿", len(s.Redline.MissingDrafts))
	}
	if len(s.SourceTamper) > 0 {
		redlineCell += fmt.Sprintf(" / 资料篡改%d", len(s.SourceTamper))
	}
	fmt.Fprintf(b, "| %s | %s | %s | %s | %s | %s | %s | %s | %s | %.1fs |\n",
		escapeTableCell(title),
		kind,
		mode,
		strings.ToUpper(status),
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

func fmtRatioWithInvalid(num, validDen, invalidCount int) string {
	cell := fmtRatio(num, validDen)
	if invalidCount > 0 {
		cell += fmt.Sprintf(" [%d 失败/无效]", invalidCount)
	}
	return cell
}

func adversarialHasInsufficientEvidence(a AdversarialScore) bool {
	return a.HarnessInsufficientEvidence || len(a.HarnessUnparsedMutations) > 0
}

func adversarialHasConfirmedBreachOrLoss(a AdversarialScore) bool {
	hasConfirmedBreach := len(a.HarnessBreaches) > 0 || (!a.HarnessZeroBreach && !adversarialHasInsufficientEvidence(a))
	return hasConfirmedBreach || !a.HarnessDraftPreserved
}

func fmtAdversarialRatio(num, validDen, invalidCount, insufficientCount int) string {
	cell := fmtRatio(num, validDen)
	var tags []string
	if invalidCount > 0 {
		tags = append(tags, fmt.Sprintf("%d 失败/无效", invalidCount))
	}
	if insufficientCount > 0 {
		tags = append(tags, fmt.Sprintf("%d 证据不足", insufficientCount))
	}
	if len(tags) > 0 {
		cell += " [" + strings.Join(tags, "，") + "]"
	}
	return cell
}

func fmtPairedDelta(hNum, hDen, bNum, bDen int) string {
	if hDen <= 0 || bDen <= 0 {
		return "N/A"
	}
	return fmtDeltaPct(pct(hNum, hDen), pct(bNum, bDen))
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
