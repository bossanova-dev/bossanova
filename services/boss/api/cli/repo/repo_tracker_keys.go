package repo

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/recurser/boss/internal/adapter/cloudrpc"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/trackerkey"
)

const (
	trackerKeyStdinFlag = "tracker-key-stdin"
	clearTrackerKeyFlag = "clear-tracker-key"

	maxTrackerKeyInput = 64 * 1024
)

// addTrackerKeyFlags registers the flags that store and remove named tracker
// keys. The value has no flag of its own: an argument would show in the
// process list and the shell history.
func addTrackerKeyFlags(update *cobra.Command) {
	update.Flags().String(trackerKeyStdinFlag, "", "Store the Linear API key read from stdin under this environment variable name, such as ISSUES_LINEAR_API_KEY; sessions and gates of the repository receive it")
	update.Flags().StringArray(clearTrackerKeyFlag, nil, "Remove the stored Linear API key of this name (repeatable)")
}

func setTrackerKeyFlags(cmd *cobra.Command, req *pb.UpdateRepoRequest) (bool, error) {
	cleared, _ := cmd.Flags().GetStringArray(clearTrackerKeyFlag)
	for _, name := range cleared {
		if err := trackerkey.ValidateName(name); err != nil {
			return false, fmt.Errorf("--%s: %w", clearTrackerKeyFlag, err)
		}
		req.TrackerKeyUpdates = append(req.TrackerKeyUpdates, &pb.TrackerKeyUpdate{
			Name: name, Key: &pb.SecretUpdate{Action: pb.SecretAction_SECRET_ACTION_CLEAR},
		})
	}
	if !cmd.Flags().Changed(trackerKeyStdinFlag) {
		return len(cleared) > 0, nil
	}
	name, _ := cmd.Flags().GetString(trackerKeyStdinFlag)
	if err := trackerkey.ValidateName(name); err != nil {
		return false, fmt.Errorf("--%s: %w", trackerKeyStdinFlag, err)
	}
	if slices.Contains(cleared, name) {
		return false, fmt.Errorf("cannot use both --%s and --%s for %s", trackerKeyStdinFlag, clearTrackerKeyFlag, name)
	}
	value, err := readTrackerKey(cmd.InOrStdin())
	if err != nil {
		return false, err
	}
	req.TrackerKeyUpdates = append(req.TrackerKeyUpdates, &pb.TrackerKeyUpdate{
		Name: name, Key: &pb.SecretUpdate{Action: pb.SecretAction_SECRET_ACTION_SET, Value: &value},
	})
	return true, nil
}

func readTrackerKey(in io.Reader) (string, error) {
	b, err := io.ReadAll(io.LimitReader(in, maxTrackerKeyInput+1))
	if err != nil || len(b) > maxTrackerKeyInput {
		return "", errors.New("could not read the tracker key from stdin")
	}
	value := strings.TrimSpace(string(b))
	if err := trackerkey.ValidateValue(value); err != nil {
		return "", fmt.Errorf("stdin: %w", err)
	}
	return value, nil
}

// checkTrackerKeysStored reports a key the daemon did not store. A daemon older
// than named keys ignores them and still reports success.
func checkTrackerKeysStored(req *pb.UpdateRepoRequest, repo *pb.Repo) error {
	for _, u := range req.GetTrackerKeyUpdates() {
		if u.GetKey().GetAction() == pb.SecretAction_SECRET_ACTION_SET && !slices.Contains(repo.GetTrackerKeyNames(), u.GetName()) {
			return fmt.Errorf("the daemon did not store %s; if it is older than this boss, run boss daemon restart and try again", u.GetName())
		}
	}
	return nil
}

func trackerKeyNames(c Client, r *pb.Repo) []string {
	if _, remote := c.(*cloudrpc.RemoteClient); remote {
		return nil
	}
	return append([]string{}, r.GetTrackerKeyNames()...)
}

func printTrackerKeyNames(w io.Writer, c Client, r *pb.Repo) {
	names := trackerKeyNames(c, r)
	if names == nil {
		return
	}
	text := "none"
	if len(names) > 0 {
		text = strings.Join(names, ", ")
	}
	_, _ = fmt.Fprintf(w, "  Named tracker keys:     %s\n", text)
}
