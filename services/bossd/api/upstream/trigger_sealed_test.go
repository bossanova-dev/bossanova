package upstream

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/envelope"
	"github.com/recurser/bossalib/triggerprompt"
	"github.com/recurser/bossd/internal/contentkeys"
)

type triggerTestKeys struct {
	scopes map[string]contentkeys.SessionScope
	keys   map[contentkey.KeyRef][]byte
}

func (k triggerTestKeys) SessionScope(_, origin string) (contentkeys.SessionScope, bool) {
	sc, ok := k.scopes[origin]
	return sc, ok
}

func (k triggerTestKeys) Key(ref contentkey.KeyRef) ([]byte, bool) {
	key, ok := k.keys[ref]
	if !ok {
		return nil, false
	}
	return bytes.Clone(key), true
}

func sealTriggerForTest(t *testing.T, tr *pb.Trigger, key []byte, ref *pb.ContentKeyRef) *pb.SealedBody {
	t.Helper()
	sealed, err := envelope.Seal(tr, ref, []string{"organization_id"}, cloudBodySealer{key: key})
	if err != nil {
		t.Fatalf("envelope.Seal(Trigger): %v", err)
	}
	return sealed.GetSealedBody()
}

func TestTriggerLaunchRendersSealedTemplate(t *testing.T) {
	orgKey := bytes.Repeat([]byte{0x31}, contentkey.KeySize)
	userKey := bytes.Repeat([]byte{0x42}, contentkey.KeySize)

	cases := []struct {
		name      string
		orgID     string
		scope     contentkeys.Scope
		wireRef   *pb.ContentKeyRef
		key       []byte
		keyRef    contentkey.KeyRef
		skillName string
	}{
		{
			name:  "organization key",
			orgID: "org-1",
			scope: contentkeys.Scope{Kind: contentkey.ScopeOrganization, ID: "org-1"},
			wireRef: &pb.ContentKeyRef{
				ScopeKind:  pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION,
				ScopeId:    "org-1",
				KeyVersion: 1,
			},
			key:       orgKey,
			keyRef:    contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-1", Version: 1},
			skillName: "boss-review",
		},
		{
			name:  "personal organization user key",
			orgID: "org-personal",
			scope: contentkeys.Scope{Kind: contentkey.ScopeUser, ID: "user-1"},
			wireRef: &pb.ContentKeyRef{
				ScopeKind:  pb.ContentKeyScope_CONTENT_KEY_SCOPE_USER,
				ScopeId:    "user-1",
				KeyVersion: 2,
			},
			key:       userKey,
			keyRef:    contentkey.KeyRef{ScopeKind: contentkey.ScopeUser, ScopeID: "user-1", Version: 2},
			skillName: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			creator := &fakeTriggerCreator{sessionID: "sess-sealed"}
			fx := newTriggerFixture(t, creator)
			fx.launcher.ContentKeys = triggerTestKeys{
				scopes: map[string]contentkeys.SessionScope{
					triggerTestOrigin: {OrganizationID: tc.orgID, OwnerUserID: "user-1", Scope: tc.scope},
				},
				keys: map[contentkey.KeyRef][]byte{tc.keyRef: tc.key},
			}

			sealedBody := sealTriggerForTest(t, &pb.Trigger{
				OrganizationId: tc.orgID,
				Name:           "Nightly PR Review",
				Launch: &pb.TriggerLaunchSettings{
					PromptTemplate: "Review {{event.repo}}#{{event.pr_number}} for {{trigger.name}}: {{payload.body.title}}",
					SkillName:      tc.skillName,
				},
			}, tc.key, tc.wireRef)

			excerpt := `{"event":{"type":"pull_request.opened","source":"github","repo":"acme/widgets","pr_number":42},"payload":{"body.title":"Fix login"}}`
			cmd := &pb.LaunchTriggerSessionCommand{
				InvocationId:   "inv-sealed-" + tc.orgID,
				TriggerId:      "trg-sealed",
				RepoOriginUrl:  triggerTestOrigin,
				SealedBody:     sealedBody,
				PayloadExcerpt: excerpt,
				PayloadFields:  []string{"body.title"},
			}

			res, code, err := fx.launcher.Launch(context.Background(), cmd)
			if err != nil {
				t.Fatalf("Launch = (%v, %v, %v), want nil error", res, code, err)
			}
			if res.GetSessionId() != "sess-sealed" {
				t.Fatalf("session_id = %q, want sess-sealed", res.GetSessionId())
			}
			req := creator.lastRequest()
			if req == nil {
				t.Fatal("expected CreateSessionRequest")
			}
			if req.GetTitle() != "Nightly PR Review" {
				t.Fatalf("Title = %q, want %q", req.GetTitle(), "Nightly PR Review")
			}
			wantPlan, err := triggerprompt.RenderPrompt(triggerprompt.Fields{
				Name:           "Nightly PR Review",
				PromptTemplate: "Review {{event.repo}}#{{event.pr_number}} for {{trigger.name}}: {{payload.body.title}}",
				SkillName:      tc.skillName,
				PayloadFields:  []string{"body.title"},
			}, []byte(excerpt))
			if err != nil {
				t.Fatalf("expected render: %v", err)
			}
			if req.GetPlan() != wantPlan {
				t.Fatalf("Plan =\n%q\nwant\n%q", req.GetPlan(), wantPlan)
			}
		})
	}
}

func TestTriggerLaunchRenderFailure(t *testing.T) {
	orgKey := bytes.Repeat([]byte{0x31}, contentkey.KeySize)
	wrongKey := bytes.Repeat([]byte{0x99}, contentkey.KeySize)
	orgRef := &pb.ContentKeyRef{
		ScopeKind:  pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION,
		ScopeId:    "org-1",
		KeyVersion: 1,
	}
	orgKeyRef := contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-1", Version: 1}
	keys := triggerTestKeys{
		scopes: map[string]contentkeys.SessionScope{
			triggerTestOrigin: {
				OrganizationID: "org-1",
				OwnerUserID:    "user-1",
				Scope:          contentkeys.Scope{Kind: contentkey.ScopeOrganization, ID: "org-1"},
			},
		},
		keys: map[contentkey.KeyRef][]byte{orgKeyRef: orgKey},
	}

	validSealed := sealTriggerForTest(t, &pb.Trigger{
		OrganizationId: "org-1",
		Name:           "Deploy",
		Launch:         &pb.TriggerLaunchSettings{PromptTemplate: "Handle {{payload.body.ref}}"},
	}, orgKey, orgRef)

	cases := []struct {
		name       string
		keys       TriggerContentKeys
		cmd        *pb.LaunchTriggerSessionCommand
		wantCode   pb.CommandResult_ErrorCode
		wantSubstr string
	}{
		{
			name: "undeclared payload placeholder",
			keys: keys,
			cmd: &pb.LaunchTriggerSessionCommand{
				InvocationId:   "inv-undeclared",
				TriggerId:      "trg-1",
				RepoOriginUrl:  triggerTestOrigin,
				SealedBody:     validSealed,
				PayloadExcerpt: `{"payload":{"body.ref":"main"}}`,
				PayloadFields:  nil,
			},
			wantCode:   pb.CommandResult_ERROR_CODE_INVALID_ARGUMENT,
			wantSubstr: "unknown placeholder {{payload.body.ref}}",
		},
		{
			name: "malformed excerpt",
			keys: keys,
			cmd: &pb.LaunchTriggerSessionCommand{
				InvocationId:   "inv-bad-excerpt",
				TriggerId:      "trg-1",
				RepoOriginUrl:  triggerTestOrigin,
				SealedBody:     validSealed,
				PayloadExcerpt: `{"event":`,
				PayloadFields:  []string{"body.ref"},
			},
			wantCode:   pb.CommandResult_ERROR_CODE_INVALID_ARGUMENT,
			wantSubstr: "decode excerpt",
		},
		{
			name: "unopenable ciphertext",
			keys: keys,
			cmd: &pb.LaunchTriggerSessionCommand{
				InvocationId:  "inv-wrong-key",
				TriggerId:     "trg-1",
				RepoOriginUrl: triggerTestOrigin,
				SealedBody: sealTriggerForTest(t, &pb.Trigger{
					OrganizationId: "org-1",
					Name:           "Deploy",
					Launch:         &pb.TriggerLaunchSettings{PromptTemplate: "Go"},
				}, wrongKey, orgRef),
			},
			wantCode:   pb.CommandResult_ERROR_CODE_INVALID_ARGUMENT,
			wantSubstr: "open sealed trigger body",
		},
		{
			name: "invalid key reference",
			keys: keys,
			cmd: &pb.LaunchTriggerSessionCommand{
				InvocationId:  "inv-bad-key-ref",
				TriggerId:     "trg-1",
				RepoOriginUrl: triggerTestOrigin,
				SealedBody: &pb.SealedBody{
					SealedType: "bossanova.v1.Trigger",
					Ciphertext: []byte("opaque"),
				},
			},
			wantCode:   pb.CommandResult_ERROR_CODE_INVALID_ARGUMENT,
			wantSubstr: "invalid key reference",
		},
		{
			name: "missing content keys",
			keys: nil,
			cmd: &pb.LaunchTriggerSessionCommand{
				InvocationId:  "inv-no-keys",
				TriggerId:     "trg-1",
				RepoOriginUrl: triggerTestOrigin,
				SealedBody:    validSealed,
			},
			wantCode:   pb.CommandResult_ERROR_CODE_UNSPECIFIED,
			wantSubstr: "content keys unavailable",
		},
		{
			name: "unresolved organization scope",
			keys: triggerTestKeys{},
			cmd: &pb.LaunchTriggerSessionCommand{
				InvocationId:  "inv-no-scope",
				TriggerId:     "trg-1",
				RepoOriginUrl: triggerTestOrigin,
				SealedBody:    validSealed,
			},
			wantCode:   pb.CommandResult_ERROR_CODE_UNSPECIFIED,
			wantSubstr: "cannot resolve organization scope",
		},
		{
			name: "missing key version",
			keys: triggerTestKeys{scopes: keys.scopes},
			cmd: &pb.LaunchTriggerSessionCommand{
				InvocationId:  "inv-missing-version",
				TriggerId:     "trg-1",
				RepoOriginUrl: triggerTestOrigin,
				SealedBody:    validSealed,
			},
			wantCode:   pb.CommandResult_ERROR_CODE_UNSPECIFIED,
			wantSubstr: "content key unavailable",
		},
		{
			name: "mismatched organization key scope",
			keys: keys,
			cmd: &pb.LaunchTriggerSessionCommand{
				InvocationId:  "inv-wrong-org",
				TriggerId:     "trg-1",
				RepoOriginUrl: triggerTestOrigin,
				SealedBody: sealTriggerForTest(t, &pb.Trigger{
					OrganizationId: "org-other",
					Name:           "Deploy",
					Launch:         &pb.TriggerLaunchSettings{PromptTemplate: "Go"},
				}, orgKey, &pb.ContentKeyRef{
					ScopeKind:  pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION,
					ScopeId:    "org-other",
					KeyVersion: 1,
				}),
			},
			wantCode:   pb.CommandResult_ERROR_CODE_UNSPECIFIED,
			wantSubstr: "key scope does not match",
		},
		{
			name: "unregistered repo returns NOT_FOUND before key lookup",
			keys: nil,
			cmd: &pb.LaunchTriggerSessionCommand{
				InvocationId:  "inv-missing-repo",
				TriggerId:     "trg-1",
				RepoOriginUrl: "https://github.com/acme/not-registered",
				SealedBody:    validSealed,
			},
			wantCode:   pb.CommandResult_ERROR_CODE_NOT_FOUND,
			wantSubstr: "not registered on this daemon",
		},
		{
			name: "empty prompt template inside sealed body",
			keys: keys,
			cmd: &pb.LaunchTriggerSessionCommand{
				InvocationId:  "inv-empty-tmpl",
				TriggerId:     "trg-1",
				RepoOriginUrl: triggerTestOrigin,
				SealedBody: sealTriggerForTest(t, &pb.Trigger{
					OrganizationId: "org-1",
					Name:           "Deploy",
					Launch:         &pb.TriggerLaunchSettings{PromptTemplate: ""},
				}, orgKey, orgRef),
			},
			wantCode:   pb.CommandResult_ERROR_CODE_INVALID_ARGUMENT,
			wantSubstr: "prompt template is required",
		},
		{
			name: "sealed body combined with plaintext prompt",
			keys: keys,
			cmd: &pb.LaunchTriggerSessionCommand{
				InvocationId:  "inv-mixed",
				TriggerId:     "trg-1",
				RepoOriginUrl: triggerTestOrigin,
				Prompt:        "plaintext",
				SealedBody:    validSealed,
			},
			wantCode:   pb.CommandResult_ERROR_CODE_INVALID_ARGUMENT,
			wantSubstr: "cannot be combined",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			creator := &fakeTriggerCreator{sessionID: "sess-never"}
			fx := newTriggerFixture(t, creator)
			fx.launcher.ContentKeys = tc.keys

			res, code, err := fx.launcher.Launch(context.Background(), tc.cmd)
			if err == nil || res != nil {
				t.Fatalf("Launch = (%v, %v, %v), want error", res, code, err)
			}
			if code != tc.wantCode {
				t.Fatalf("error code = %v, want %v", code, tc.wantCode)
			}
			if !strings.Contains(err.Error(), tc.wantSubstr) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.wantSubstr)
			}
			if creator.calls.Load() != 0 {
				t.Fatalf("creator was called %d times on render failure", creator.calls.Load())
			}
		})
	}
}

func TestTriggerGateRunnerSealedBody(t *testing.T) {
	orgKey := bytes.Repeat([]byte{0x52}, contentkey.KeySize)
	orgRef := &pb.ContentKeyRef{
		ScopeKind:  pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION,
		ScopeId:    "org-1",
		KeyVersion: 1,
	}
	keys := triggerTestKeys{
		scopes: map[string]contentkeys.SessionScope{
			triggerTestOrigin: {
				OrganizationID: "org-1",
				OwnerUserID:    "user-1",
				Scope:          contentkeys.Scope{Kind: contentkey.ScopeOrganization, ID: "org-1"},
			},
		},
		keys: map[contentkey.KeyRef][]byte{
			{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-1", Version: 1}: orgKey,
		},
	}

	t.Run("opens sealed gate script and runs it", func(t *testing.T) {
		fx := newGateFixture(t)
		fx.runner.ContentKeys = keys
		writeScript(t, fx.repoDir, "scripts/check.sh", ranMarker+`; [ "$(cat)" = '{"action":"opened"}' ]`, 0o755)
		sb := sealTriggerForTest(t, &pb.Trigger{
			OrganizationId: "org-1",
			Name:           "Gated",
			Launch:         &pb.TriggerLaunchSettings{PromptTemplate: "Go"},
			Gate:           &pb.TriggerGate{ScriptPath: "scripts/check.sh", TimeoutSeconds: 10},
		}, orgKey, orgRef)

		res, code, err := fx.runner.Run(context.Background(), &pb.RunTriggerGateCommand{
			InvocationId:   "inv-sealed-gate",
			TriggerId:      "trg-1",
			RepoOriginUrl:  triggerTestOrigin,
			TimeoutSeconds: 10,
			InputJson:      `{"action":"opened"}`,
			SealedBody:     sb,
		})
		if err != nil {
			t.Fatalf("Run = (%v, %v, %v), want nil error", res, code, err)
		}
		if res.GetVerdict() != pb.TriggerGateVerdict_TRIGGER_GATE_VERDICT_PASSED {
			t.Fatalf("verdict = %v, want PASSED", res.GetVerdict())
		}
		if !fx.ran() {
			t.Fatal("expected sealed gate script to run")
		}
	})

	t.Run("rejects unsafe or unopenable sealed gate script", func(t *testing.T) {
		badCases := []struct {
			name       string
			cmd        *pb.RunTriggerGateCommand
			wantSubstr string
		}{
			{
				name: "parent traversal script",
				cmd: &pb.RunTriggerGateCommand{
					InvocationId:  "inv-bad-path",
					TriggerId:     "trg-1",
					RepoOriginUrl: triggerTestOrigin,
					SealedBody: sealTriggerForTest(t, &pb.Trigger{
						OrganizationId: "org-1",
						Gate:           &pb.TriggerGate{ScriptPath: "../outside.sh"},
					}, orgKey, orgRef),
				},
				wantSubstr: `must not contain a ".." segment`,
			},
			{
				name: "empty script path in sealed body",
				cmd: &pb.RunTriggerGateCommand{
					InvocationId:  "inv-empty-path",
					TriggerId:     "trg-1",
					RepoOriginUrl: triggerTestOrigin,
					SealedBody: sealTriggerForTest(t, &pb.Trigger{
						OrganizationId: "org-1",
						Name:           "No Gate",
					}, orgKey, orgRef),
				},
				wantSubstr: "script path is required",
			},
			{
				name: "mixed sealed body and plaintext gate command",
				cmd: &pb.RunTriggerGateCommand{
					InvocationId:  "inv-mixed-gate",
					TriggerId:     "trg-1",
					RepoOriginUrl: triggerTestOrigin,
					GateCommand:   "./scripts/check.sh",
					SealedBody: sealTriggerForTest(t, &pb.Trigger{
						OrganizationId: "org-1",
						Gate:           &pb.TriggerGate{ScriptPath: "scripts/check.sh"},
					}, orgKey, orgRef),
				},
				wantSubstr: "cannot be combined",
			},
		}
		for _, tc := range badCases {
			t.Run(tc.name, func(t *testing.T) {
				fx := newGateFixture(t)
				fx.runner.ContentKeys = keys
				res, code, err := fx.runner.Run(context.Background(), tc.cmd)
				if err == nil || res != nil {
					t.Fatalf("Run = (%v, %v, %v), want error", res, code, err)
				}
				if code != pb.CommandResult_ERROR_CODE_INVALID_ARGUMENT {
					t.Fatalf("code = %v, want INVALID_ARGUMENT", code)
				}
				if !strings.Contains(err.Error(), tc.wantSubstr) {
					t.Fatalf("err = %q, want substring %q", err.Error(), tc.wantSubstr)
				}
			})
		}
	})

	t.Run("classifies transient key/scope unavailability and unregistered repo for sealed gate", func(t *testing.T) {
		sb := sealTriggerForTest(t, &pb.Trigger{
			OrganizationId: "org-1",
			Name:           "Gated",
			Gate:           &pb.TriggerGate{ScriptPath: "scripts/check.sh"},
		}, orgKey, orgRef)

		for _, tc := range []struct {
			name     string
			keys     TriggerContentKeys
			origin   string
			wantCode pb.CommandResult_ErrorCode
		}{
			{
				name:     "unwired content keys returns UNSPECIFIED",
				keys:     nil,
				origin:   triggerTestOrigin,
				wantCode: pb.CommandResult_ERROR_CODE_UNSPECIFIED,
			},
			{
				name:     "missing scope returns UNSPECIFIED",
				keys:     triggerTestKeys{},
				origin:   triggerTestOrigin,
				wantCode: pb.CommandResult_ERROR_CODE_UNSPECIFIED,
			},
			{
				name:     "missing key version returns UNSPECIFIED",
				keys:     triggerTestKeys{scopes: keys.scopes},
				origin:   triggerTestOrigin,
				wantCode: pb.CommandResult_ERROR_CODE_UNSPECIFIED,
			},
			{
				name:     "unregistered repo returns NOT_FOUND before key lookup",
				keys:     nil,
				origin:   "https://github.com/acme/not-registered",
				wantCode: pb.CommandResult_ERROR_CODE_NOT_FOUND,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				fx := newGateFixture(t)
				fx.runner.ContentKeys = tc.keys
				res, code, err := fx.runner.Run(context.Background(), &pb.RunTriggerGateCommand{
					InvocationId:  "inv-gate-code",
					TriggerId:     "trg-1",
					RepoOriginUrl: tc.origin,
					SealedBody:    sb,
				})
				if err == nil || res != nil {
					t.Fatalf("Run = (%v, %v, %v), want error", res, code, err)
				}
				if code != tc.wantCode {
					t.Fatalf("code = %v, want %v", code, tc.wantCode)
				}
			})
		}
	})
}
