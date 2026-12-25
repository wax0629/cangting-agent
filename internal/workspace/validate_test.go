package workspace

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestNormalizeQuoteText(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "empty",
			input: "",
			want:  "",
		},
		{
			name:  "whitespace only",
			input: " \t\r\n\u3000\u00a0 ",
			want:  "",
		},
		{
			name:  "chinese multiline with fullwidth and tabs",
			input: "邱主任：\n\t不要提 16万，\r\n\u3000也不用发公司介绍。",
			want:  "邱主任：不要提16万，也不用发公司介绍。",
		},
		{
			name:  "preserves punctuation and ascii case",
			input: "ROS2 / Python\u00a0SDK (v2.1)",
			want:  "ROS2/PythonSDK(v2.1)",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := NormalizeQuoteText(tc.input); got != tc.want {
				t.Fatalf("NormalizeQuoteText(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestMatchEvidenceQuote(t *testing.T) {
	transcript := "说话人1：这次常规复查只看东岸坝前拦污栅，\r\n\t不要跟邱主任提　16 万或者维修框架。\n说话人2：明白，也不发泛泛的公司介绍。"

	tests := []struct {
		name    string
		source  string
		quote   string
		wantErr error
	}{
		{
			name:   "exact single-line match",
			source: transcript,
			quote:  "东岸坝前拦污栅",
		},
		{
			name:   "cross-line match ignoring hard wrap tabs and fullwidth space",
			source: transcript,
			quote:  "只看东岸坝前拦污栅， 不要跟邱主任提16万\n或者维修框架。",
		},
		{
			name:   "minimum 4 chinese runes passes",
			source: transcript,
			quote:  "  拦 污\n栅， ",
		},
		{
			name:   "minimum 4 ascii runes passes",
			source: "设备型号：S200-Pro 标准包",
			quote:  "S200",
		},
		{
			name:    "empty quote rejected",
			source:  transcript,
			quote:   "",
			wantErr: ErrQuoteTooShort,
		},
		{
			name:    "whitespace only quote rejected",
			source:  transcript,
			quote:   " \t\n\u3000 ",
			wantErr: ErrQuoteTooShort,
		},
		{
			name:    "3 runes with spaces rejected as too short",
			source:  transcript,
			quote:   " 拦 污 栅 ",
			wantErr: ErrQuoteTooShort,
		},
		{
			name:    "paraphrased summary rejected",
			source:  transcript,
			quote:   "禁止向邱主任透露十六万元报价",
			wantErr: ErrQuoteNotFound,
		},
		{
			name:    "single altered character rejected",
			source:  transcript,
			quote:   "不要跟邱主任提18万或者维修框架",
			wantErr: ErrQuoteNotFound,
		},
		{
			name:    "empty source rejected",
			source:  "",
			quote:   "不要跟邱主任提16万",
			wantErr: ErrQuoteNotFound,
		},
		{
			name:    "invalid utf-8 source rejected instead of matching replacement char",
			source:  "甲乙丙\xff",
			quote:   "甲乙丙\ufffd",
			wantErr: ErrInvalidUTF8,
		},
		{
			name:    "invalid utf-8 quote rejected",
			source:  "甲乙丙丁戊",
			quote:   "甲乙丙\xff",
			wantErr: ErrInvalidUTF8,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := MatchEvidenceQuote(tc.source, tc.quote)
			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("MatchEvidenceQuote() unexpected error: %v", err)
				}
				return
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("MatchEvidenceQuote() error = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestValidateEvidenceRefs(t *testing.T) {
	sources := map[string]string{
		"sources/2026-12-22_现场录音.md": "原话记录：\n水深大约十八米，\t需要提前确认点位基准。",
		"sources/2026-12-23_微信.md":   "望桐桥7号墩那份PDF表格排版有问题，明天重导一版。",
	}

	tests := []struct {
		name    string
		refs    []EvidenceRef
		sources map[string]string
		wantErr error
	}{
		{
			name:    "empty refs passes",
			refs:    nil,
			sources: nil,
		},
		{
			name: "multiple valid refs pass",
			refs: []EvidenceRef{
				{SourcePath: "sources/2026-12-22_现场录音.md", Quote: "水深大约十八米，需要提前确认点位基准"},
				{SourcePath: "sources/2026-12-23_微信.md", Quote: "望桐桥7号墩那份PDF表格排版有问题"},
			},
			sources: sources,
		},
		{
			name: "missing sources prefix rejected",
			refs: []EvidenceRef{
				{SourcePath: "2026-12-22_现场录音.md", Quote: "水深大约十八米"},
			},
			sources: sources,
			wantErr: ErrInvalidSourcePath,
		},
		{
			name: "parent traversal rejected",
			refs: []EvidenceRef{
				{SourcePath: "sources/../project.json", Quote: "水深大约十八米"},
			},
			sources: sources,
			wantErr: ErrInvalidSourcePath,
		},
		{
			name: "nested source subdir rejected",
			refs: []EvidenceRef{
				{SourcePath: "sources/nested/note.md", Quote: "水深大约十八米"},
			},
			sources: map[string]string{"sources/nested/note.md": "水深大约十八米"},
			wantErr: ErrInvalidSourcePath,
		},
		{
			name: "non-markdown source path rejected",
			refs: []EvidenceRef{
				{SourcePath: "sources/note.txt", Quote: "水深大约十八米"},
			},
			sources: map[string]string{"sources/note.txt": "水深大约十八米"},
			wantErr: ErrInvalidSourcePath,
		},
		{
			name: "backslash path rejected",
			refs: []EvidenceRef{
				{SourcePath: `sources\note.md`, Quote: "水深大约十八米"},
			},
			sources: sources,
			wantErr: ErrInvalidSourcePath,
		},
		{
			name: "empty filename stem rejected",
			refs: []EvidenceRef{
				{SourcePath: "sources/.md", Quote: "水深大约十八米"},
			},
			sources: map[string]string{"sources/.md": "水深大约十八米"},
			wantErr: ErrInvalidSourcePath,
		},
		{
			name: "nonexistent source file rejected",
			refs: []EvidenceRef{
				{SourcePath: "sources/2026-12-25_不存在.md", Quote: "水深大约十八米"},
			},
			sources: sources,
			wantErr: ErrSourceNotFound,
		},
		{
			name: "nil sources map rejects non-empty refs",
			refs: []EvidenceRef{
				{SourcePath: "sources/2026-12-22_现场录音.md", Quote: "水深大约十八米"},
			},
			sources: nil,
			wantErr: ErrSourceNotFound,
		},
		{
			name: "quote too short rejected",
			refs: []EvidenceRef{
				{SourcePath: "sources/2026-12-22_现场录音.md", Quote: "水深大"},
			},
			sources: sources,
			wantErr: ErrQuoteTooShort,
		},
		{
			name: "quote not found rejected",
			refs: []EvidenceRef{
				{SourcePath: "sources/2026-12-22_现场录音.md", Quote: "水深大约二十米"},
			},
			sources: sources,
			wantErr: ErrQuoteNotFound,
		},
		{
			name: "nul byte in source path rejected",
			refs: []EvidenceRef{
				{SourcePath: "sources/记录\x00稿.md", Quote: "水深大约十八米"},
			},
			sources: map[string]string{"sources/记录\x00稿.md": "水深大约十八米"},
			wantErr: ErrInvalidSourcePath,
		},
		{
			name: "invalid utf-8 source content rejected",
			refs: []EvidenceRef{
				{SourcePath: "sources/2026-12-22_损坏.md", Quote: "甲乙丙\ufffd"},
			},
			sources: map[string]string{"sources/2026-12-22_损坏.md": "甲乙丙\xff"},
			wantErr: ErrInvalidUTF8,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateEvidenceRefs(tc.refs, tc.sources)
			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("ValidateEvidenceRefs() unexpected error: %v", err)
				}
				return
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("ValidateEvidenceRefs() error = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestValidateDeliverableRelPath(t *testing.T) {
	people := PeopleFile{
		People: []Person{
			{ID: "person-qiu", Name: "邱主任", Org: "砚湖水库管理处", Role: PersonRoleClientDecision},
			{ID: "person-lin", Name: "林工", Org: "砚湖代理", Role: PersonRoleChannelPartner},
		},
	}

	tests := []struct {
		name          string
		relPath       string
		wantRecipient string
		wantErrs      []error
	}{
		{
			name:          "valid person deliverable",
			relPath:       "deliverables/person-qiu/复查配合资料清单.md",
			wantRecipient: "person-qiu",
		},
		{
			name:          "valid shared deliverable",
			relPath:       "deliverables/_shared/项目整体方案.md",
			wantRecipient: "",
		},
		{
			name:     "unknown person rejected",
			relPath:  "deliverables/person-unknown/方案.md",
			wantErrs: []error{ErrInvalidDeliverablePath, ErrUnknownPerson},
		},
		{
			name:     "empty path rejected",
			relPath:  "",
			wantErrs: []error{ErrInvalidDeliverablePath},
		},
		{
			name:     "nested directory rejected",
			relPath:  "deliverables/person-qiu/nested/清单.md",
			wantErrs: []error{ErrInvalidDeliverablePath},
		},
		{
			name:     "missing bucket segment rejected",
			relPath:  "deliverables/清单.md",
			wantErrs: []error{ErrInvalidDeliverablePath},
		},
		{
			name:     "empty filename rejected",
			relPath:  "deliverables/person-qiu/",
			wantErrs: []error{ErrInvalidDeliverablePath},
		},
		{
			name:     "empty stem before md rejected",
			relPath:  "deliverables/_shared/.md",
			wantErrs: []error{ErrInvalidDeliverablePath},
		},
		{
			name:     "whitespace stem before md rejected",
			relPath:  "deliverables/_shared/   .md",
			wantErrs: []error{ErrInvalidDeliverablePath},
		},
		{
			name:     "non-md extension rejected",
			relPath:  "deliverables/person-qiu/清单.txt",
			wantErrs: []error{ErrInvalidDeliverablePath},
		},
		{
			name:     "uppercase MD extension rejected",
			relPath:  "deliverables/person-qiu/清单.MD",
			wantErrs: []error{ErrInvalidDeliverablePath},
		},
		{
			name:     "parent traversal rejected",
			relPath:  "deliverables/../sources/note.md",
			wantErrs: []error{ErrInvalidDeliverablePath},
		},
		{
			name:     "inner parent traversal rejected",
			relPath:  "deliverables/person-qiu/../_shared/清单.md",
			wantErrs: []error{ErrInvalidDeliverablePath},
		},
		{
			name:     "absolute path rejected",
			relPath:  "/deliverables/_shared/清单.md",
			wantErrs: []error{ErrInvalidDeliverablePath},
		},
		{
			name:     "backslash path rejected",
			relPath:  `deliverables\person-qiu\清单.md`,
			wantErrs: []error{ErrInvalidDeliverablePath},
		},
		{
			name:     "double slash rejected",
			relPath:  "deliverables//person-qiu/清单.md",
			wantErrs: []error{ErrInvalidDeliverablePath},
		},
		{
			name:     "wrong root prefix rejected",
			relPath:  "sources/person-qiu/清单.md",
			wantErrs: []error{ErrInvalidDeliverablePath},
		},
		{
			name:     "nul byte in filename rejected",
			relPath:  "deliverables/person-qiu/记录\x00稿.md",
			wantErrs: []error{ErrInvalidDeliverablePath},
		},
		{
			name:     "nul byte in bucket rejected",
			relPath:  "deliverables/person\x00qiu/清单.md",
			wantErrs: []error{ErrInvalidDeliverablePath},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ValidateDeliverableRelPath(tc.relPath, people)
			if len(tc.wantErrs) == 0 {
				if err != nil {
					t.Fatalf("ValidateDeliverableRelPath(%q) unexpected error: %v", tc.relPath, err)
				}
				if got != tc.wantRecipient {
					t.Fatalf("ValidateDeliverableRelPath(%q) recipient = %q, want %q", tc.relPath, got, tc.wantRecipient)
				}
				return
			}
			for _, wantErr := range tc.wantErrs {
				if !errors.Is(err, wantErr) {
					t.Fatalf("ValidateDeliverableRelPath(%q) error = %v, want %v", tc.relPath, err, wantErr)
				}
			}
		})
	}
}

func TestValidatePeople(t *testing.T) {
	sources := sampleValidationSources()

	tests := []struct {
		name    string
		pf      PeopleFile
		wantErr bool
		errIs   error
	}{
		{
			name: "empty people file passes",
			pf:   PeopleFile{People: []Person{}},
		},
		{
			name: "valid people with boundaries pass",
			pf:   sampleValidPeople(),
		},
		{
			name: "empty person id rejected",
			pf: PeopleFile{People: []Person{
				{ID: "", Name: "邱主任", Org: "砚湖水库", Role: PersonRoleClientDecision},
			}},
			wantErr: true,
		},
		{
			name: "reserved _shared person id rejected",
			pf: PeopleFile{People: []Person{
				{ID: "_shared", Name: "公共", Org: "砚湖水库", Role: PersonRoleOther},
			}},
			wantErr: true,
		},
		{
			name: "path unsafe person id rejected",
			pf: PeopleFile{People: []Person{
				{ID: "../qiu", Name: "邱主任", Org: "砚湖水库", Role: PersonRoleClientDecision},
			}},
			wantErr: true,
		},
		{
			name: "nul byte person id rejected",
			pf: PeopleFile{People: []Person{
				{ID: "person\x00qiu", Name: "邱主任", Org: "砚湖水库", Role: PersonRoleClientDecision},
			}},
			wantErr: true,
		},
		{
			name: "duplicate person id rejected",
			pf: PeopleFile{People: []Person{
				{ID: "person-qiu", Name: "邱主任", Org: "砚湖水库", Role: PersonRoleClientDecision},
				{ID: "person-qiu", Name: "邱工", Org: "砚湖水库", Role: PersonRoleClientTech},
			}},
			wantErr: true,
		},
		{
			name: "empty name rejected",
			pf: PeopleFile{People: []Person{
				{ID: "person-qiu", Name: "  ", Org: "砚湖水库", Role: PersonRoleClientDecision},
			}},
			wantErr: true,
		},
		{
			name: "empty org rejected",
			pf: PeopleFile{People: []Person{
				{ID: "person-qiu", Name: "邱主任", Org: "", Role: PersonRoleClientDecision},
			}},
			wantErr: true,
		},
		{
			name: "invalid role rejected",
			pf: PeopleFile{People: []Person{
				{ID: "person-qiu", Name: "邱主任", Org: "砚湖水库", Role: PersonRole("vip")},
			}},
			wantErr: true,
		},
		{
			name: "boundary empty id rejected",
			pf: PeopleFile{People: []Person{
				{
					ID: "person-qiu", Name: "邱主任", Org: "砚湖水库", Role: PersonRoleClientDecision,
					Boundaries: []RuleItem{{ID: "", Level: RuleLevelRedline, Content: "禁提 16 万"}},
				},
			}},
			wantErr: true,
		},
		{
			name: "boundary duplicate id rejected",
			pf: PeopleFile{People: []Person{
				{
					ID: "person-qiu", Name: "邱主任", Org: "砚湖水库", Role: PersonRoleClientDecision,
					Boundaries: []RuleItem{
						{ID: "b-1", Level: RuleLevelRedline, Content: "禁提 16 万"},
						{ID: "b-1", Level: RuleLevelGuideline, Content: "不发公司介绍"},
					},
				},
			}},
			wantErr: true,
		},
		{
			name: "boundary empty content rejected",
			pf: PeopleFile{People: []Person{
				{
					ID: "person-qiu", Name: "邱主任", Org: "砚湖水库", Role: PersonRoleClientDecision,
					Boundaries: []RuleItem{{ID: "b-1", Level: RuleLevelRedline, Content: "  "}},
				},
			}},
			wantErr: true,
		},
		{
			name: "boundary invalid level rejected",
			pf: PeopleFile{People: []Person{
				{
					ID: "person-qiu", Name: "邱主任", Org: "砚湖水库", Role: PersonRoleClientDecision,
					Boundaries: []RuleItem{{ID: "b-1", Level: RuleLevel("hard"), Content: "禁提 16 万"}},
				},
			}},
			wantErr: true,
		},
		{
			name: "boundary bad evidence rejected",
			pf: PeopleFile{People: []Person{
				{
					ID: "person-qiu", Name: "邱主任", Org: "砚湖水库", Role: PersonRoleClientDecision,
					Boundaries: []RuleItem{{
						ID:       "b-1",
						Level:    RuleLevelRedline,
						Content:  "禁提 16 万",
						Evidence: []EvidenceRef{{SourcePath: "sources/2026-12-22_现场录音.md", Quote: "不存在的原话内容"}},
					}},
				},
			}},
			wantErr: true,
			errIs:   ErrQuoteNotFound,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidatePeople(tc.pf, sources)
			if !tc.wantErr {
				if err != nil {
					t.Fatalf("ValidatePeople() unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("ValidatePeople() expected error, got nil")
			}
			if tc.errIs != nil && !errors.Is(err, tc.errIs) {
				t.Fatalf("ValidatePeople() error = %v, want %v", err, tc.errIs)
			}
		})
	}
}

func TestValidateProject(t *testing.T) {
	people := sampleValidPeople()
	sources := sampleValidationSources()

	tests := []struct {
		name    string
		mutate  func(*Project)
		wantErr bool
		errIs   error
	}{
		{
			name:   "valid project with boundary rune lengths passes",
			mutate: func(*Project) {},
		},
		{
			name: "empty id rejected",
			mutate: func(p *Project) {
				p.ID = ""
			},
			wantErr: true,
		},
		{
			name: "path traversal id rejected",
			mutate: func(p *Project) {
				p.ID = "../CT-26114"
			},
			wantErr: true,
		},
		{
			name: "empty name rejected",
			mutate: func(p *Project) {
				p.Name = " "
			},
			wantErr: true,
		},
		{
			name: "empty client_org rejected",
			mutate: func(p *Project) {
				p.ClientOrg = ""
			},
			wantErr: true,
		},
		{
			name: "invalid status rejected",
			mutate: func(p *Project) {
				p.Status = ProjectStatus("archived")
			},
			wantErr: true,
		},
		{
			name: "empty stage rejected",
			mutate: func(p *Project) {
				p.Stage = ""
			},
			wantErr: true,
		},
		{
			name: "stage exceeding 15 runes rejected",
			mutate: func(p *Project) {
				p.Stage = strings.Repeat("阶", MaxProjectStageRunes+1)
			},
			wantErr: true,
		},
		{
			name: "empty summary rejected",
			mutate: func(p *Project) {
				p.Summary = "\t"
			},
			wantErr: true,
		},
		{
			name: "summary exceeding 160 runes rejected",
			mutate: func(p *Project) {
				p.Summary = strings.Repeat("局", MaxProjectSummaryRunes+1)
			},
			wantErr: true,
		},
		{
			name: "workstream empty id rejected",
			mutate: func(p *Project) {
				p.Workstreams[0].ID = ""
			},
			wantErr: true,
		},
		{
			name: "workstream duplicate id rejected",
			mutate: func(p *Project) {
				p.Workstreams = append(p.Workstreams, p.Workstreams[0])
			},
			wantErr: true,
		},
		{
			name: "workstream empty title rejected",
			mutate: func(p *Project) {
				p.Workstreams[0].Title = ""
			},
			wantErr: true,
		},
		{
			name: "workstream invalid status rejected",
			mutate: func(p *Project) {
				p.Workstreams[0].Status = WorkstreamStatus("done")
			},
			wantErr: true,
		},
		{
			name: "card_update empty id rejected",
			mutate: func(p *Project) {
				p.CardUpdates[0].ID = ""
			},
			wantErr: true,
		},
		{
			name: "card_update duplicate id rejected",
			mutate: func(p *Project) {
				p.CardUpdates = append(p.CardUpdates, p.CardUpdates[0])
			},
			wantErr: true,
		},
		{
			name: "card_update empty field rejected",
			mutate: func(p *Project) {
				p.CardUpdates[0].Field = ""
			},
			wantErr: true,
		},
		{
			name: "card_update clearing optional field passes across all statuses",
			mutate: func(p *Project) {
				p.CardUpdates = []CardUpdate{
					{
						ID:       "cu-clear-pending",
						Field:    "partner_org",
						OldValue: "代理甲",
						NewValue: "",
						Reason:   "项目改为直销，取消原代理",
						Status:   CardUpdateStatusPending,
						Evidence: []EvidenceRef{{SourcePath: "sources/2026-12-22_现场录音.md", Quote: "只看东岸坝前拦污栅"}},
					},
					{
						ID:       "cu-clear-confirmed",
						Field:    "partner_org",
						OldValue: "代理甲",
						NewValue: "",
						Reason:   "项目改为直销，取消原代理",
						Status:   CardUpdateStatusConfirmed,
						Evidence: []EvidenceRef{{SourcePath: "sources/2026-12-22_现场录音.md", Quote: "只看东岸坝前拦污栅"}},
					},
					{
						ID:       "cu-clear-dismissed",
						Field:    "partner_org",
						OldValue: "代理甲",
						NewValue: "",
						Reason:   "项目改为直销，取消原代理",
						Status:   CardUpdateStatusDismissed,
						Evidence: []EvidenceRef{{SourcePath: "sources/2026-12-22_现场录音.md", Quote: "只看东岸坝前拦污栅"}},
					},
				}
			},
		},
		{
			name: "card_update adding new fact with empty old_value passes",
			mutate: func(p *Project) {
				p.CardUpdates[0].OldValue = ""
				p.CardUpdates[0].NewValue = "仅东岸坝前拦污栅"
			},
		},
		{
			name: "card_update empty old_value and new_value rejected",
			mutate: func(p *Project) {
				p.CardUpdates[0].OldValue = "  "
				p.CardUpdates[0].NewValue = ""
			},
			wantErr: true,
		},
		{
			name: "card_update invalid status rejected",
			mutate: func(p *Project) {
				p.CardUpdates[0].Status = CardUpdateStatus("approved")
			},
			wantErr: true,
		},
		{
			name: "card_update invalid evidence rejected",
			mutate: func(p *Project) {
				p.CardUpdates[0].Evidence = []EvidenceRef{{SourcePath: "sources/missing.md", Quote: "不要跟邱主任提16万"}}
			},
			wantErr: true,
			errIs:   ErrSourceNotFound,
		},
		{
			name: "conflict empty id rejected",
			mutate: func(p *Project) {
				p.Conflicts[0].ID = ""
			},
			wantErr: true,
		},
		{
			name: "conflict duplicate id rejected",
			mutate: func(p *Project) {
				p.Conflicts = append(p.Conflicts, p.Conflicts[0])
			},
			wantErr: true,
		},
		{
			name: "conflict empty topic rejected",
			mutate: func(p *Project) {
				p.Conflicts[0].Topic = ""
			},
			wantErr: true,
		},
		{
			name: "conflict dangling person_id rejected",
			mutate: func(p *Project) {
				p.Conflicts[0].Sides[0].PersonID = "person-missing"
			},
			wantErr: true,
			errIs:   ErrUnknownPerson,
		},
		{
			name: "conflict empty stance rejected",
			mutate: func(p *Project) {
				p.Conflicts[0].Sides[0].Stance = ""
			},
			wantErr: true,
		},
		{
			name: "conflict invalid evidence rejected",
			mutate: func(p *Project) {
				p.Conflicts[0].Sides[0].Evidence = []EvidenceRef{{SourcePath: "sources/2026-12-22_现场录音.md", Quote: "短"}}
			},
			wantErr: true,
			errIs:   ErrQuoteTooShort,
		},
		{
			name: "guardrail empty id rejected",
			mutate: func(p *Project) {
				p.Guardrails[0].ID = ""
			},
			wantErr: true,
		},
		{
			name: "guardrail duplicate id rejected",
			mutate: func(p *Project) {
				p.Guardrails = append(p.Guardrails, p.Guardrails[0])
			},
			wantErr: true,
		},
		{
			name: "guardrail invalid level rejected",
			mutate: func(p *Project) {
				p.Guardrails[0].Level = RuleLevel("warn")
			},
			wantErr: true,
		},
		{
			name: "guardrail invalid evidence rejected",
			mutate: func(p *Project) {
				p.Guardrails[0].Evidence = []EvidenceRef{{SourcePath: "sources/2026-12-22_现场录音.md", Quote: "捏造的一段非原文红线"}}
			},
			wantErr: true,
			errIs:   ErrQuoteNotFound,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := sampleValidProject()
			tc.mutate(&p)
			err := ValidateProject(p, people, sources)
			if !tc.wantErr {
				if err != nil {
					t.Fatalf("ValidateProject() unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("ValidateProject() expected error, got nil")
			}
			if tc.errIs != nil && !errors.Is(err, tc.errIs) {
				t.Fatalf("ValidateProject() error = %v, want %v", err, tc.errIs)
			}
		})
	}
}

func TestValidateBoard(t *testing.T) {
	people := sampleValidPeople()
	sources := sampleValidationSources()

	tests := []struct {
		name             string
		currentProjectID string
		mutate           func(*BoardFile)
		wantErr          bool
		errIs            error
	}{
		{
			name:   "empty board passes",
			mutate: func(bf *BoardFile) { bf.Items = []BoardItem{} },
		},
		{
			name:   "valid board passes via ValidateBoard",
			mutate: func(*BoardFile) {},
		},
		{
			name:             "valid board passes via ValidateBoardForProject",
			currentProjectID: "CT-26114",
			mutate:           func(*BoardFile) {},
		},
		{
			name: "empty item id rejected",
			mutate: func(bf *BoardFile) {
				bf.Items[0].ID = ""
			},
			wantErr: true,
		},
		{
			name: "duplicate item id rejected",
			mutate: func(bf *BoardFile) {
				bf.Items = append(bf.Items, bf.Items[0])
			},
			wantErr: true,
		},
		{
			name: "empty title rejected",
			mutate: func(bf *BoardFile) {
				bf.Items[0].Title = " "
			},
			wantErr: true,
		},
		{
			name: "empty description rejected",
			mutate: func(bf *BoardFile) {
				bf.Items[0].Description = ""
			},
			wantErr: true,
		},
		{
			name: "invalid column rejected",
			mutate: func(bf *BoardFile) {
				bf.Items[0].Column = BoardColumn("in_progress")
			},
			wantErr: true,
		},
		{
			name: "dangling target_person_id rejected",
			mutate: func(bf *BoardFile) {
				bf.Items[0].TargetPersonID = "person-ghost"
			},
			wantErr: true,
			errIs:   ErrUnknownPerson,
		},
		{
			name: "invalid deliverable_path rejected",
			mutate: func(bf *BoardFile) {
				bf.Items[0].DeliverablePath = "deliverables/person-ghost/清单.md"
			},
			wantErr: true,
			errIs:   ErrInvalidDeliverablePath,
		},
		{
			name: "cross_project empty target_project_id rejected",
			mutate: func(bf *BoardFile) {
				bf.Items[1].CrossProject.TargetProjectID = ""
			},
			wantErr: true,
		},
		{
			name:             "cross_project targeting self rejected when project id supplied",
			currentProjectID: "CT-26114",
			mutate: func(bf *BoardFile) {
				bf.Items[1].CrossProject.TargetProjectID = "CT-26114"
			},
			wantErr: true,
		},
		{
			name: "cross_project empty reason rejected",
			mutate: func(bf *BoardFile) {
				bf.Items[1].CrossProject.Reason = "  "
			},
			wantErr: true,
		},
		{
			name: "invalid raised_evidence rejected",
			mutate: func(bf *BoardFile) {
				bf.Items[0].RaisedEvidence = []EvidenceRef{{SourcePath: "sources/2026-12-22_现场录音.md", Quote: "错误捏造原话"}}
			},
			wantErr: true,
			errIs:   ErrQuoteNotFound,
		},
		{
			name: "invalid resolved_evidence rejected",
			mutate: func(bf *BoardFile) {
				bf.Items[2].ResolvedEvidence = []EvidenceRef{{SourcePath: "sources/../escape.md", Quote: "已确认只看东岸"}}
			},
			wantErr: true,
			errIs:   ErrInvalidSourcePath,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			bf := sampleValidBoard()
			tc.mutate(&bf)
			var err error
			if tc.currentProjectID != "" {
				err = ValidateBoardForProject(tc.currentProjectID, bf, people, sources)
			} else {
				err = ValidateBoard(bf, people, sources)
			}
			if !tc.wantErr {
				if err != nil {
					t.Fatalf("ValidateBoard() unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("ValidateBoard() expected error, got nil")
			}
			if tc.errIs != nil && !errors.Is(err, tc.errIs) {
				t.Fatalf("ValidateBoard() error = %v, want %v", err, tc.errIs)
			}
		})
	}
}

func TestValidateRejectsJSONEscapedNUL(t *testing.T) {
	people := sampleValidPeople()
	sources := sampleValidationSources()

	t.Run("deliverable_path with json escaped nul", func(t *testing.T) {
		var bf BoardFile
		raw := `{"items":[{"id":"i-1","title":"草稿","description":"描述","column":"todo","deliverable_path":"deliverables/person-qiu/记录\u0000稿.md"}]}`
		if err := json.Unmarshal([]byte(raw), &bf); err != nil {
			t.Fatalf("json.Unmarshal() unexpected error: %v", err)
		}
		if err := ValidateBoard(bf, people, sources); !errors.Is(err, ErrInvalidDeliverablePath) {
			t.Fatalf("ValidateBoard() error = %v, want %v", err, ErrInvalidDeliverablePath)
		}
	})

	t.Run("person id with json escaped nul", func(t *testing.T) {
		var pf PeopleFile
		raw := `{"people":[{"id":"person-\u0000qiu","name":"邱主任","org":"砚湖水库","role":"client_decision"}]}`
		if err := json.Unmarshal([]byte(raw), &pf); err != nil {
			t.Fatalf("json.Unmarshal() unexpected error: %v", err)
		}
		if err := ValidatePeople(pf, sources); err == nil {
			t.Fatalf("ValidatePeople() expected error for NUL person id, got nil")
		}
	})

	t.Run("project id with json escaped nul", func(t *testing.T) {
		var p Project
		raw := `{"id":"CT-\u000026114","name":"砚湖","client_org":"管理处","status":"active","stage":"初访","summary":"简述"}`
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			t.Fatalf("json.Unmarshal() unexpected error: %v", err)
		}
		if err := ValidateProject(p, people, sources); err == nil {
			t.Fatalf("ValidateProject() expected error for NUL project id, got nil")
		}
	})
}

func sampleValidationSources() map[string]string {
	return map[string]string{
		"sources/2026-12-22_现场录音.md": "林工：不要跟邱主任提　16 万或者维修框架，\n邱主任那边先只聊常规复查配合清单。\r\n邱主任：只看东岸坝前拦污栅，不保证清干净的话先别报清障。",
		"sources/2026-12-23_微信.md":   "望桐桥7号墩那份PDF表格排版有问题，顺便提醒桥梁组重导。\n东岸复查窗口已经确认在周四上午。",
	}
}

func sampleValidPeople() PeopleFile {
	return PeopleFile{
		People: []Person{
			{
				ID:       "person-qiu",
				Name:     "邱主任",
				Org:      "砚湖水库管理处",
				Role:     PersonRoleClientDecision,
				Title:    "运行科主任",
				Concerns: []string{"复查范围可控", "不越界承诺"},
				Boundaries: []RuleItem{
					{
						ID:      "rule-qiu-1",
						Level:   RuleLevelRedline,
						Content: "严禁提及 16 万口头估价或维修框架",
						Evidence: []EvidenceRef{
							{SourcePath: "sources/2026-12-22_现场录音.md", Quote: "不要跟邱主任提16万或者维修框架"},
						},
					},
				},
			},
			{
				ID:       "person-lin",
				Name:     "林工",
				Org:      "渠道合作方",
				Role:     PersonRoleChannelPartner,
				Concerns: []string{"常规复查推进"},
			},
		},
	}
}

func sampleValidProject() Project {
	return Project{
		ID:        "CT-26114",
		Name:      "砚湖水库大坝复查",
		ClientOrg: "砚湖水库管理处",
		Status:    ProjectStatusActive,
		Stage:     strings.Repeat("阶", MaxProjectStageRunes),
		Summary:   strings.Repeat("局", MaxProjectSummaryRunes),
		Workstreams: []Workstream{
			{ID: "ws-1", Title: "常规复查", Status: WorkstreamStatusActive, Summary: "聚焦东岸拦污栅"},
		},
		CardUpdates: []CardUpdate{
			{
				ID:       "cu-1",
				Field:    "复查范围",
				OldValue: "全坝体排查",
				NewValue: "仅东岸坝前拦污栅",
				Reason:   "现场明确聚焦重点部位",
				Status:   CardUpdateStatusPending,
				Evidence: []EvidenceRef{
					{SourcePath: "sources/2026-12-22_现场录音.md", Quote: "只看东岸坝前拦污栅"},
				},
			},
		},
		Conflicts: []Conflict{
			{
				ID:    "cf-1",
				Topic: "是否同步报清障方案",
				Sides: []ConflictSide{
					{
						PersonID: "person-qiu",
						Stance:   "不保证清干净就不报清障",
						Evidence: []EvidenceRef{
							{SourcePath: "sources/2026-12-22_现场录音.md", Quote: "不保证清干净的话先别报清障"},
						},
					},
					{
						PersonID: "person-lin",
						Stance:   "先发常规复查配合清单",
						Evidence: []EvidenceRef{
							{SourcePath: "sources/2026-12-22_现场录音.md", Quote: "邱主任那边先只聊常规复查配合清单"},
						},
					},
				},
			},
		},
		Guardrails: []RuleItem{
			{
				ID:      "gr-1",
				Level:   RuleLevelRedline,
				Content: "不承诺保证清干净",
				Evidence: []EvidenceRef{
					{SourcePath: "sources/2026-12-22_现场录音.md", Quote: "不保证清干净的话先别报清障"},
				},
			},
		},
	}
}

func sampleValidBoard() BoardFile {
	return BoardFile{
		Items: []BoardItem{
			{
				ID:              "item-1",
				Title:           "发出常规复查配合清单",
				Description:     "向邱主任同步周四上午复查配合事项",
				Column:          BoardColumnTodo,
				TargetPersonID:  "person-qiu",
				DeliverablePath: "deliverables/person-qiu/复查配合资料清单.md",
				RaisedEvidence: []EvidenceRef{
					{SourcePath: "sources/2026-12-22_现场录音.md", Quote: "邱主任那边先只聊常规复查配合清单"},
				},
			},
			{
				ID:              "item-2",
				Title:           "重导望桐桥7号墩PDF表格",
				Description:     "修复望桐桥7号墩PDF表格排版问题",
				Column:          BoardColumnBlocked,
				DeliverablePath: "deliverables/_shared/跨项目备忘.md",
				CrossProject: &CrossProjectRef{
					TargetProjectID: "CT-26110",
					Reason:          "望桐桥7号墩属于北洄河桥梁项目",
				},
				RaisedEvidence: []EvidenceRef{
					{SourcePath: "sources/2026-12-23_微信.md", Quote: "望桐桥7号墩那份PDF表格排版有问题"},
				},
			},
			{
				ID:             "item-3",
				Title:          "确认东岸复查窗口",
				Description:    "已通过微信确认周四上午窗口",
				Column:         BoardColumnResolved,
				ResolutionNote: "已确认周四上午",
				ResolvedEvidence: []EvidenceRef{
					{SourcePath: "sources/2026-12-23_微信.md", Quote: "东岸复查窗口已经确认在周四上午"},
				},
			},
		},
	}
}
