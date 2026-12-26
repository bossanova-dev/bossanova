package repo

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/recurser/boss/internal/adapter/cloudrpc"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/repomark"
)

const (
	markColorFlag = "mark-color"
	markIconFlag  = "mark-icon"
)

// addRepoMarkFlags registers the flags that choose a repository's mark, with
// the accepted names in their help.
func addRepoMarkFlags(update *cobra.Command) {
	update.Flags().String(markColorFlag, "", "Set the color shown before the repository's name: "+strings.Join(repomark.Colors(), ", ")+" (empty string for the default)")
	update.Flags().String(markIconFlag, "", "Set the icon shown before the repository's name: "+strings.Join(repomark.Icons(), ", ")+" (empty string for the default)")
}

// setRepoMarkFlags copies the mark flags that were passed onto req and reports
// whether any was.
func setRepoMarkFlags(cmd *cobra.Command, req *pb.UpdateRepoRequest) (bool, error) {
	changed := false
	for _, half := range []struct {
		flag  string
		known []string
		is    func(string) bool
		dst   **string
	}{
		{markColorFlag, repomark.Colors(), repomark.IsColor, &req.MarkColor},
		{markIconFlag, repomark.Icons(), repomark.IsIcon, &req.MarkIcon},
	} {
		if !cmd.Flags().Changed(half.flag) {
			continue
		}
		v, _ := cmd.Flags().GetString(half.flag)
		if v != "" && !half.is(v) {
			return false, fmt.Errorf("invalid --%s %q (use %s, or an empty string for the default)", half.flag, v, strings.Join(half.known, ", "))
		}
		*half.dst = &v
		changed = true
	}
	return changed, nil
}

// repoMarkText names a repository's mark for display.
func repoMarkText(c Client, r *pb.Repo) string {
	// The cloud does not return a repository's origin, so a cloud caller cannot
	// derive the default mark and only names what was chosen.
	if _, remote := c.(*cloudrpc.RemoteClient); remote {
		return cmp.Or(r.GetMarkColor(), "default color") + ", " + cmp.Or(r.GetMarkIcon(), "default icon")
	}
	mark := repomark.Resolve(r.GetOriginUrl(), r.GetDisplayName(), r.GetMarkColor(), r.GetMarkIcon())
	text := mark.Color + " " + mark.Icon
	if r.GetMarkColor() == "" && r.GetMarkIcon() == "" {
		text += " (default)"
	}
	return text
}
