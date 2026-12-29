package server

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/mergerule"
)

// MergeRules reads and changes what may merge without a person.
type MergeRules interface {
	View(repoID string) (mergerule.View, bool)
	Change(ctx context.Context, repoID string, change mergerule.Change) error
}

// SetMergeRules is called before the server serves anything.
func (s *Server) SetMergeRules(rules MergeRules) { s.mergeRules = rules }

func (s *Server) addMergeRules(p *pb.Repo, repoID string) {
	if s.mergeRules == nil {
		return
	}
	if view, ok := s.mergeRules.View(repoID); ok {
		p.MergeRules = mergeRulesToProto(view)
		p.HasMergeRuleSuggestion = view.Suggestion != nil
	}
}

func mergeRulesToProto(view mergerule.View) *pb.MergeRules {
	out := &pb.MergeRules{AlwaysAskPaths: protoStrings(view.AlwaysAsk), ChangeSessionId: view.ChangeSessionID}
	for _, rule := range view.Rules {
		out.Rules = append(out.Rules, mergeRuleToProto(rule))
	}
	if found := view.Suggestion; found != nil {
		out.Suggestion = &pb.MergeRuleSuggestion{Id: protoString(found.Path), Name: protoString(found.Name), Paths: protoStrings([]string{found.Path})}
		for _, pr := range found.Merged {
			out.Suggestion.MergedPrs = append(out.Suggestion.MergedPrs, &pb.MergedPR{
				Number: clampInt32(pr.Number), Title: protoString(pr.Title), Url: protoString(pr.URL), MergedAt: timestamppb.New(pr.MergedAt),
			})
		}
	}
	return out
}

func mergeRuleToProto(rule domain.MergeRule) *pb.MergeRule {
	out := &pb.MergeRule{
		Id: rule.ID, Name: protoString(rule.Name), Level: protoString(rule.Level), Area: protoString(rule.Area),
		Paths: protoStrings(rule.Paths), SinceDate: protoString(rule.Since), RevertedPrNumber: clampInt32(rule.RevertedPR),
	}
	if rule.Merged != nil {
		out.MergedCount = new(clampInt32(*rule.Merged))
	}
	if rule.PausedAt != nil {
		out.PausedAt = timestamppb.New(*rule.PausedAt)
	}
	return out
}

func protoStrings(values []string) []string {
	out := make([]string, len(values))
	for i, value := range values {
		out[i] = protoString(value)
	}
	return out
}

var mergeRuleChanges = map[pb.MergeRuleChangeKind]mergerule.Kind{
	pb.MergeRuleChangeKind_MERGE_RULE_CHANGE_KIND_ACCEPT:     mergerule.Accept,
	pb.MergeRuleChangeKind_MERGE_RULE_CHANGE_KIND_DISMISS:    mergerule.Dismiss,
	pb.MergeRuleChangeKind_MERGE_RULE_CHANGE_KIND_REMOVE:     mergerule.Remove,
	pb.MergeRuleChangeKind_MERGE_RULE_CHANGE_KIND_RESUME:     mergerule.Resume,
	pb.MergeRuleChangeKind_MERGE_RULE_CHANGE_KIND_ALWAYS_ASK: mergerule.AlwaysAsk,
}

// changeMergeRules passes the person's change on; nil is an update without one.
func (s *Server) changeMergeRules(ctx context.Context, repoID string, change *pb.MergeRuleChange) error {
	if change == nil {
		return nil
	}
	if s.mergeRules == nil {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("merge rules cannot be changed here"))
	}
	err := s.mergeRules.Change(ctx, repoID, mergerule.Change{
		Kind: mergeRuleChanges[change.GetKind()], ID: change.GetId(), Paths: change.GetAlwaysAskPaths(),
	})
	switch {
	case err == nil:
		return nil
	case errors.Is(err, mergerule.ErrInvalid):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, mergerule.ErrNotFound), errors.Is(err, mergerule.ErrChanging):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	default:
		return connect.NewError(connect.CodeInternal, err)
	}
}
