package server

import (
	"slices"
	"strings"

	"github.com/recurser/bossalib/attention"
)

// hydrateAttentionEvidence supplies only current-head proof and legacy media.
// local is this daemon's own page for head (localHeadPage), served when the
// head's record names none.
func (s *Server) hydrateAttentionEvidence(sessionID, head, local string, in *attention.Input) {
	if head == "" {
		return
	}
	if local != "" {
		in.Proof = &attention.Proof{URL: local}
	}
	if s.evidence == nil {
		return
	}
	if proof, ok := s.evidence.Proof(sessionID, head); ok && strings.EqualFold(proof.Head, head) {
		if proof.Page == "" {
			proof.Page = local
		}
		in.Proof = &attention.Proof{URL: proof.Page, Level: proof.Level, Asks: slices.Clone(proof.Asks), LoweredBy: slices.Clone(proof.LoweredBy)}
		for _, media := range proof.Media {
			if media.Kind == "video" && media.URL != "" {
				in.Evidence = &attention.Evidence{URL: media.URL, VideoDuration: media.Duration}
				break
			}
		}
	}
	if entry, ok := s.evidence.Entry(sessionID); ok && strings.EqualFold(entry.Summary.Head, head) {
		summary := entry.Summary
		in.Evidence = &attention.Evidence{URL: summary.VideoURL, VideoDuration: summary.VideoDuration, Proven: summary.Proven, Total: summary.Total}
	}
}
