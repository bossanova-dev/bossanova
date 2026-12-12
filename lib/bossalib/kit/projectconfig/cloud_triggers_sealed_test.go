package projectconfig

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/envelope"
	"github.com/recurser/bossalib/triggerprompt"
	"google.golang.org/protobuf/proto"
)

type testTriggerSealer struct {
	key []byte
	ref contentkey.KeyRef
}

func (s testTriggerSealer) Seal(ref *pb.ContentKeyRef, aad, plaintext []byte) (*pb.SealedBody, error) {
	sealed, err := contentkey.Seal(s.key, s.ref, aad, plaintext)
	if err != nil {
		return nil, err
	}
	return &pb.SealedBody{
		KeyRef:     proto.CloneOf(ref),
		Salt:       sealed.Salt,
		Ciphertext: sealed.Ciphertext,
	}, nil
}

type sealingCloudWriter struct {
	*fakeCloud
	sealer       testTriggerSealer
	wireCreates  []*pb.CreateTriggerRequest
	wireUpdates  []*pb.UpdateTriggerRequest
	storedSealed map[string]*pb.SealedBody
}

func (w *sealingCloudWriter) sealFields(orgID string, fields triggerprompt.Fields) (*pb.SealedBody, error) {
	if err := triggerprompt.ValidateSealedFields(fields); err != nil {
		return nil, err
	}
	trig := &pb.Trigger{
		OrganizationId: orgID,
		Name:           fields.Name,
		Launch: &pb.TriggerLaunchSettings{
			PromptTemplate: fields.PromptTemplate,
			SkillName:      fields.SkillName,
		},
	}
	if fields.GateScriptPath != "" {
		trig.Gate = &pb.TriggerGate{ScriptPath: fields.GateScriptPath, TimeoutSeconds: fields.GateTimeoutSeconds}
	}
	ref := &pb.ContentKeyRef{
		ScopeKind:  pb.ContentKeyScope(w.sealer.ref.ScopeKind),
		ScopeId:    w.sealer.ref.ScopeID,
		KeyVersion: w.sealer.ref.Version,
	}
	sealed, err := envelope.Seal(trig, ref, []string{"organization_id"}, w.sealer)
	if err != nil {
		return nil, err
	}
	return sealed.GetSealedBody(), nil
}

func (w *sealingCloudWriter) CreateTrigger(ctx context.Context, req *pb.CreateTriggerRequest) (*pb.CreateTriggerResponse, error) {
	sb, err := w.sealFields(req.GetOrganizationId(), triggerprompt.Fields{
		Name:               req.GetName(),
		PromptTemplate:     req.GetLaunch().GetPromptTemplate(),
		SkillName:          req.GetLaunch().GetSkillName(),
		GateScriptPath:     req.GetGate().GetScriptPath(),
		GateTimeoutSeconds: req.GetGate().GetTimeoutSeconds(),
		PayloadFields:      req.GetPayloadFields(),
	})
	if err != nil {
		return nil, err
	}
	wire := proto.CloneOf(req)
	wire.Name = ""
	if wire.Launch != nil {
		wire.Launch.PromptTemplate = ""
		wire.Launch.SkillName = ""
	}
	if wire.Gate != nil {
		wire.Gate.ScriptPath = ""
	}
	wire.SealedBody = sb
	w.wireCreates = append(w.wireCreates, wire)

	resp, err := w.fakeCloud.CreateTrigger(ctx, req)
	if err != nil {
		return nil, err
	}
	if w.storedSealed == nil {
		w.storedSealed = make(map[string]*pb.SealedBody)
	}
	w.storedSealed[resp.GetTrigger().GetId()] = proto.CloneOf(sb)
	return resp, nil
}

func (w *sealingCloudWriter) UpdateTrigger(ctx context.Context, req *pb.UpdateTriggerRequest) (*pb.Trigger, error) {
	cur := w.trigger(req.GetId())
	name := cur.GetName()
	if req.Name != nil {
		name = req.GetName()
	}
	prompt := cur.GetLaunch().GetPromptTemplate()
	skill := cur.GetLaunch().GetSkillName()
	if req.Launch != nil {
		prompt = req.Launch.GetPromptTemplate()
		skill = req.Launch.GetSkillName()
	}
	gatePath := cur.GetGate().GetScriptPath()
	gateTimeout := cur.GetGate().GetTimeoutSeconds()
	if req.ShouldClearGate {
		gatePath = ""
		gateTimeout = 0
	} else if req.Gate != nil {
		gatePath = req.Gate.GetScriptPath()
		gateTimeout = req.Gate.GetTimeoutSeconds()
	}
	payloadFields := cur.GetPayloadFields()
	if req.ShouldClearPayloadFields {
		payloadFields = nil
	} else if len(req.PayloadFields) > 0 {
		payloadFields = req.PayloadFields
	}
	sb, err := w.sealFields(cur.GetOrganizationId(), triggerprompt.Fields{
		Name:               name,
		PromptTemplate:     prompt,
		SkillName:          skill,
		GateScriptPath:     gatePath,
		GateTimeoutSeconds: gateTimeout,
		PayloadFields:      payloadFields,
	})
	if err != nil {
		return nil, err
	}
	wire := proto.CloneOf(req)
	wire.Name = nil
	if wire.Launch != nil {
		wire.Launch.PromptTemplate = ""
		wire.Launch.SkillName = ""
	}
	if wire.Gate != nil {
		wire.Gate.ScriptPath = ""
	}
	wire.SealedBody = sb
	w.wireUpdates = append(w.wireUpdates, wire)

	updated, err := w.fakeCloud.UpdateTrigger(ctx, req)
	if err != nil {
		return nil, err
	}
	if w.storedSealed == nil {
		w.storedSealed = make(map[string]*pb.SealedBody)
	}
	w.storedSealed[updated.GetId()] = proto.CloneOf(sb)
	return updated, nil
}

func TestCloudTriggers_UnchangedNotResealedAndChangedSeals(t *testing.T) {
	t.Parallel()
	sealer := testTriggerSealer{
		key: bytes.Repeat([]byte{0x42}, contentkey.KeySize),
		ref: contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: cloudOrg, Version: 1},
	}

	desired := Trigger{
		Name:          "deploy-watcher",
		Type:          "github",
		Enabled:       ptr(true),
		GitHub:        NewProtoObject(&pb.GitHubTriggerConfig{EventTypes: []string{"push"}}),
		Launch:        NewProtoObject(&pb.TriggerLaunchSettings{PromptTemplate: "Inspect {{payload.body.ref}}", SkillName: "boss-review"}),
		PayloadFields: []string{"body.ref"},
		Gate:          NewProtoObject(&pb.TriggerGate{ScriptPath: "ci/check.sh", TimeoutSeconds: 30}),
		Placement:     Placement{Mode: PlacementFirstAvailable},
	}
	cfg := &Config{Version: SchemaVersion, Project: "widget", Repo: Repo{OriginURL: cloudOrigin}, Cloud: &Cloud{Triggers: []Trigger{desired}}}
	opts := CloudOptions{CanMintSecrets: true}

	cloud := &sealingCloudWriter{fakeCloud: &fakeCloud{}, sealer: sealer}
	plan := planOf(t, cfg, cloud.fakeCloud, opts)
	res, err := ApplyCloud(context.Background(), cloud, cloud.fakeCloud, plan)
	if err != nil {
		t.Fatalf("first ApplyCloud: %v", err)
	}
	if len(res.Applied) != 1 || len(cloud.wireCreates) != 1 {
		t.Fatalf("first apply: applied=%d wireCreates=%d, want 1/1", len(res.Applied), len(cloud.wireCreates))
	}
	wireCreate := cloud.wireCreates[0]
	if wireCreate.GetSealedBody() == nil || wireCreate.GetName() != "" || wireCreate.GetLaunch().GetPromptTemplate() != "" || wireCreate.GetGate().GetScriptPath() != "" {
		t.Fatalf("wire CreateTrigger leaked plaintext or missed sealed_body: %+v", wireCreate)
	}

	plan2 := planOf(t, cfg, cloud.fakeCloud, opts)
	res2, err := ApplyCloud(context.Background(), cloud, cloud.fakeCloud, plan2)
	if err != nil {
		t.Fatalf("second ApplyCloud: %v", err)
	}
	if len(res2.Applied) != 0 || len(cloud.wireUpdates) != 0 {
		t.Fatalf("unchanged apply should emit 0 writes: applied=%d wireUpdates=%d", len(res2.Applied), len(cloud.wireUpdates))
	}

	updatedDesired := desired
	updatedDesired.Launch = NewProtoObject(&pb.TriggerLaunchSettings{PromptTemplate: "Updated {{payload.body.ref}}", SkillName: "boss-review"})
	updatedDesired.Gate = nil
	cfg3 := &Config{Version: SchemaVersion, Project: "widget", Repo: Repo{OriginURL: cloudOrigin}, Cloud: &Cloud{Triggers: []Trigger{updatedDesired}}}
	plan3 := planOf(t, cfg3, cloud.fakeCloud, opts)
	res3, err := ApplyCloud(context.Background(), cloud, cloud.fakeCloud, plan3)
	if err != nil {
		t.Fatalf("third ApplyCloud: %v", err)
	}
	if len(res3.Applied) != 1 || len(cloud.wireUpdates) != 1 {
		t.Fatalf("changed apply: applied=%d wireUpdates=%d, want 1/1", len(res3.Applied), len(cloud.wireUpdates))
	}
	wireUpdate := cloud.wireUpdates[0]
	if wireUpdate.GetOrganizationId() != cloudOrg || wireUpdate.GetSealedBody() == nil || wireUpdate.GetLaunch().GetPromptTemplate() != "" || !wireUpdate.GetShouldClearGate() || wireUpdate.GetGate() != nil {
		t.Fatalf("wire UpdateTrigger mismatch: %+v", wireUpdate)
	}
}

func TestCloudTriggers_UnopenedTriggersSkipReconciliation(t *testing.T) {
	t.Parallel()
	marker, err := Marker("widget")
	if err != nil {
		t.Fatalf("Marker: %v", err)
	}
	desired := Trigger{
		Name:      "deploy-watcher",
		Type:      "github",
		Enabled:   ptr(true),
		GitHub:    NewProtoObject(&pb.GitHubTriggerConfig{EventTypes: []string{"push"}}),
		Launch:    NewProtoObject(&pb.TriggerLaunchSettings{PromptTemplate: "Inspect"}),
		Placement: Placement{Mode: PlacementFirstAvailable},
	}

	unopenedSealed := &pb.Trigger{
		Id:             "trg-sealed-unopened",
		OrganizationId: cloudOrg,
		RepoOriginUrl:  cloudOrigin,
		ManagedBy:      marker,
		IsEnabled:      true,
		TriggerType:    "github",
		SealedBody:     &pb.SealedBody{SealedType: "bossanova.v1.Trigger", Ciphertext: []byte("opaque")},
	}
	gatewayStripped := &pb.Trigger{
		Id:             "trg-gateway-stripped",
		OrganizationId: cloudOrg,
		RepoOriginUrl:  cloudOrigin,
		ManagedBy:      marker,
		IsEnabled:      true,
		TriggerType:    "github",
	}

	for _, tc := range []struct {
		name     string
		live     []*pb.Trigger
		desired  []Trigger
		prune    bool
		wantIDs  []string
		wantOps  int
		wantSkip bool
	}{
		{
			name:     "unopened sealed with desired triggers skips without duplicate or disable",
			live:     []*pb.Trigger{unopenedSealed},
			desired:  []Trigger{desired},
			prune:    false,
			wantIDs:  []string{"deploy-watcher"},
			wantOps:  0,
			wantSkip: true,
		},
		{
			name:     "unopened sealed with desired triggers and prune skips without delete",
			live:     []*pb.Trigger{unopenedSealed},
			desired:  []Trigger{desired},
			prune:    true,
			wantIDs:  []string{"deploy-watcher"},
			wantOps:  0,
			wantSkip: true,
		},
		{
			name:     "unopened sealed with empty triggers list and prune does not delete",
			live:     []*pb.Trigger{unopenedSealed},
			desired:  []Trigger{},
			prune:    true,
			wantIDs:  []string{"trg-sealed-unopened"},
			wantOps:  0,
			wantSkip: true,
		},
		{
			name:     "gateway-stripped nameless trigger skips without create or disable",
			live:     []*pb.Trigger{gatewayStripped},
			desired:  []Trigger{desired},
			prune:    true,
			wantIDs:  []string{"deploy-watcher"},
			wantOps:  0,
			wantSkip: true,
		},
		{
			name:     "gateway-stripped nameless trigger with empty triggers list does not disable",
			live:     []*pb.Trigger{gatewayStripped},
			desired:  []Trigger{},
			prune:    false,
			wantIDs:  []string{"trg-gateway-stripped"},
			wantOps:  0,
			wantSkip: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &Config{
				Version: SchemaVersion,
				Project: "widget",
				Repo:    Repo{OriginURL: cloudOrigin},
				Cloud:   &Cloud{Triggers: tc.desired},
			}
			st := &CloudState{Org: cloudOrg, Triggers: tc.live}
			plan := PlanCloud(cfg, st, CloudOptions{Org: cloudOrg, CanMintSecrets: true, Prune: tc.prune})
			if plan.HasWrites() || len(plan.ops) != tc.wantOps {
				t.Fatalf("plan emitted writes for unopened trigger: ops=%d changes=%+v", len(plan.ops), plan.Changes)
			}
			if !plan.Blocked() || plan.Converged() {
				t.Fatalf("plan Blocked=%v Converged=%v, want true/false", plan.Blocked(), plan.Converged())
			}
			if len(plan.Changes) != len(tc.wantIDs) {
				t.Fatalf("changes = %+v, want %d skipped", plan.Changes, len(tc.wantIDs))
			}
			for i, wantID := range tc.wantIDs {
				ch := plan.Changes[i]
				if ch.Action != ActionSkip || ch.Reason != ReasonTriggersUnreadable || ch.Identity != wantID {
					t.Errorf("change[%d] = %+v, want skip/%s for %q", i, ch, ReasonTriggersUnreadable, wantID)
				}
			}
		})
	}

	t.Run("unopened unmarked trigger for another repo does not block this repo", func(t *testing.T) {
		otherRepoUnopened := &pb.Trigger{
			Id:             "trg-other-repo",
			OrganizationId: cloudOrg,
			RepoOriginUrl:  "https://github.com/acme/other-repo",
			IsEnabled:      true,
			TriggerType:    "github",
			SealedBody:     &pb.SealedBody{SealedType: "bossanova.v1.Trigger", Ciphertext: []byte("opaque")},
		}
		cfg := &Config{
			Version: SchemaVersion,
			Project: "widget",
			Repo:    Repo{OriginURL: cloudOrigin},
			Cloud:   &Cloud{Triggers: []Trigger{desired}},
		}
		st := &CloudState{Org: cloudOrg, Triggers: []*pb.Trigger{otherRepoUnopened}}
		plan := PlanCloud(cfg, st, CloudOptions{Org: cloudOrg, CanMintSecrets: true})
		if len(plan.Changes) != 1 || plan.Changes[0].Action != ActionCreate {
			t.Fatalf("changes = %+v, want single ActionCreate", plan.Changes)
		}
	})
}

func TestCloudTriggers_MigratedUnsealedTriggersAllowRecovery(t *testing.T) {
	t.Parallel()
	marker, err := Marker("widget")
	if err != nil {
		t.Fatalf("Marker: %v", err)
	}
	desired := Trigger{
		Name:      "deploy-watcher",
		Type:      "github",
		Enabled:   ptr(true),
		GitHub:    NewProtoObject(&pb.GitHubTriggerConfig{EventTypes: []string{"push"}}),
		Launch:    NewProtoObject(&pb.TriggerLaunchSettings{PromptTemplate: "Inspect"}),
		Placement: Placement{Mode: PlacementFirstAvailable},
	}
	migratedOwn := &pb.Trigger{
		Id:             "trg-migrated-own",
		OrganizationId: cloudOrg,
		RepoOriginUrl:  cloudOrigin,
		ManagedBy:      marker,
		IsEnabled:      false,
		TriggerType:    "github",
	}
	migratedOther := &pb.Trigger{
		Id:             "trg-migrated-other",
		OrganizationId: cloudOrg,
		RepoOriginUrl:  cloudOrigin,
		ManagedBy:      "boss-project:other",
		IsEnabled:      false,
		TriggerType:    "github",
	}
	migratedUnmarked := &pb.Trigger{
		Id:             "trg-migrated-unmarked",
		OrganizationId: cloudOrg,
		RepoOriginUrl:  cloudOrigin,
		IsEnabled:      false,
		TriggerType:    "github",
	}

	t.Run("reconciles desired trigger and warns on migrated own row without prune", func(t *testing.T) {
		cfg := &Config{
			Version: SchemaVersion,
			Project: "widget",
			Repo:    Repo{OriginURL: cloudOrigin},
			Cloud:   &Cloud{Triggers: []Trigger{desired}},
		}
		st := &CloudState{Org: cloudOrg, Triggers: []*pb.Trigger{migratedOwn, migratedOther, migratedUnmarked}}
		plan := PlanCloud(cfg, st, CloudOptions{Org: cloudOrg, CanMintSecrets: true, Prune: false})
		if plan.Blocked() {
			t.Fatalf("plan should not be blocked by migrated unsealed triggers: %+v", plan.Changes)
		}
		if len(plan.Changes) != 1 || plan.Changes[0].Action != ActionCreate || plan.Changes[0].Identity != "deploy-watcher" {
			t.Fatalf("changes = %+v, want single ActionCreate for deploy-watcher", plan.Changes)
		}
		if !slices.ContainsFunc(plan.Warnings, func(w string) bool { return strings.Contains(w, "trg-migrated-own") }) {
			t.Fatalf("warnings = %v, want warning for trg-migrated-own", plan.Warnings)
		}
	})

	t.Run("creates sealed replacement and prunes migrated own row end-to-end", func(t *testing.T) {
		sealer := testTriggerSealer{
			key: bytes.Repeat([]byte{0x42}, contentkey.KeySize),
			ref: contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: cloudOrg, Version: 1},
		}
		cfg := &Config{
			Version: SchemaVersion,
			Project: "widget",
			Repo:    Repo{OriginURL: cloudOrigin},
			Cloud:   &Cloud{Triggers: []Trigger{desired}},
		}
		opts := CloudOptions{Org: cloudOrg, CanMintSecrets: true, Prune: true}
		cloud := &sealingCloudWriter{
			fakeCloud: &fakeCloud{triggers: []*pb.Trigger{proto.CloneOf(migratedOwn), proto.CloneOf(migratedOther), proto.CloneOf(migratedUnmarked)}},
			sealer:    sealer,
		}
		plan := planOf(t, cfg, cloud.fakeCloud, opts)
		if plan.Blocked() {
			t.Fatalf("plan blocked: %+v", plan.Changes)
		}
		if len(plan.Changes) != 2 ||
			plan.Changes[0].Action != ActionCreate || plan.Changes[0].Identity != "deploy-watcher" ||
			plan.Changes[1].Action != ActionDelete || plan.Changes[1].Identity != "trg-migrated-own" {
			t.Fatalf("changes = %+v, want create deploy-watcher + delete trg-migrated-own", plan.Changes)
		}
		res, err := ApplyCloud(context.Background(), cloud, cloud.fakeCloud, plan)
		if err != nil {
			t.Fatalf("ApplyCloud: %v", err)
		}
		if len(res.Applied) != 2 || len(cloud.wireCreates) != 1 {
			t.Fatalf("applied=%d wireCreates=%d, want 2/1", len(res.Applied), len(cloud.wireCreates))
		}
		if cloud.trigger("trg-migrated-own") != nil {
			t.Fatal("trg-migrated-own was not deleted")
		}
		if cloud.trigger("trg-migrated-other") == nil || cloud.trigger("trg-migrated-unmarked") == nil {
			t.Fatal("foreign or unmarked migrated trigger was deleted")
		}
		after := planOf(t, cfg, cloud.fakeCloud, opts)
		if !after.Converged() || after.HasWrites() {
			t.Fatalf("after recovery: converged=%v writes=%v changes=%+v", after.Converged(), after.HasWrites(), after.Changes)
		}
	})

	t.Run("empty desired list with prune deletes migrated own row", func(t *testing.T) {
		cfg := &Config{
			Version: SchemaVersion,
			Project: "widget",
			Repo:    Repo{OriginURL: cloudOrigin},
			Cloud:   &Cloud{Triggers: []Trigger{}},
		}
		st := &CloudState{Org: cloudOrg, Triggers: []*pb.Trigger{migratedOwn}}
		plan := PlanCloud(cfg, st, CloudOptions{Org: cloudOrg, CanMintSecrets: true, Prune: true})
		if plan.Blocked() || len(plan.Changes) != 1 || plan.Changes[0].Action != ActionDelete || plan.Changes[0].Identity != "trg-migrated-own" {
			t.Fatalf("changes = %+v (blocked=%v), want single delete for trg-migrated-own", plan.Changes, plan.Blocked())
		}
	})

	t.Run("disabled unopened sealed trigger and disabled gateway-stripped trigger still skip", func(t *testing.T) {
		disabledSealed := &pb.Trigger{
			Id:             "trg-disabled-sealed",
			OrganizationId: cloudOrg,
			RepoOriginUrl:  cloudOrigin,
			ManagedBy:      marker,
			IsEnabled:      false,
			TriggerType:    "github",
			SealedBody:     &pb.SealedBody{SealedType: "bossanova.v1.Trigger", Ciphertext: []byte("opaque")},
		}
		cfg := &Config{
			Version: SchemaVersion,
			Project: "widget",
			Repo:    Repo{OriginURL: cloudOrigin},
			Cloud:   &Cloud{Triggers: []Trigger{desired}},
		}
		p1 := PlanCloud(cfg, &CloudState{Org: cloudOrg, Triggers: []*pb.Trigger{disabledSealed}}, CloudOptions{Org: cloudOrg, CanMintSecrets: true, Prune: true})
		if !p1.Blocked() || p1.HasWrites() || len(p1.Changes) != 1 || p1.Changes[0].Reason != ReasonTriggersUnreadable {
			t.Fatalf("disabled sealed trigger = %+v, want skip/%s", p1.Changes, ReasonTriggersUnreadable)
		}
		p2 := PlanCloud(cfg, &CloudState{Org: cloudOrg, Triggers: []*pb.Trigger{migratedOwn}}, CloudOptions{Org: cloudOrg, NoLocalDaemon: true, Prune: true})
		if !p2.Blocked() || p2.HasWrites() || len(p2.Changes) != 1 || p2.Changes[0].Reason != ReasonTriggersUnreadable {
			t.Fatalf("hosted gateway disabled nameless trigger = %+v, want skip/%s", p2.Changes, ReasonTriggersUnreadable)
		}
	})
}
