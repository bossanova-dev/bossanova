package org

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"

	"github.com/recurser/boss/api/cli/cliutil"
	"github.com/recurser/boss/internal/domain/rpcerr"
	"github.com/recurser/bossalib/contract/cloud/orgroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

type Client interface {
	cliutil.OrganizationLister
	ListOrganizationRosterEntries(context.Context, string) (*pb.ListOrganizationRosterEntriesResponse, error)
	ListOrganizationMemberRosters(context.Context, string) (*pb.ListOrganizationMemberRostersResponse, error)
	AppendOrganizationRosterEntry(context.Context, *pb.AppendOrganizationRosterEntryRequest) error
}

type Signer interface {
	SignOrganizationRosterEntry(context.Context, []byte) (orgroster.Record, error)
	ListRosterDevices(context.Context) (*pb.ListRosterDevicesResponse, error)
	ListOrganizationRosterPins(context.Context, string) ([][]byte, error)
	AppendOrganizationRosterPin(context.Context, string, []byte) error
}

type group struct {
	cloud  cliutil.ClientFactory[Client]
	signer cliutil.ClientFactory[Signer]
}

func New(cloud cliutil.ClientFactory[Client], signer cliutil.ClientFactory[Signer]) *cobra.Command {
	g := &group{cloud: cloud, signer: signer}
	root := &cobra.Command{Use: "org", Short: "Manage organization trust"}
	roster := &cobra.Command{Use: "roster", Short: "Manage the signed organization member roster"}
	roster.PersistentFlags().String("org", "", "Organization ID (defaults to your sole organization)")
	list := &cobra.Command{Use: "list", Short: "Verify and list members, roles and roster fingerprints", Args: cobra.NoArgs, RunE: terminalSafe(g.list)}
	found := &cobra.Command{Use: "found", Short: "Found the roster with this daemon's owner as first admin", Args: cobra.NoArgs, RunE: terminalSafe(g.write)}
	add := &cobra.Command{Use: "add <user>", Short: "Add a member after comparing their root device fingerprint", Args: cobra.ExactArgs(1), RunE: terminalSafe(g.write)}
	add.Flags().String("fingerprint", "", "Member's root device fingerprint, read on their trusted device")
	add.Flags().String("role", "member", "Role: admin or member")
	role := &cobra.Command{Use: "role <user> <admin|member>", Short: "Change an active member's role", Args: cobra.ExactArgs(2), RunE: terminalSafe(g.write)}
	remove := &cobra.Command{Use: "remove <user>", Short: "Remove a member from the signed roster", Args: cobra.ExactArgs(1), RunE: terminalSafe(g.write)}
	trust := &cobra.Command{Use: "trust", Short: "Trust a roster head obtained from an existing admin", Args: cobra.NoArgs, RunE: terminalSafe(g.trustHead)}
	trust.Flags().String("head", "", "Full roster head hash copied from an existing admin's trusted list output")
	roster.AddCommand(list, found, add, role, remove, trust)
	root.AddCommand(roster)
	return root
}

func (g *group) list(cmd *cobra.Command, _ []string) error {
	client, err := g.cloud(cmd)
	if err != nil {
		return err
	}
	id, err := cliutil.ResolveOrganizationID(cmd, client)
	if err != nil {
		return err
	}
	state, err := g.load(cmd, client, id)
	if err != nil {
		return err
	}
	if state.roster == nil {
		return errors.New("organization roster is not founded; run boss org roster found")
	}
	head := state.roster.Head()
	if _, err = fmt.Fprintf(cmd.OutOrStdout(), "Roster head: %d %x\n", head.Seq, head.Hash); err != nil {
		return err
	}
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
	if _, err = fmt.Fprintln(w, "USER ID\tROLE\tROSTER FINGERPRINT"); err != nil {
		return err
	}
	for _, m := range state.roster.Members() {
		fingerprint := state.fingerprints[m.UserID]
		if fingerprint == "" {
			fingerprint = "unavailable"
		}
		if _, err = fmt.Fprintf(w, "%s\t%s\t%s\n", tableText(m.UserID), tableText(string(m.Role)), fingerprint); err != nil {
			return err
		}
	}
	return w.Flush()
}

func (g *group) write(cmd *cobra.Command, args []string) error {
	client, err := g.cloud(cmd)
	if err != nil {
		return err
	}
	id, err := cliutil.ResolveOrganizationID(cmd, client)
	if err != nil {
		return err
	}
	for attempt := 0; attempt < 2; attempt++ {
		state, err := g.load(cmd, client, id)
		if err != nil {
			return err
		}
		entry, err := state.entry(cmd, args, id)
		if err != nil {
			return err
		}
		raw, err := orgroster.Encode(entry)
		if err != nil {
			return err
		}
		signer, err := g.signer(cmd)
		if err != nil {
			return err
		}
		record, err := signer.SignOrganizationRosterEntry(cmd.Context(), raw)
		if err != nil {
			return err
		}
		var pinned *orgroster.Head
		if state.roster != nil {
			head := state.roster.Head()
			pinned = &head
		}
		next, err := orgroster.Verify(id, append(append([]orgroster.Record(nil), state.records...), record), pinned, state)
		if err != nil {
			return fmt.Errorf("verify signed change: %w", err)
		}
		signed, err := orgroster.Decode(record.Entry)
		if err != nil {
			return err
		}
		if signed.OrganizationID != entry.OrganizationID || signed.Seq != entry.Seq || signed.Kind != entry.Kind {
			return errors.New("daemon returned a different roster operation")
		}
		err = client.AppendOrganizationRosterEntry(cmd.Context(), &pb.AppendOrganizationRosterEntryRequest{OrganizationId: id, ExpectedPrevHash: entry.PrevHash, Entry: record.Entry, Signature: record.Signature})
		if rpcerr.KindOf(err) == rpcerr.FailedPrecondition && attempt == 0 {
			continue
		}
		if err != nil {
			return err
		}
		state.roster = next
		state.records = append(state.records, record)
		if err = state.remember(cmd.Context()); err != nil {
			return err
		}
		_, err = fmt.Fprintf(cmd.OutOrStdout(), "Updated organization roster %s at sequence %d\n", tableText(id), signed.Seq)
		return err
	}
	return errors.New("organization roster head changed twice; retry the command")
}

func (s *snapshot) entry(cmd *cobra.Command, args []string, id string) (orgroster.Entry, error) {
	e := orgroster.Entry{OrganizationID: id, SignerUserID: "local-owner", SignerDeviceID: "local-device", CreatedAt: uint64(time.Now().Unix())}
	if s.roster != nil {
		head := s.roster.Head()
		e.Seq = head.Seq + 1
		e.PrevHash = head.Hash[:]
	}
	if cmd.Name() == "found" {
		if s.roster != nil {
			return e, errors.New("organization roster already founded")
		}
		e.Kind = orgroster.KindFound
		e.Subject = orgroster.Subject{UserID: "local-owner", Role: orgroster.RoleAdmin, RosterRoot: make([]byte, 32)}
		return e, nil
	}
	if s.roster == nil {
		return e, errors.New("organization roster is not founded; run boss org roster found")
	}
	e.Subject.UserID = args[0]
	switch cmd.Name() {
	case "add":
		fingerprint, _ := cmd.Flags().GetString("fingerprint")
		if fingerprint == "" || !strings.EqualFold(fingerprint, s.fingerprints[args[0]]) {
			return e, errors.New("member roster fingerprint does not match --fingerprint; compare the root device fingerprint on the member's trusted device")
		}
		roster := s.users[args[0]]
		if roster == nil {
			return e, errors.New("member device roster unavailable")
		}
		root := roster.GenesisHash()
		e.Subject.RosterRoot = root[:]
		role, _ := cmd.Flags().GetString("role")
		e.Subject.Role = orgroster.Role(role)
		e.Kind = orgroster.KindAddMember
	case "role":
		e.Kind = orgroster.KindSetRole
		e.Subject.Role = orgroster.Role(args[1])
	case "remove":
		e.Kind = orgroster.KindRemoveMember
	}
	return e, nil
}

func tableText(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			return ' '
		}
		return r
	}, value)
}

// terminalSafe keeps cloud-supplied text in a command's error from steering
// the terminal: control and format characters become spaces, so a forged
// carriage return or escape sequence cannot redraw an earlier line.
func terminalSafe(run func(*cobra.Command, []string) error) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		if err := run(cmd, args); err != nil {
			return terminalError{err: err}
		}
		return nil
	}
}

type terminalError struct{ err error }

func (e terminalError) Error() string { return tableText(e.err.Error()) }
func (e terminalError) Unwrap() error { return e.err }
