package attention

import (
	"strings"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// askLabels are the four kinds of ask by the word every surface shows. The web
// keeps the same table in lib/web-helpers/src/askKinds.ts, and both are held to
// testdata/ask_table.json.
var askLabels = map[pb.AttentionKind]string{
	pb.AttentionKind_ATTENTION_KIND_QUESTION: "Question",
	pb.AttentionKind_ATTENTION_KIND_FIX:      "Fix",
	pb.AttentionKind_ATTENTION_KIND_REVIEW:   "Review",
	pb.AttentionKind_ATTENTION_KIND_MERGE:    "Merge",
}

// AskLabel is the word a Needs you item of this kind is labelled with, or ""
// for a kind that asks nothing of a person.
func AskLabel(kind pb.AttentionKind) string {
	return askLabels[kind]
}

// AskReason is the line naming what an ask is about: the attention's sentence,
// else its status detail, on one line. It is "" for a kind that asks nothing.
func AskReason(a *pb.SessionAttention) string {
	if AskLabel(a.GetKind()) == "" {
		return ""
	}
	if reason := strings.Join(strings.Fields(a.GetSentence()), " "); reason != "" {
		return reason
	}
	return strings.Join(strings.Fields(a.GetStatusDetail()), " ")
}
