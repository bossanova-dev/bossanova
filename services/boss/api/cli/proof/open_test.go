package proof

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/recurser/boss/internal/domain/rpcerr"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

const keyedPage = "https://app.example/review/acme/widgets/7?head=bbbb#k=daemon-key"

type pageLinkDaemon struct {
	checkout string
	links    map[int32]string
	asked    []int32
}

func (f *pageLinkDaemon) ResolveContext(_ context.Context, dir string) (*pb.ResolveContextResponse, error) {
	if dir != f.checkout {
		return &pb.ResolveContextResponse{}, nil
	}
	return &pb.ResolveContextResponse{Repo: &pb.Repo{Id: "repo-1"}}, nil
}

func (f *pageLinkDaemon) GetProofPageLink(_ context.Context, repoID string, prNumber int32) (*pb.GetProofPageLinkResponse, error) {
	f.asked = append(f.asked, prNumber)
	page, ok := f.links[prNumber]
	if repoID != "repo-1" || !ok {
		return nil, rpcerr.New(rpcerr.NotFound, errors.New("this daemon has published no hosted review page for that pull request"))
	}
	return &pb.GetProofPageLinkResponse{PageUrl: page}, nil
}

type openHarness struct {
	daemon *pageLinkDaemon
	opened []string
	note   func(dir string, pr int) (string, error)
	notes  int
}

func (h *openHarness) group() *Group {
	return New(Options{
		PageLinkClient: func(*cobra.Command) (PageLinkClient, error) { return h.daemon, nil },
		ReadProofNote: func(_ context.Context, dir string, pr int) (string, error) {
			h.notes++
			return h.note(dir, pr)
		},
		OpenBrowser: func(url string) error { h.opened = append(h.opened, url); return nil },
	})
}

func TestProofOpen_Sessions_AC279001(t *testing.T) {
	checkout := t.TempDir()
	noNote := func(string, int) (string, error) { return "", errors.New("gh must not be called") }

	t.Run("opens the daemon's keyed page", func(t *testing.T) {
		h := &openHarness{daemon: &pageLinkDaemon{checkout: checkout, links: map[int32]string{7: keyedPage}}, note: noNote}
		out, _, err := runProof(t, h.group(), "open", "7", "--repo", checkout)
		if err != nil {
			t.Fatal(err)
		}
		if len(h.opened) != 1 || h.opened[0] != keyedPage || h.notes != 0 || !strings.Contains(out, "PR #7") {
			t.Fatalf("opened %v, notes read %d, out %q", h.opened, h.notes, out)
		}
	})
	t.Run("--print prints the keyed URL and opens nothing", func(t *testing.T) {
		h := &openHarness{daemon: &pageLinkDaemon{checkout: checkout, links: map[int32]string{7: keyedPage}}, note: noNote}
		out, _, err := runProof(t, h.group(), "open", "7", "--repo", checkout, "--print")
		if err != nil || out != keyedPage+"\n" || len(h.opened) != 0 {
			t.Fatalf("out %q, err %v, opened %v", out, err, h.opened)
		}
	})
	t.Run("a page another machine published comes from the proof note, and says so", func(t *testing.T) {
		const notePage = "https://app.example/review/acme/widgets/8?head=cccc#k=note-key"
		var noteDir string
		h := &openHarness{daemon: &pageLinkDaemon{checkout: checkout}, note: func(dir string, pr int) (string, error) {
			noteDir = dir
			if pr != 8 {
				return "", errors.New("wrong PR")
			}
			return notePage, nil
		}}
		out, errOut, err := runProof(t, h.group(), "open", "8", "--repo", checkout, "--print")
		if err != nil || out != notePage+"\n" || noteDir != checkout {
			t.Fatalf("out %q, err %v, note read in %q", out, err, noteDir)
		}
		if !strings.Contains(errOut, "This machine did not publish the review page") || !strings.Contains(errOut, "proof note") {
			t.Fatalf("fallback not announced: %q", errOut)
		}
	})
	t.Run("no daemon link and no proof note is an error naming both", func(t *testing.T) {
		h := &openHarness{daemon: &pageLinkDaemon{checkout: checkout}, note: func(string, int) (string, error) { return "", errNoProofNote }}
		_, _, err := runProof(t, h.group(), "open", "9", "--repo", checkout)
		if err == nil || !strings.Contains(err.Error(), "published no hosted review page") || !strings.Contains(err.Error(), "no proof note") || len(h.opened) != 0 {
			t.Fatalf("err = %v, opened %v", err, h.opened)
		}
	})
	t.Run("a non-number PR is refused before any lookup", func(t *testing.T) {
		h := &openHarness{daemon: &pageLinkDaemon{checkout: checkout}, note: noNote}
		if _, _, err := runProof(t, h.group(), "open", "abc"); err == nil || len(h.daemon.asked) != 0 {
			t.Fatalf("err = %v, asked %v", err, h.daemon.asked)
		}
	})
}

func TestNewestProofPage(t *testing.T) {
	older := "Proof\n<!-- boss-proof:{\"schema\":\"boss-proof/1\",\"page\":\"https://app.example/review/a/b/1?head=aaaa#k=old\"} -->"
	newer := "Proof\n<!-- boss-proof:{\"schema\":\"boss-proof/1\",\"page\":\"https://app.example/review/a/b/1?head=bbbb#k=new\"} -->"
	for _, tc := range []struct {
		name   string
		bodies []string
		want   string
		ok     bool
	}{
		{"newest comment wins", []string{older, "unrelated", newer}, "https://app.example/review/a/b/1?head=bbbb#k=new", true},
		{"a null page is skipped", []string{older, "<!-- boss-proof:{\"page\":null} -->"}, "https://app.example/review/a/b/1?head=aaaa#k=old", true},
		{"a non-https page is refused", []string{"<!-- boss-proof:{\"page\":\"http://plain.example/p\"} -->"}, "", false},
		{"malformed JSON is skipped", []string{"<!-- boss-proof:{not json} -->"}, "", false},
		{"no proof line", []string{"hello"}, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := newestProofPage(tc.bodies)
			if got != tc.want || ok != tc.ok {
				t.Fatalf("newestProofPage = %q, %v; want %q, %v", got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestTrustedProofPageIgnoresUntrustedAuthors(t *testing.T) {
	view := `{"comments":[
		{"author":{"login":"dave"},"authorAssociation":"OWNER","body":"<!-- boss-proof:{\"page\":\"https://app.example/review/a/b/1?head=aaaa#k=real\"} -->"},
		{"author":{"login":"drive-by"},"authorAssociation":"NONE","body":"<!-- boss-proof:{\"page\":\"https://phish.example/p#k=fake\"} -->"},
		{"author":{"login":"newcomer"},"authorAssociation":"FIRST_TIME_CONTRIBUTOR","body":"<!-- boss-proof:{\"page\":\"https://phish.example/q\"} -->"}
	]}`
	got, err := trustedProofPage([]byte(view), 1)
	if err != nil || got != "https://app.example/review/a/b/1?head=aaaa#k=real" {
		t.Fatalf("trustedProofPage = %q, %v; want the owner's page", got, err)
	}

	onlyUntrusted := `{"comments":[{"author":{"login":"drive-by"},"authorAssociation":"CONTRIBUTOR","body":"<!-- boss-proof:{\"page\":\"https://phish.example/p\"} -->"}]}`
	if got, err := trustedProofPage([]byte(onlyUntrusted), 1); !errors.Is(err, errNoProofNote) {
		t.Fatalf("trustedProofPage = %q, %v; want errNoProofNote", got, err)
	}
}
