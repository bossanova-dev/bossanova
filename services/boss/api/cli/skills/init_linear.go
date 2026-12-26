package skills

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/recurser/boss/internal/adapter/linearadmin"
	"github.com/recurser/bossalib/linearurl"
	"github.com/spf13/cobra"
)

type (
	linearTeam     = linearadmin.Team
	linearViewer   = linearadmin.Viewer
	linearState    = linearadmin.State
	linearLabel    = linearadmin.Label
	linearAdmin    = linearadmin.Admin
	linearAPIError = linearadmin.APIError
)

// linearErrorClass is the class of err when it is a linearAPIError, else fallback.
func linearErrorClass(err error, fallback string) string {
	return linearadmin.ErrorClass(err, fallback)
}

// newLinearAdmin builds the production client for one candidate key; a blank
// key yields nil, meaning "no Linear access", never an error. The endpoint
// comes from LINEAR_API_ENDPOINT only, never from a repo file.
func newLinearAdmin(key string) linearAdmin {
	if strings.TrimSpace(key) == "" {
		return nil
	}
	if endpoint := strings.TrimSpace(os.Getenv(linearurl.EnvVar)); endpoint != "" {
		return linearadmin.NewWithEndpoint(endpoint, key, nil)
	}
	return linearadmin.New(key)
}

func requireLinearEndpoint(dir string) error {
	if dir == "" {
		dir = "."
	}
	if strings.TrimSpace(os.Getenv(linearurl.EnvVar)) != "" {
		return nil
	}
	for _, root := range linearConfigDirs(dir) {
		if linearurl.Read(root).Declared {
			return fmt.Errorf("%s declares trackerConfig.linear.apiUrl: set %s to that URL and re-run; nothing was written", filepath.Join(root, ConfigFilename), linearurl.EnvVar)
		}
	}
	return nil
}

// linearConfigDirs is dir, its enclosing checkout and the main checkout a
// registration is matched against; outside git, dir alone.
func linearConfigDirs(dir string) []string {
	dirs := []string{dir}
	if top, err := checkoutGitOutput(dir, "rev-parse", "--show-toplevel"); err == nil {
		dirs = append(dirs, top)
	}
	if main, err := MainCheckout(context.Background(), dir); err == nil {
		dirs = append(dirs, main)
	}
	return dirs
}

// linearAdminFromEnv builds the client from ambient LINEAR_API_KEY, exactly as
// boss init's team listing always has.
func (g *Group) linearAdminFromEnv(getenv func(string) string) linearAdmin {
	return g.initNewLinearAdmin(getenv("LINEAR_API_KEY"))
}

func (g *Group) requireFlagLinearEndpoint(c *cobra.Command, tracker, dir string) error {
	if tracker != "linear" || (g.InitIsTerminal() && !c.Flags().Changed("tracker")) {
		return nil
	}
	return requireLinearEndpoint(dir)
}

// --- boss init mapping flow -------------------------------------------------

// createMissingLabels creates each missing label at team scope, naming the
// target workspace and team before the first write. A failed create is reported
// by class and the flow continues; that role keeps the name the mapping chose
// (its default unless --label named another). It returns the labels created.
func createMissingLabels(ctx context.Context, out io.Writer, admin linearAdmin, viewer linearViewer, team linearTeam, missing []missingLabel) (map[string]linearLabel, []string) {
	created := map[string]linearLabel{}
	if len(missing) == 0 {
		return created, nil
	}
	names := make([]string, 0, len(missing))
	for _, m := range missing {
		names = append(names, m.Name)
	}
	_, _ = fmt.Fprintf(out, "Creating Linear labels in workspace %q, team %s: %s\n", viewer.Organization, teamDisplay(team), strings.Join(names, ", "))
	outcomes := linearadmin.CreateMissing(ctx, admin, team.ID, names)
	var warnings []string
	for i, outcome := range outcomes {
		m := missing[i]
		if outcome.Label == nil {
			warnings = append(warnings, fmt.Sprintf("could not create label %q for role %s (%s); the role keeps %q",
				m.Name, m.Role, outcome.Class, m.Name))
			continue
		}
		_, _ = fmt.Fprintf(out, "  created %s\n", outcome.Label.Name)
		created[m.Role] = *outcome.Label
	}
	return created, warnings
}

// runLinearMapping resolves the role mapping for one team through admin and
// returns explicit widened with every non-default state and label name. Every
// error is class-only or names Linear state names; the caller writes nothing
// when one is returned.
func runLinearMapping(ctx context.Context, out io.Writer, admin linearAdmin, team linearTeam, explicit linearOverrides, createLabels bool, steps *initAppliedSteps) (linearOverrides, error) {
	viewer, err := admin.Viewer(ctx)
	if err != nil {
		return explicit, err
	}
	_, _ = fmt.Fprintf(out, "Linear key belongs to %s in workspace %q\n", viewerDisplay(viewer), viewer.Organization)
	if viewer.App {
		_, _ = fmt.Fprintf(out, "Warning: the Linear key belongs to an app/bot user; an \"only my tickets\" (assignee: me) filter resolves to that bot, not to you\n")
	}
	states, err := admin.ListStates(ctx, team.ID)
	if err != nil {
		return explicit, err
	}
	mapping, err := planLinearRoles(ctx, admin, team, states, explicit)
	if err != nil {
		return explicit, err
	}
	warnings := mapping.Warnings
	switch {
	case len(mapping.Missing) > 0 && createLabels:
		created, createWarnings := createMissingLabels(ctx, out, admin, viewer, team, mapping.Missing)
		warnings = append(warnings, createWarnings...)
		for _, m := range mapping.Missing {
			label, ok := created[m.Role]
			if !ok {
				continue
			}
			if steps != nil {
				steps.LabelsCreated = append(steps.LabelsCreated, label.Name)
			}
			if label.Name != linearLabelDefaults[m.Role] {
				mapping.Overrides.Labels[m.Role] = label.Name
			}
		}
	case len(mapping.Missing) > 0:
		names := make([]string, 0, len(mapping.Missing))
		for _, m := range mapping.Missing {
			names = append(names, m.Name+" ("+m.Role+")")
		}
		warnings = append(warnings, fmt.Sprintf("Linear labels missing from team %s: %s; re-run with --create-labels to create them", teamDisplay(team), strings.Join(names, ", ")))
	}
	for _, w := range warnings {
		_, _ = fmt.Fprintf(out, "Warning: %s\n", w)
	}
	writeRoleSummary(out, mapping.Overrides)
	return mapping.Overrides, nil
}

// writeRoleSummary names every role written as an override, or says that every
// role matched its default byte-for-byte.
func writeRoleSummary(out io.Writer, ov linearOverrides) {
	if len(ov.States)+len(ov.Labels) == 0 {
		_, _ = fmt.Fprintln(out, "Linear roles: every state and label matches its default name")
		return
	}
	_, _ = fmt.Fprintln(out, "Linear roles mapped to this team's names:")
	for _, role := range sortedOverrideKeys(ov.States) {
		_, _ = fmt.Fprintf(out, "  states.%s: %q\n", role, ov.States[role])
	}
	for _, role := range sortedOverrideKeys(ov.Labels) {
		_, _ = fmt.Fprintf(out, "  labels.%s: %q\n", role, ov.Labels[role])
	}
}

func viewerDisplay(v linearViewer) string {
	name := strings.TrimSpace(v.Name)
	if name == "" {
		name = "an unnamed user"
	}
	if v.Email != "" {
		name += " <" + v.Email + ">"
	}
	return name
}

// teamNames renders listed team names in listing order, eliding past ten.
func teamNames(teams []linearTeam, more bool) string {
	if len(teams) == 0 {
		return "none"
	}
	const shown = 10
	names := make([]string, 0, shown)
	for i, t := range teams {
		if i == shown {
			more = true
			break
		}
		names = append(names, t.Name)
	}
	out := strings.Join(names, ", ")
	if more {
		out += ", …"
	}
	return out
}

func teamDisplay(t linearTeam) string {
	if t.Key != "" {
		return t.Name + " (" + t.Key + ")"
	}
	return t.Name
}

func planLinearRoles(ctx context.Context, admin linearAdmin, team linearTeam, states []linearState, explicit linearOverrides) (linearRoleMapping, error) {
	labels, err := admin.FindLabels(ctx, team.ID, linearLabelLookupNames(explicit))
	if err != nil {
		return linearRoleMapping{}, err
	}
	return mapLinearRoles(states, labels, explicit)
}
