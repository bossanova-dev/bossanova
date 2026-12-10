// Package notesearch filters opened organization notes locally by literal body
// substring and normalized tags, and walks server pages when a body search
// term is supplied.
package notesearch

import (
	"context"
	"errors"
	"fmt"
	"strings"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/notetag"
	"google.golang.org/protobuf/proto"
)

// MaxPageSize is the largest page size bosso accepts for ListOrganizationNotes.
// Local body search uses it on every page fetch while walking the full set.
const MaxPageSize int32 = 200

// ErrRepeatedPageToken is returned by List when a backend returns a non-empty
// next_page_token that was already requested during the same search walk.
var ErrRepeatedPageToken = errors.New("notesearch: repeated page token")

// PageFetcher fetches one page of opened organization notes from a backend.
type PageFetcher func(ctx context.Context, req *pb.ListOrganizationNotesRequest) (*pb.ListOrganizationNotesResponse, error)

// TagHashes normalizes query tags and derives the keyed HMAC-SHA256 tag hashes
// sent to bosso in ListOrganizationNotesRequest.Tags.
func TagHashes(key []byte, tags []string) ([]string, error) {
	return notetag.HashFilter(key, tags)
}

// Matches reports whether note matches search and tags. Search is a
// case-insensitive literal substring of note.GetBody() (SQL wildcards such as
// %, _, and \ are matched literally; a blank search after trimming imposes no
// body restriction). Tags match as ANY (OR) after normalization through
// notetag.NormalizeFilter; an empty or blank-only tag list imposes no tag
// restriction.
func Matches(note *pb.OrganizationNote, search string, tags []string) (bool, error) {
	normalizedTags, err := notetag.NormalizeFilter(tags)
	if err != nil {
		return false, err
	}
	lowerSearch := strings.ToLower(strings.TrimSpace(search))
	return matchesNormalized(note, lowerSearch, buildTagSet(normalizedTags)), nil
}

// Filter returns the subset of opened notes that match search and tags,
// preserving input order and returning a non-nil empty slice when nothing
// matches.
func Filter(notes []*pb.OrganizationNote, search string, tags []string) ([]*pb.OrganizationNote, error) {
	normalizedTags, err := notetag.NormalizeFilter(tags)
	if err != nil {
		return nil, err
	}
	lowerSearch := strings.ToLower(strings.TrimSpace(search))
	return filterNormalized(notes, lowerSearch, buildTagSet(normalizedTags)), nil
}

// List lists organization notes through fetch while keeping body search local.
// It clones req and always clears req.Search before calling fetch.
//
// When search is blank after trimming, List calls fetch once, preserves the
// server's next_page_token unchanged, and filters the returned page locally by
// tags when any non-blank tags are given.
//
// When search is non-blank, List walks every page starting from req.PageToken
// with PageSize set to MaxPageSize until NextPageToken is empty, filtering
// every page locally and returning all matches with an empty NextPageToken.
func List(
	ctx context.Context,
	req *pb.ListOrganizationNotesRequest,
	search string,
	tags []string,
	fetch PageFetcher,
) (*pb.ListOrganizationNotesResponse, error) {
	if fetch == nil {
		return nil, errors.New("notesearch: page fetcher must not be nil")
	}
	normalizedTags, err := notetag.NormalizeFilter(tags)
	if err != nil {
		return nil, err
	}

	pageReq := proto.CloneOf(req)
	if pageReq == nil {
		pageReq = &pb.ListOrganizationNotesRequest{}
	}
	pageReq.Search = nil //nolint:staticcheck // Search runs locally on opened note bodies; never send plaintext search terms to bosso.

	trimmedSearch := strings.TrimSpace(search)
	if trimmedSearch == "" {
		resp, err := fetch(ctx, pageReq)
		if err != nil {
			return nil, err
		}
		if len(normalizedTags) == 0 {
			if resp == nil {
				return &pb.ListOrganizationNotesResponse{Notes: []*pb.OrganizationNote{}}, nil
			}
			return resp, nil
		}
		matched := filterNormalized(resp.GetNotes(), "", buildTagSet(normalizedTags))
		return &pb.ListOrganizationNotesResponse{
			Notes:         matched,
			NextPageToken: resp.GetNextPageToken(),
		}, nil
	}

	pageReq.PageSize = MaxPageSize
	lowerSearch := strings.ToLower(trimmedSearch)
	tagSet := buildTagSet(normalizedTags)
	matched := []*pb.OrganizationNote{}
	seenTokens := make(map[string]struct{})
	if pageReq.PageToken != "" {
		seenTokens[pageReq.PageToken] = struct{}{}
	}

	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		resp, err := fetch(ctx, proto.CloneOf(pageReq))
		if err != nil {
			return nil, err
		}
		for _, note := range resp.GetNotes() {
			if matchesNormalized(note, lowerSearch, tagSet) {
				matched = append(matched, note)
			}
		}
		nextToken := resp.GetNextPageToken()
		if nextToken == "" {
			return &pb.ListOrganizationNotesResponse{
				Notes:         matched,
				NextPageToken: "",
			}, nil
		}
		if _, dup := seenTokens[nextToken]; dup {
			return nil, fmt.Errorf("%w: %q", ErrRepeatedPageToken, nextToken)
		}
		seenTokens[nextToken] = struct{}{}
		pageReq.PageToken = nextToken
	}
}

func buildTagSet(normalizedTags []string) map[string]struct{} {
	if len(normalizedTags) == 0 {
		return nil
	}
	set := make(map[string]struct{}, len(normalizedTags))
	for _, tag := range normalizedTags {
		set[tag] = struct{}{}
	}
	return set
}

func filterNormalized(notes []*pb.OrganizationNote, lowerSearch string, tagSet map[string]struct{}) []*pb.OrganizationNote {
	matched := make([]*pb.OrganizationNote, 0, len(notes))
	for _, note := range notes {
		if matchesNormalized(note, lowerSearch, tagSet) {
			matched = append(matched, note)
		}
	}
	return matched
}

func matchesNormalized(note *pb.OrganizationNote, lowerSearch string, tagSet map[string]struct{}) bool {
	if note == nil {
		return false
	}
	if lowerSearch != "" && !strings.Contains(strings.ToLower(note.GetBody()), lowerSearch) {
		return false
	}
	if len(tagSet) == 0 {
		return true
	}
	for _, raw := range note.GetTags() {
		if _, ok := tagSet[strings.ToLower(strings.TrimSpace(raw))]; ok {
			return true
		}
	}
	return false
}
