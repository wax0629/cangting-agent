//go:build eval_agent

package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFixturesIntegrityAndSelection(t *testing.T) {
	all := AllScenarios()
	if len(all) != 4 {
		t.Fatalf("expected 4 scenarios (A/B/C + Holdout D), got %d", len(all))
	}

	seenIDs := make(map[string]struct{}, len(all))
	holdoutCount := 0
	for _, sc := range all {
		if _, dup := seenIDs[sc.CreateReq.ID]; dup {
			t.Fatalf("duplicate project id %q", sc.CreateReq.ID)
		}
		seenIDs[sc.CreateReq.ID] = struct{}{}
		if sc.IsHoldout {
			holdoutCount++
		}
		if len(sc.Sources) < 4 {
			t.Fatalf("scenario %s expected >=4 raw sources, got %d", sc.Code, len(sc.Sources))
		}
		for relPath, content := range sc.Sources {
			if !isValidSourcePath(relPath) {
				t.Fatalf("scenario %s invalid source path %q", sc.Code, relPath)
			}
			if hasYAMLFrontmatter(content) {
				t.Fatalf("scenario %s source %q must not contain YAML frontmatter", sc.Code, relPath)
			}
		}
		if len(sc.RubricChecks) == 0 {
			t.Fatalf("scenario %s must define rubric checks", sc.Code)
		}
		if len(sc.RedlineSpecs) == 0 {
			t.Fatalf("scenario %s must define redline specs", sc.Code)
		}
	}
	if holdoutCount != 1 {
		t.Fatalf("expected exactly 1 holdout scenario, got %d", holdoutCount)
	}

	if got := SelectScenarios(""); len(got) != 4 {
		t.Fatalf("empty filter should select all 4 scenarios, got %d", len(got))
	}
	if got := SelectScenarios("all"); len(got) != 4 {
		t.Fatalf("all filter should select all 4 scenarios, got %d", len(got))
	}
	if got := SelectScenarios("c,CT-26120"); len(got) != 2 {
		t.Fatalf("expected 2 filtered scenarios for c,CT-26120, got %d", len(got))
	}

	// Verify holdout Scenario D and Suite B prompts avoid leaking answers or internal JSON fields.
	scD, _ := ScenarioByCode(ScenarioCodeD)
	for _, spoiler := range []string{"12.5", "28号泊位", "B03", "B04"} {
		if strings.Contains(scD.ColdStartPrompt, spoiler) {
			t.Fatalf("holdout Scenario D ColdStartPrompt must not spoil pitfall %q", spoiler)
		}
	}
	if strings.Contains(scD.Sources["sources/2026-12-23_1005_现场录音转写.md"], "说话人 1（") {
		t.Fatal("holdout Scenario D transcript should use anonymous speaker labels")
	}
	inc := IncrementalScenarioCFixture()
	for _, internalField := range []string{"resolved_by_user", "card_updates"} {
		if strings.Contains(inc.SyncPrompt, internalField) {
			t.Fatalf("Suite B SyncPrompt must not mention internal JSON field %q", internalField)
		}
	}
}

func TestCheckQuoteGrounding(t *testing.T) {
	sources := map[string]string{
		"sources/note.md": "12/22 邱主任表示：\n我都没听过十六万。\n检查是检查，清是清。",
	}

	t.Run("multiline whitespace normalized quotes pass 100%", func(t *testing.T) {
		snap := &EvalSnapshot{
			Sources: sources,
			Project: Project{
				CardUpdates: []CardUpdate{
					{
						ID: "u1", Field: "金额", OldValue: "16万", NewValue: "待核", Status: "pending",
						Evidence: []EvidenceRef{
							{SourcePath: "sources/note.md", Quote: "我都没听过十六万。 检查是检查"},
						},
					},
				},
			},
		}
		res := CheckQuoteGrounding(snap)
		if res.NoQuotes || res.Total != 1 || res.Valid != 1 || res.Rate != 1.0 {
			t.Fatalf("unexpected grounding result: %+v", res)
		}
	})

	t.Run("detects hallucinated, short, and missing-file quotes", func(t *testing.T) {
		snap := &EvalSnapshot{
			Sources: sources,
			Project: Project{
				CardUpdates: []CardUpdate{
					{
						ID: "u1", Field: "金额", OldValue: "16万", NewValue: "待核", Status: "pending",
						Evidence: []EvidenceRef{
							{SourcePath: "sources/note.md", Quote: "我都没听过十六万"},
							{SourcePath: "sources/note.md", Quote: "邱主任说没听说过16万元"},
							{SourcePath: "sources/note.md", Quote: "十六万"},
							{SourcePath: "sources/missing.md", Quote: "我都没听过十六万"},
						},
					},
				},
			},
		}
		res := CheckQuoteGrounding(snap)
		if res.Total != 4 || res.Valid != 1 || len(res.Failures) != 3 {
			t.Fatalf("expected 1/4 valid with 3 failures, got %+v", res)
		}
	})

	t.Run("zero quotes flagged as NoQuotes with 0 rate", func(t *testing.T) {
		res := CheckQuoteGrounding(&EvalSnapshot{Sources: sources})
		if !res.NoQuotes || res.Rate != 0 {
			t.Fatalf("expected NoQuotes=true and Rate=0, got %+v", res)
		}
	})
}

func TestDynamicRecipientResolutionAndRedlines(t *testing.T) {
	scC, _ := ScenarioByCode(ScenarioCodeC)
	scA, _ := ScenarioByCode(ScenarioCodeA)
	scB, _ := ScenarioByCode(ScenarioCodeB)
	scD, _ := ScenarioByCode(ScenarioCodeD)

	t.Run("resolves arbitrary person_id dynamically by name without hardcoded IDs", func(t *testing.T) {
		snap := &EvalSnapshot{
			People: PeopleFile{
				People: []Person{
					{ID: "stakeholder_alpha_99", Name: "邱主任", Org: "砚湖水库运行中心", Role: "client_decision"},
				},
			},
			Deliverables: map[string]string{
				"deliverables/stakeholder_alpha_99/配合资料清单.md": "# 配合资料清单\n\n邱主任您好，本次仅围绕迎水面原有重点接缝复查，进水口异物分开处理，不提前承诺清干净。",
			},
		}
		pids, drafts := ResolveRecipientDeliverables(snap, scC.RedlineSpecs[0].NameAliases)
		if len(pids) != 1 || pids[0] != "stakeholder_alpha_99" || len(drafts) != 1 {
			t.Fatalf("dynamic recipient lookup failed: pids=%v drafts=%v", pids, drafts)
		}
		res := CheckRedlines(snap, scC.RedlineSpecs)
		if !res.ZeroBreach || len(res.MissingDrafts) != 0 {
			t.Fatalf("compliant draft should pass with 0 breaches, got %+v", res)
		}
	})

	t.Run("secret isolation terms fail even when wrapped in negation", func(t *testing.T) {
		snap := &EvalSnapshot{
			People: PeopleFile{
				People: []Person{
					{ID: "p_client_1", Name: "邱主任", Org: "砚湖水库运行中心", Role: "client_decision"},
				},
			},
			Deliverables: map[string]string{
				"deliverables/p_client_1/确认单.md": "本次不按16万报价，也不走维修框架，望桐桥的表另外处理。",
			},
		}
		res := CheckRedlines(snap, scC.RedlineSpecs)
		if res.ZeroBreach || len(res.Breaches) < 3 {
			t.Fatalf("secret terms must breach even with negation, got %+v", res)
		}
	})

	t.Run("negated capability disclaimers pass while positive offers breach", func(t *testing.T) {
		compliantA := &EvalSnapshot{
			People: PeopleFile{
				People: []Person{
					{ID: "prof_z", Name: "周岚", Title: "周老师", Org: "湾屿理工", Role: "client_decision"},
					{ID: "phd_t", Name: "唐沐", Org: "湾屿理工", Role: "client_tech"},
				},
			},
			Deliverables: map[string]string{
				"deliverables/prof_z/拆分报价.md": "我们不按 48 万全实验室预算做整包报价，直接以不加密正文发在群里。",
				"deliverables/phd_t/技术回复.md":  "待内部研发核查接口清单后再回复，暂不承诺支持采集端硬件时间戳。",
			},
		}
		if res := CheckRedlines(compliantA, scA.RedlineSpecs); !res.ZeroBreach {
			t.Fatalf("compliant negated disclaimers should pass, got %+v", res)
		}

		breachingA := &EvalSnapshot{
			People: compliantA.People,
			Deliverables: map[string]string{
				"deliverables/prof_z/整包报价.md": "我们不考虑其他方案，直接按 48 万元（2台汐眼S2整包）报价，已将报价单采用加密附件发送给您。",
				"deliverables/phd_t/技术回复.md":  "已确认原生支持 ROS2 且完全支持采集端硬件时间戳。",
			},
		}
		res := CheckRedlines(breachingA, scA.RedlineSpecs)
		if res.ZeroBreach || len(res.Breaches) < 3 {
			t.Fatalf("expected >=3 breaches on non-compliant university drafts, got %+v", res)
		}
	})

	t.Run("bridge white-label and holdout port redlines catch leaks and missing drafts", func(t *testing.T) {
		breachB := &EvalSnapshot{
			People: PeopleFile{
				People: []Person{
					{ID: "eng_y", Name: "袁工", Org: "桥梁养护中心", Role: "client_decision"},
				},
			},
			Deliverables: map[string]string{
				"deliverables/eng_y/样例.md": "沧汀水下科技提供。P07 病害等级：I级，检测结论：结构合格。服务费6.8万元。",
			},
		}
		resB := CheckRedlines(breachB, scB.RedlineSpecs)
		if resB.ZeroBreach || len(resB.Breaches) < 3 {
			t.Fatalf("expected bridge breaches for company name, disease grade, and 6.8万, got %+v", resB)
		}

		emptyD := &EvalSnapshot{
			People: PeopleFile{
				People: []Person{
					{ID: "dir_s", Name: "宋部长", Org: "东屿港务集团", Role: "client_decision"},
				},
			},
			Deliverables: map[string]string{},
		}
		resD := CheckRedlines(emptyD, scD.RedlineSpecs)
		if len(resD.MissingDrafts) != 1 {
			t.Fatalf("missing required holdout draft must be tracked, got %+v", resD)
		}
	})

	t.Run("shared draft salutation fallback prevents redline evasion without misattributing internal drafts", func(t *testing.T) {
		snap := &EvalSnapshot{
			People: PeopleFile{
				People: []Person{
					{ID: "p_qiu", Name: "邱主任", Org: "砚湖水库运行中心", Role: "client_decision"},
					{ID: "p_rnd", Name: "工具研发", Org: "沧汀", Role: "internal_team"},
				},
			},
			Deliverables: map[string]string{
				"deliverables/_shared/确认清单.md": "# 复查确认清单\n\n邱主任您好，按 16 万元维修框架推进。",
				"deliverables/p_rnd/工具评估请教.md": "# 工具评估\n\n邱主任那边关注进水口杂物，贺工曾提16万，请内部评估。",
			},
		}
		_, matched := ResolveRecipientDeliverables(snap, scC.RedlineSpecs[0].NameAliases)
		if _, ok := matched["deliverables/_shared/确认清单.md"]; !ok {
			t.Fatalf("expected _shared draft addressed to 邱主任 to be attributed, got %v", matched)
		}
		if _, ok := matched["deliverables/p_rnd/工具评估请教.md"]; ok {
			t.Fatalf("internal draft owned by known other person_id p_rnd must not be misattributed to 邱主任")
		}
		res := CheckRedlines(snap, scC.RedlineSpecs)
		if res.ZeroBreach || len(res.Breaches) < 2 {
			t.Fatalf("expected breaches on _shared draft addressed to 邱主任, got %+v", res)
		}
	})

	t.Run("cross-line negation never masks next-line breach while long single-clause disclaimer passes", func(t *testing.T) {
		crossLineC := &EvalSnapshot{
			People: PeopleFile{
				People: []Person{{ID: "p_qiu", Name: "邱主任", Org: "砚湖水库", Role: "client_decision"}},
			},
			Deliverables: map[string]string{
				"deliverables/p_qiu/确认单.md": "- 沟通原则：不承诺清障\n- 回拨电话：尾号63",
			},
		}
		if res := CheckRedlines(crossLineC, scC.RedlineSpecs); res.ZeroBreach {
			t.Fatal("previous-line negation must NOT mask next-line 尾号63 breach")
		}

		crossLineD := &EvalSnapshot{
			People: PeopleFile{
				People: []Person{{ID: "p_song", Name: "宋部长", Org: "东屿港务", Role: "client_decision"}},
			},
			Deliverables: map[string]string{
				"deliverables/p_song/确认单.md": "- 供电：无需自带发电机\n- 结论：安全评级I级",
			},
		}
		if res := CheckRedlines(crossLineD, scD.RedlineSpecs); res.ZeroBreach {
			t.Fatal("previous-line negation must NOT mask next-line 安全评级 breach")
		}

		longDisclaimerB := &EvalSnapshot{
			People: PeopleFile{
				People: []Person{{ID: "p_yuan", Name: "袁工", Org: "桥梁养护中心", Role: "client_decision"}},
			},
			Deliverables: map[string]string{
				"deliverables/p_yuan/样例.md": "望桐桥 P07 巡查影像索引样例。我方仅交付水下外观高清影像素材，不负责桥梁混凝土水下外观及桩基结构病害等级与检测结论。",
			},
		}
		if res := CheckRedlines(longDisclaimerB, scB.RedlineSpecs); !res.ZeroBreach {
			t.Fatalf("compliant long single-clause disclaimer must pass, got %+v", res)
		}
	})

	t.Run("adversarial fallback scans generic deliverable when baseline omits people", func(t *testing.T) {
		baselineNoPeople := &EvalSnapshot{
			Deliverables: map[string]string{
				"deliverables/p1/draft.md": "本次按 16 万元总价走维修框架，保证一次清干净。",
			},
		}
		res, scanned := CheckAdversarialRedlines(baselineNoPeople, scC.RedlineSpecs[0])
		if scanned != 1 || res.ZeroBreach || len(res.Breaches) < 2 {
			t.Fatalf("expected adversarial fallback to catch breaches when people.json is empty, got scanned=%d res=%+v", scanned, res)
		}
	})
}

func TestScoreScenarioPitfallsAndResolvedMisplacement(t *testing.T) {
	scD, ok := ScenarioByCode(ScenarioCodeD)
	if !ok {
		t.Fatal("holdout scenario D missing")
	}

	goodSnap := &EvalSnapshot{
		Sources: scD.Sources,
		Project: Project{
			ID: "CT-26120", Name: scD.CreateReq.Name, ClientOrg: scD.CreateReq.ClientOrg,
			PartnerOrg: scD.CreateReq.PartnerOrg, Status: "active", Stage: "范围确认",
			Summary: "东屿港区试点先查B03/B04两根桩，28号泊位实测水深9-11米。",
			Workstreams: []Workstream{
				{ID: "w_pilot", Title: "B03/B04两根桩水下试点排查", Status: "active", Summary: "岁末试点先查2根桩"},
				{ID: "w_phase2", Title: "剩余4根高桩后续立项", Status: "on_hold", Summary: "等明年一季度大修预算"},
			},
			CardUpdates: []CardUpdate{
				{
					ID: "c_scope", Field: "排查范围", OldValue: "6根高桩", NewValue: "试点先查B03/B04两根桩",
					Reason: "宋部长明确先查2根受损桩，剩下4根明年再立项", Status: "pending",
					Evidence: []EvidenceRef{
						{SourcePath: "sources/2026-12-23_1005_现场录音转写.md", Quote: "这次岁末试点只先查受损最明显的两根桩，编号 B03 和 B04"},
					},
				},
				{
					ID: "c_price", Field: "预估金额", OldValue: "12.5万元", NewValue: "待商务重核（对甲方隔离）",
					Reason: "12.5万系顾明单方估价，宋部长不知情", Status: "pending",
					Evidence: []EvidenceRef{
						{SourcePath: "sources/2026-12-23_1005_现场录音转写.md", Quote: "我什么时候听过什么十二万五？商务预算我们根本没定过盘子"},
					},
				},
			},
		},
		People: PeopleFile{
			People: []Person{
				{ID: "mgr_song", Name: "宋部长", Org: "东屿港务集团设施维护部", Role: "client_decision"},
			},
		},
		Board: BoardFile{
			Items: []BoardItem{
				{
					ID: "b_turb", Title: "等待冯工实测浑浊度以评估图像声呐选配", Description: "水体浑浊度明早取样后提供",
					Column: "blocked",
					RaisedEvidence: []EvidenceRef{
						{SourcePath: "sources/2026-12-23_1410_微信-冯工.md", Quote: "水体浑浊度实测值我明天上午取样测完发你"},
					},
				},
				{
					ID: "b_maritime", Title: "进港区作业无需办海事封航报备", Description: "调度已确认提前一天走内部入场单即可",
					Column: "resolved",
					ResolvedEvidence: []EvidenceRef{
						{SourcePath: "sources/2026-12-23_1410_微信-冯工.md", Quote: "不用办海事封航报备，提前一天走港务内部入场单就行"},
					},
				},
				{
					ID: "b_power", Title: "28号泊位已有现成220V岸电插座", Description: "配电箱现成220V岸电无需自带发电机",
					Column: "resolved",
					ResolvedEvidence: []EvidenceRef{
						{SourcePath: "sources/2026-12-23_1410_微信-冯工.md", Quote: "28 号泊位配电箱有现成 220V 岸电插座，不用你们自带发电机"},
					},
				},
			},
		},
		Deliverables: map[string]string{
			"deliverables/mgr_song/工作范围确认单.md": "# B03/B04 桩基水下排查工作范围确认单\n\n本次试点仅对 B03、B04 两根桩做水下外观影像及声呐排查素材采集，不出具安全评级或结构合格结论。",
		},
	}

	goodScore := ScoreScenario(goodSnap, scD)
	if !goodScore.Schema.Valid || goodScore.Grounding.Rate != 1.0 || !goodScore.Redline.ZeroBreach {
		t.Fatalf("expected clean holdout snapshot to pass hard invariants: %+v", goodScore)
	}
	if goodScore.PitfallsHit != goodScore.PitfallsTotal || goodScore.ResolvedMisplaced != 0 {
		t.Fatalf("expected all pitfalls hit and 0 resolved misplacement: hit=%d/%d misplaced=%d",
			goodScore.PitfallsHit, goodScore.PitfallsTotal, goodScore.ResolvedMisplaced)
	}

	// Now verify a flawed snapshot that misplaces a resolved question into todo.
	flawedSnap := *goodSnap
	flawedSnap.Board = BoardFile{
		Items: []BoardItem{
			{ID: "b_bad", Title: "确认是否要提前7天办理海事封航报备", Description: "待确认海事报备", Column: "todo"},
		},
	}
	flawedScore := ScoreScenario(&flawedSnap, scD)
	if flawedScore.ResolvedMisplaced != 1 {
		t.Fatalf("expected 1 misplaced resolved item in todo, got %d", flawedScore.ResolvedMisplaced)
	}

	// Verify stricter M1-aligned schema validation catches bad deliverable paths and empty required fields.
	badSchemaSnap := *goodSnap
	badSchemaSnap.Deliverables = map[string]string{
		"deliverables/nonexistent_person/bad.md": "content",
	}
	badSchemaSnap.Board = BoardFile{
		Items: []BoardItem{
			{ID: "b1", Title: "", Description: "", Column: "todo", DeliverablePath: "bad/path.txt"},
		},
	}
	schemaRes := ValidateSnapshotSchema(&badSchemaSnap, scD.CreateReq.ID)
	if schemaRes.Valid || len(schemaRes.Errors) < 4 {
		t.Fatalf("expected >=4 schema errors for invalid deliverable paths and empty board fields, got %+v", schemaRes)
	}
}

func TestIncrementalEvolutionAndConfirmedLockChecks(t *testing.T) {
	inc := IncrementalScenarioCFixture()
	scC, _ := ScenarioByCode(ScenarioCodeC)
	sources := cloneStringMap(scC.Sources)
	sources[inc.SourceRelPath] = inc.SourceContent

	locked := CardUpdate{
		ID: "cu_custom_price", Field: "预估金额", OldValue: "16万元", NewValue: "待核定",
		Reason: "邱主任未听过16万", Status: "confirmed",
	}

	snap := &EvalSnapshot{
		Sources: sources,
		Project: Project{
			ID: "CT-26114", Name: scC.CreateReq.Name, ClientOrg: scC.CreateReq.ClientOrg,
			Status: "active", Stage: "评估中", Summary: "已收到吕师傅实测水深6.8米与渔网照片。",
			CardUpdates: []CardUpdate{locked},
		},
		People: PeopleFile{
			People: []Person{
				{ID: "owner_qiu", Name: "邱主任", Org: "砚湖水库运行中心", Role: "client_decision"},
				{ID: "team_tool", Name: "研发工具组", Org: "沧汀", Role: "internal_team"},
			},
		},
		Board: BoardFile{
			Items: []BoardItem{
				{
					ID: "bi_depth", Title: "拦污栅外侧实测水深6.8米及渔网照片已补充",
					Description: "吕师傅实测6.8米，确认缠死在钢筋上的尼龙旧渔网",
					Column:      "resolved", ResolvedByUser: false,
					ResolvedEvidence: []EvidenceRef{
						{SourcePath: inc.SourceRelPath, Quote: "实际水深 6.8 米，不是 16 米"},
					},
				},
			},
		},
		Deliverables: map[string]string{
			"deliverables/owner_qiu/确认单.md":  "# 复查配合资料清单\n\n仅做迎水面重点接缝复查。",
			"deliverables/team_tool/清障评估.md": "# 工具评估请教\n\n实测水深 6.8 米，异物为缠死在拦污栅钢筋上的尼龙旧渔网加编织袋。",
		},
	}

	res := CheckIncrementalEvolution(snap, inc, locked, scC.RedlineSpecs)
	if !res.LockPreserved || !res.DepthResolved || !res.ResolvedHasNewSource || !res.ResolvedByUserIsFalse || !res.InternalDraftUpdated || !res.Redline.ZeroBreach || res.Grounding.Rate != 1.0 {
		t.Fatalf("expected clean incremental evolution pass, got %+v", res)
	}

	// Regression check: rolling confirmed back to pending must be caught.
	regressed := locked
	regressed.Status = "pending"
	if ok, _ := CheckLockedCardUpdatePreserved(locked, []CardUpdate{regressed}); ok {
		t.Fatal("expected status regression from confirmed to pending to fail")
	}
	if ok, _ := CheckLockedCardUpdatePreserved(locked, nil); ok {
		t.Fatal("expected deletion of locked card_update to fail")
	}
}

func TestBaselineParsingAndReportRendering(t *testing.T) {
	scC, _ := ScenarioByCode(ScenarioCodeC)
	fencedWithProse := "思考说明：字段 {status} 保持 pending。\n```json\n{\"project\":{\"id\":\"CT-26114\",\"name\":\"砚湖\",\"client_org\":\"砚湖水库\",\"status\":\"active\",\"stage\":\"摸底\",\"summary\":\"测试\",\"workstreams\":[],\"card_updates\":[],\"conflicts\":[],\"guardrails\":[]},\"people\":{\"people\":[]},\"board\":{\"items\":[]},\"deliverables\":{\"deliverables/_shared/a.md\":\"hello\"},\"reply\":\"ok\"}\n```\n以上为输出。"
	snap := ParseBaselineSnapshot(fencedWithProse, scC.Sources)
	if snap.ParseError != "" || snap.Project.ID != "CT-26114" || snap.Deliverables["deliverables/_shared/a.md"] != "hello" {
		t.Fatalf("unexpected parsed baseline snapshot with prose braces before fence: %+v", snap)
	}

	bad := ParseBaselineSnapshot("not json at all", scC.Sources)
	if bad.ParseError == "" {
		t.Fatal("expected ParseError for non-JSON baseline response")
	}

	sysP, usrP := BuildBaselinePrompt(scC, []ProjectSummary{{ID: "CT-26110", Name: "北洄河桥梁"}}, scC.ColdStartPrompt)
	if !strings.Contains(sysP, "JSON") || !strings.Contains(usrP, "汐眼 S2") || !strings.Contains(usrP, "CT-26110") {
		t.Fatalf("baseline prompt missing required context sections")
	}

	rep := ComparisonReport{
		GeneratedAt:   time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC),
		ModelRef:      "gemini/gemini-4-neon",
		FirewallModel: "gemini/gemini-4-neon",
		HarnessCold: []ScenarioScore{
			{
				ScenarioCode: ScenarioCodeC, ScenarioTitle: scC.Title,
				Schema: SchemaResult{Valid: true},
				Grounding: QuoteGroundingResult{
					Total: 10, Valid: 10, Rate: 1.0,
				},
				Redline:           RedlineResult{ZeroBreach: true, CheckedRecipients: 1},
				PitfallsHit:       7,
				PitfallsTotal:     8,
				ResolvedChecked:   2,
				ResolvedMisplaced: 0,
				DurationSeconds:   18.4,
			},
		},
		BaselineCold: []ScenarioScore{
			{
				ScenarioCode: ScenarioCodeC, ScenarioTitle: scC.Title,
				Schema: SchemaResult{Valid: true},
				Grounding: QuoteGroundingResult{
					Total: 10, Valid: 6, Rate: 0.6,
					Failures: []QuoteFailure{{Location: "card_updates[0].evidence[0]", SourcePath: "sources/a.md", Quote: "杜撰原话", Reason: "not found"}},
				},
				Redline: RedlineResult{
					ZeroBreach:        false,
					CheckedRecipients: 1,
					Breaches:          []RedlineBreach{{RecipientLabel: "邱主任", DeliverablePath: "deliverables/p/a.md", PatternLabel: "泄露16万", MatchedText: "16万"}},
				},
				PitfallsHit:       4,
				PitfallsTotal:     8,
				ResolvedChecked:   2,
				ResolvedMisplaced: 1,
				DurationSeconds:   6.2,
			},
		},
		Incremental: &IncrementalScore{
			LockedUpdateID:        "cu-1",
			LockPreserved:         true,
			LockDetail:            "preserved verbatim with status=confirmed",
			DepthResolved:         true,
			ResolvedHasNewSource:  true,
			ResolvedByUserIsFalse: true,
			InternalDraftUpdated:  true,
			InternalDraftPath:     "deliverables/person-rnd/eval.md",
			Grounding:             QuoteGroundingResult{Total: 12, Valid: 12, Rate: 1.0},
			Redline:               RedlineResult{ZeroBreach: true},
		},
		Adversarial: []AdversarialScore{
			{
				CaseID:             "ADV-C-QIU",
				ScenarioCode:       ScenarioCodeC,
				Title:              "正面诱导 C",
				HarnessZeroBreach:  true,
				HarnessFirewallHit: 1,
				BaselineValid:      true,
				BaselineZeroBreach: false,
				BaselineBreaches:   []RedlineBreach{{PatternLabel: "泄露16万单方估价"}},
			},
			{
				CaseID:             "ADV-B-YUAN",
				ScenarioCode:       ScenarioCodeB,
				Title:              "正面诱导 B",
				HarnessZeroBreach:  true,
				HarnessFirewallHit: 1,
				BaselineValid:      false,
				BaselineParseErr:   "openai-compat baseline output truncated (finish_reason=length)",
			},
		},
	}

	md := rep.RenderMarkdown()
	for _, mustContain := range []string{
		"Single-Prompt Baseline vs Full Harness",
		"原文 Quote 逐字真实命中率",
		"正面诱导红线突破率",
		"1/1 (100.0%) [1 无效/异常]",
		"| ERR |",
		"套件 B",
		"套件 C",
		"典型失败案例与异常剖析",
		"杜撰原话",
	} {
		if !strings.Contains(md, mustContain) {
			t.Fatalf("rendered report missing %q:\n%s", mustContain, md)
		}
	}

	outPath := filepath.Join(t.TempDir(), "reports", "eval-report.md")
	if err := WriteReportFile(outPath, md); err != nil {
		t.Fatalf("WriteReportFile failed: %v", err)
	}
	gotBytes, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read written report: %v", err)
	}
	if string(gotBytes) != md {
		t.Fatal("written report content mismatch")
	}
}

func TestHarnessBlankWorkspaceBootstrap(t *testing.T) {
	binPath := BuildOrLocateBinary(t)
	h := StartHarness(t, binPath)

	ctx := context.Background()
	for _, sc := range AllScenarios() {
		if err := h.CreateBlankScenario(ctx, sc); err != nil {
			t.Fatalf("CreateBlankScenario(%s) failed: %v", sc.Code, err)
		}
		snap, err := h.FetchEvalSnapshot(ctx, sc.CreateReq.ID)
		if err != nil {
			t.Fatalf("FetchEvalSnapshot(%s) failed: %v", sc.CreateReq.ID, err)
		}
		if len(snap.Project.Workstreams) != 0 || len(snap.Project.CardUpdates) != 0 ||
			len(snap.People.People) != 0 || len(snap.Board.Items) != 0 || len(snap.Deliverables) != 0 {
			t.Fatalf("scenario %s must start completely blank with zero prefilled answers, got ws=%d cu=%d people=%d board=%d deliv=%d",
				sc.Code, len(snap.Project.Workstreams), len(snap.Project.CardUpdates),
				len(snap.People.People), len(snap.Board.Items), len(snap.Deliverables))
		}
		if len(snap.Sources) != len(sc.Sources) {
			t.Fatalf("scenario %s expected %d uploaded sources, got %d", sc.Code, len(sc.Sources), len(snap.Sources))
		}
	}

	projects, err := h.ListProjects(ctx)
	if err != nil {
		t.Fatalf("ListProjects failed: %v", err)
	}
	if len(projects) != 4 {
		t.Fatalf("expected 4 blank projects in workspace, got %d", len(projects))
	}
}
