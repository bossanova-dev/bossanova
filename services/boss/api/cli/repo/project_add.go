package repo

import (
	"context"
	"fmt"
	"os/exec"
	"strings"

	"github.com/recurser/boss/api/cli/skills"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/projectconfig"
	"github.com/spf13/cobra"
)

// AddPreview is a committed project file's plan against a just-added repo.
type AddPreview struct {
	Found             bool
	Source            string
	Text              string
	HasWrites         bool
	NeedsConfirmation bool
}

// AddApplier previews and applies a repository's committed .boss-project.json
// after registration, without pruning or creating a second registration.
type AddApplier struct {
	group *Group
	cmd   *cobra.Command
}

func (g *Group) NewAddApplier(cmd *cobra.Command) *AddApplier {
	return &AddApplier{group: g, cmd: cmd}
}

type addPlan struct {
	checkout string
	run      *projectRun
	preview  AddPreview
}

// Preview reads the committed project file from the repo's default branch and
// returns the filtered local plan without writing anything.
func (a *AddApplier) Preview(ctx context.Context, localPath, defaultBranch string) (AddPreview, error) {
	planned, err := a.planAdd(ctx, localPath, defaultBranch)
	if err != nil {
		return AddPreview{}, err
	}
	return planned.preview, nil
}

// Apply re-plans the committed project file against the local daemon, verifies
// the plan matches shown.Text, drops confirmation-needing writes when confirmed
// is false, and applies the remaining local writes.
func (a *AddApplier) Apply(ctx context.Context, localPath, defaultBranch string, shown AddPreview, confirmed bool) (string, error) {
	planned, err := a.planAdd(ctx, localPath, defaultBranch)
	if err != nil {
		return "", err
	}
	if !planned.preview.Found {
		if shown.Found {
			return "", fmt.Errorf("the plan changed since it was shown; run `boss project apply` in %s", planned.checkout)
		}
		return "", nil
	}
	if planned.preview.Text != shown.Text {
		return "", fmt.Errorf("the plan changed since it was shown; run `boss project apply` in %s", planned.run.proj.checkout)
	}
	plan := planned.run.plan
	if !confirmed {
		plan = plan.WithoutConfirmation("not confirmed when the repo was added; run boss project apply to apply it")
	}
	res, err := projectconfig.ApplyLocal(ctx, planned.run.c, plan)
	return res.Text(), err
}

func (a *AddApplier) planAdd(ctx context.Context, localPath, defaultBranch string) (*addPlan, error) {
	env := a.group.newProjectApplyEnv()
	// Leave ambient BOSS_* secret resolution to explicit `boss project apply`.
	env.getenv = nil
	proj, source, top, found, err := loadCommittedProjectFile(ctx, env, localPath, defaultBranch)
	if err != nil {
		return nil, err
	}
	if !found {
		return &addPlan{checkout: top, preview: AddPreview{Found: false}}, nil
	}
	run, err := planLocalProject(ctx, a.cmd, env, proj, false)
	if err != nil {
		return nil, err
	}
	run.plan = run.plan.WithoutRepoCreate("repository registration is handled by the add flow")
	if run.state == nil || run.state.TargetCheckout != top {
		const why = "committed .boss-project.json targets a different checkout than the added repository"
		run.plan = run.plan.
			WithoutClass(projectconfig.ClassRepo, why).
			WithoutClass(projectconfig.ClassSecrets, why).
			WithoutClass(projectconfig.ClassCrons, why)
	}
	return &addPlan{
		checkout: top,
		run:      run,
		preview: AddPreview{
			Found:             true,
			Source:            source,
			Text:              run.plan.Text(),
			HasWrites:         run.plan.HasWrites(),
			NeedsConfirmation: run.plan.NeedsConfirmation(),
		},
	}, nil
}

func loadCommittedProjectFile(ctx context.Context, env projectApplyEnv, localPath, defaultBranch string) (proj *loadedProject, source, checkout string, found bool, err error) {
	top, err := skills.MainCheckout(ctx, localPath)
	if err != nil {
		return nil, "", "", false, err
	}
	cronEnv := env.cronEnv()
	readRef := cronEnv.ReadRef
	if readRef == nil {
		readRef = skills.DefaultCronEnv().ReadRef
	}
	defaultBranchFn := cronEnv.DefaultBranch
	if defaultBranchFn == nil {
		defaultBranchFn = skills.DefaultCronEnv().DefaultBranch
	}

	branch := strings.TrimSpace(defaultBranch)
	if branch == "" {
		branch = strings.TrimSpace(defaultBranchFn(ctx, top, &pb.Repo{}))
	}

	tryBranch := func(b string) (data []byte, ref string, ok, refExists bool) {
		if b == "" {
			return nil, "", false, false
		}
		for _, candidate := range []string{"origin/" + b, b} {
			d, exists, rerr := readRef(ctx, top, candidate, projectconfig.FileName)
			if rerr != nil {
				continue
			}
			return d, candidate, exists, true
		}
		return nil, "", false, false
	}

	data, ref, ok, refExists := tryBranch(branch)
	if !refExists {
		if headBranch := gitOriginHeadBranch(ctx, top); headBranch != "" && headBranch != branch {
			data, ref, ok, refExists = tryBranch(headBranch)
		}
	}
	if !refExists || !ok {
		return nil, "", top, false, nil
	}
	source = ref + ":" + projectconfig.FileName
	proj, err = decodeProjectFile(data, source, top)
	if err != nil {
		return nil, source, top, true, err
	}
	return proj, source, top, true, nil
}

func gitOriginHeadBranch(ctx context.Context, dir string) string {
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "symbolic-ref", "--short", "refs/remotes/origin/HEAD").Output()
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.TrimSpace(string(out)), "origin/")
}
