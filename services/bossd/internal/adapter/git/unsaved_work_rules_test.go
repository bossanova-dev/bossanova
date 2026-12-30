package git

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/rs/zerolog"

	"github.com/recurser/bossd/internal/adapter/setupscript"
	"github.com/recurser/bossd/internal/domain"
)

type unsavedCase struct {
	name    string
	arrange func(t *testing.T, q *domain.UnsavedWorkQuery)
	// lost is the first file that exists nowhere else, "" for none. When git
	// ignores it, a removal deletes it and only a move takes it along.
	lost string
}

func runUnsavedCases(t *testing.T, cases []unsavedCase) {
	t.Helper()
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			q := unsavedFixture(t)
			tt.arrange(t, &q)
			got, err := FindUnsavedWork(context.Background(), q)
			if err != nil {
				t.Fatalf("FindUnsavedWork: %v", err)
			}
			ignored := tt.lost != "" && isIgnored(q.WorktreePath, tt.lost)
			want := domain.UnsavedWork{}
			if tt.lost != "" && !ignored {
				want = domain.UnsavedWork{Kind: domain.UnsavedFiles, Path: tt.lost}
			}
			if got != want {
				t.Fatalf("FindUnsavedWork = %+v, want %+v", got, want)
			}
			moved, err := ignoredWork(context.Background(), q)
			if err != nil {
				t.Fatalf("ignoredWork: %v", err)
			}
			first := ""
			if len(moved) > 0 {
				first = moved[0]
			}
			wantMoved := ""
			if ignored {
				wantMoved = tt.lost
			}
			if first != wantMoved {
				t.Fatalf("ignoredWork = %q, want first %q", moved, wantMoved)
			}
		})
	}
}

// isIgnored reports whether git ignores path in the worktree.
func isIgnored(worktree, path string) bool {
	return exec.CommandContext(context.Background(), "git", "-C", worktree, "check-ignore", "-q", path).Run() == nil
}

// writeScript writes a legacy shell string the way setup and serve do.
func writeScript(t *testing.T, q *domain.UnsavedWorkQuery, name, script string) {
	t.Helper()
	spec, err := setupscript.Parse(script)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := spec.BuildArgv(setupscript.ExecuteOpts{WorktreePath: q.WorktreePath}, name); err != nil {
		t.Fatal(err)
	}
}

func TestFindUnsavedWorkAllowsWhatBossdWrote_Sessions_AC306324(t *testing.T) {
	// bossd excludes .boss/ before it writes there.
	written := func(name, script string) func(*testing.T, *domain.UnsavedWorkQuery) {
		return func(t *testing.T, q *domain.UnsavedWorkQuery) {
			ignore(t, q, ".boss/")
			writeScript(t, q, name, script)
		}
	}
	then := func(first func(*testing.T, *domain.UnsavedWorkQuery), name, content string) func(*testing.T, *domain.UnsavedWorkQuery) {
		return func(t *testing.T, q *domain.UnsavedWorkQuery) {
			first(t, q)
			writeFixture(t, q.WorktreePath, name, content)
		}
	}
	runUnsavedCases(t, []unsavedCase{
		{"setup script", written("setup.sh", "make deps"), ""},
		{"serve script", written("serve.sh", "make serve"), ""},
		{"edited setup script", then(written("setup.sh", "make deps"), ".boss/setup.sh", "#!/bin/sh\nmine\n"), ".boss/setup.sh"},
		{"edited serve script", then(written("serve.sh", "make serve"), ".boss/serve.sh", "#!/bin/sh\nmine\n"), ".boss/serve.sh"},
		{"setting changed after the write", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			written("setup.sh", "make deps")(t, q)
			q.SetupScript = "make everything"
		}, ""},
		{"written before there was a record", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			ignore(t, q, ".boss/")
			q.SetupScript, q.ServeScript = "make deps", "#!/bin/bash\nmake serve\n"
			writeFixture(t, q.WorktreePath, ".boss/setup.sh", "#!/bin/sh\nset -e\nmake deps")
			writeFixture(t, q.WorktreePath, ".boss/serve.sh", "#!/bin/bash\nmake serve\n")
		}, ""},
		{"no record and not the setting", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			ignore(t, q, ".boss/")
			q.SetupScript = "make deps"
			writeFixture(t, q.WorktreePath, ".boss/setup.sh", "#!/bin/sh\nset -e\nmake deps extra")
		}, ".boss/setup.sh"},
		{"a new writer through the managed directory", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			ignore(t, q, ".boss/")
			writeManaged(t, q.WorktreePath, "new-writer.sh", "made by bossd")
		}, ""},
		{"a new writer's file, edited", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			ignore(t, q, ".boss/")
			writeManaged(t, q.WorktreePath, "new-writer.sh", "made by bossd")
			writeFixture(t, q.WorktreePath, ".boss/new-writer.sh", "made by me")
		}, ".boss/new-writer.sh"},
		{"a hand-written note beside the scripts", then(written("setup.sh", "make deps"), ".boss/notes.md", "mine\n"), ".boss/notes.md"},
		{"claude's hook config and its temp file", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			writeFixture(t, q.WorktreePath, ".claude/settings.local.json", "{}")
			writeFixture(t, q.WorktreePath, ".claude/.settings.local.json.tmp-K3JQ", "{}")
		}, ""},
		{"a hand-written file beside the hook config", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			writeFixture(t, q.WorktreePath, ".claude/settings.local.json.bak", "{}")
		}, ".claude/settings.local.json.bak"},
	})
}

func writeManaged(t *testing.T, worktree, name, content string) {
	t.Helper()
	dir, err := setupscript.OpenManagedDir(worktree, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dir.Close() }()
	if err := setupscript.WriteManagedFile(dir, name, []byte(content)); err != nil {
		t.Fatal(err)
	}
}

// Every writer on the create path, run for real, leaves nothing to lose. A new
// writer there that the check does not know fails this.
func TestFindUnsavedWorkAllowsAWorktreeBossdJustMade_Sessions_AC306324(t *testing.T) {
	q := unsavedFixture(t)
	setup, serve := "printf 'two\\n' > tracked.txt", "exit 0"
	result, err := NewManager(zerolog.Nop()).Create(context.Background(), CreateOpts{
		RepoPath: q.RepoPath, BaseBranch: "main", WorktreeBaseDir: t.TempDir(), RepoName: "demo",
		Title: "fresh", BranchName: "fresh", SetupScript: &setup,
	})
	if err != nil || result.SetupErr != nil {
		t.Fatalf("Create: %v, %v", err, result)
	}
	q.WorktreePath, q.Branch = result.WorktreePath, result.BranchName
	writeScript(t, &q, "serve.sh", serve)
	for _, name := range []string{".boss/setup.sh", ".boss/serve.sh", ".boss/setup-residue.json"} {
		if _, err := os.Stat(filepath.Join(q.WorktreePath, name)); err != nil {
			t.Fatalf("%s was not written: %v", name, err)
		}
	}
	if work, err := FindUnsavedWork(context.Background(), q); err != nil || work.Kind != domain.UnsavedNone {
		t.Fatalf("FindUnsavedWork = %+v, %v", work, err)
	}
}

func TestFindUnsavedWorkAllowsAnEnvFileCutFromTheMainCheckouts_Sessions_AC309009(t *testing.T) {
	env := func(name, mine string) func(*testing.T, *domain.UnsavedWorkQuery) {
		return func(t *testing.T, q *domain.UnsavedWorkQuery) {
			ignore(t, q, name)
			writeFixture(t, q.RepoPath, name, "# keys\nA=1\nexport B=two words\nC=3\n")
			writeFixture(t, q.WorktreePath, name, mine)
		}
	}
	runUnsavedCases(t, []unsavedCase{
		{"some of its lines", env(".env", "A=1\n\nC=3\n"), ""},
		{"no newline at the end", env(".env", "export B=two words"), ""},
		{"a named env file", env(".env.local", "C=3\n"), ""},
		{"a changed value", env(".env", "A=1\nC=30\n"), ".env"},
		{"an added key", env(".env", "A=1\nMINE=1\n"), ".env"},
		{"lines in another order", env(".env", "C=3\nA=1\n"), ".env"},
		{"a changed indent", env(".env", "A=1\n  C=3\n"), ".env"},
		{"an added comment", env(".env", "A=1\n# remember this\n"), ".env"},
		{"another file cut the same way", env("notes.txt", "A=1\n"), "notes.txt"},
		{"no env file in the main checkout", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			ignore(t, q, ".env")
			writeFixture(t, q.WorktreePath, ".env", "A=1\n")
		}, ".env"},
	})
}

func TestFindUnsavedWorkAllowsToolchainOutput_Sessions_AC306324(t *testing.T) {
	// One worktree holds every kind of output at once, so a name that stops
	// counting is the path reported.
	output := func(t *testing.T, q *domain.UnsavedWorkQuery) {
		for _, dir := range append([]string{"pkg.egg-info", "a/vendor/bundle", "shell-dist"}, regenerableDirs...) {
			writeFixture(t, q.WorktreePath, "services/app/"+dir+"/out.bin", "x\n")
		}
		ignore(t, q, "out.bin\n*.tsbuildinfo")
		writeFixture(t, q.WorktreePath, "services/app/tsconfig.tsbuildinfo", "{}")
	}
	cases := []unsavedCase{
		{"every toolchain's output", output, ""},
		{"a note in an ignored scratch folder beside it", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			output(t, q)
			writeFixture(t, q.WorktreePath, ".claude/scratch/notes.md", "mine\n")
		}, ".claude/scratch/notes.md"},
	}
	// marked writes an ignored directory holding a note and, optionally, the
	// file a tool leaves in what it made.
	marked := func(dir, marker, content string) func(*testing.T, *domain.UnsavedWorkQuery) {
		return func(t *testing.T, q *domain.UnsavedWorkQuery) {
			ignore(t, q, dir+"/")
			writeFixture(t, q.WorktreePath, dir+"/lib/data", "x\n")
			if marker != "" {
				writeFixture(t, q.WorktreePath, dir+"/"+marker, content)
			}
		}
	}
	signature := "Signature: 8a477f597d28d172789f06886806bc55\n# a comment\n"
	cases = append(cases,
		unsavedCase{"cache directory tag", marked("downloads", "CACHEDIR.TAG", signature), ""},
		unsavedCase{"cache directory tag with another signature", marked("downloads", "CACHEDIR.TAG", "Signature: mine\n"), "downloads/CACHEDIR.TAG"},
		unsavedCase{"python environment", marked("env", "pyvenv.cfg", "home = /usr/bin\n"), ""},
		unsavedCase{"composer vendor", marked("vendor", "composer/installed.json", "{}"), ""},
		unsavedCase{"vendor kept by hand", marked("vendor", "", ""), "vendor/lib/data"},
		unsavedCase{"nuget obj", marked("obj", "project.assets.json", "{}"), ""},
		unsavedCase{"obj kept by hand", marked("obj", "", ""), "obj/lib/data"},
		unsavedCase{"terraform data under another name", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			marked("infra/.check-tfdata", "modules/modules.json", `{"Modules":[]}`)(t, q)
			writeFixture(t, q.WorktreePath, "infra/.check-tfdata/providers/registry.terraform.io/LICENSE", "x\n")
		}, ""},
		unsavedCase{"modules kept by hand", marked("mine", "modules/modules.json", "{}"), "mine/lib/data"},
		unsavedCase{"a marker at the worktree root covers nothing", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			ignore(t, q, "pyvenv.cfg")
			writeFixture(t, q.WorktreePath, "pyvenv.cfg", "home = /usr/bin\n")
		}, "pyvenv.cfg"},
		unsavedCase{"hand-written script in an ignored bin", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			ignore(t, q, "bin/")
			writeExecutable(t, q.WorktreePath, "bin/tool", "\x7fELF\x02\x01\x01")
			writeExecutable(t, q.WorktreePath, "bin/deploy.sh", "#!/bin/sh\necho mine\n")
		}, "bin/deploy.sh"},
		unsavedCase{"a build record git does not ignore", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			writeFixture(t, q.WorktreePath, "tsconfig.tsbuildinfo", "{}")
		}, "tsconfig.tsbuildinfo"},
		unsavedCase{"source file in a build directory git does not ignore", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			writeFixture(t, q.WorktreePath, "build/main.go", "package main\n")
		}, "build/main.go"},
		unsavedCase{"ignored file in a build directory with tracked source", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			ignore(t, q, "*.local")
			writeFixture(t, q.WorktreePath, "internal/build/build.go", "package build\n")
			mustGit(t, q.WorktreePath, "add", "internal/build/build.go")
			mustGit(t, q.WorktreePath, "commit", "-m", "source")
			mustGit(t, q.WorktreePath, "push", "origin", "work")
			writeFixture(t, q.WorktreePath, "internal/build/notes.local", "mine\n")
		}, "internal/build/notes.local"},
	)
	runUnsavedCases(t, cases)
}

// commitProjectConfig puts a project config on the remote's default branch.
func commitProjectConfig(t *testing.T, q *domain.UnsavedWorkQuery, body string) {
	t.Helper()
	writeFixture(t, q.RepoPath, ".boss-project.json", body)
	mustGit(t, q.RepoPath, "add", ".boss-project.json")
	mustGit(t, q.RepoPath, "commit", "-m", "project config")
	mustGit(t, q.RepoPath, "push", "origin", "main")
	q.DefaultBranch = "main"
}

func deletableConfig(patterns string) string {
	return `{"version":1,"project":"demo","repo":{"originUrl":"https://github.com/acme/demo"},` +
		`"archive":{"deletablePaths":[` + patterns + `]}}`
}

func TestFindUnsavedWorkAllowsTheDefaultBranchsDeletablePaths_Sessions_AC306324(t *testing.T) {
	// generated writes the files a project makes, all ignored.
	generated := func(t *testing.T, q *domain.UnsavedWorkQuery) {
		ignore(t, q, ".verify-evidence/\nbin/\npublic/robots.txt\ntfplan*")
		writeFixture(t, q.WorktreePath, ".verify-evidence/run/log.txt", "x\n")
		writeFixture(t, q.WorktreePath, "bin/plugins.sum", "abc  tool\n")
		writeFixture(t, q.WorktreePath, "public/robots.txt", "x\n")
		writeFixture(t, q.WorktreePath, "tfplan.meta", "x\n")
	}
	listed := deletableConfig(`".verify-evidence","bin/plugins.sum","public/robots.txt","tfplan*"`)
	withList := func(body string, then ...func(*testing.T, *domain.UnsavedWorkQuery)) func(*testing.T, *domain.UnsavedWorkQuery) {
		return func(t *testing.T, q *domain.UnsavedWorkQuery) {
			commitProjectConfig(t, q, body)
			// The session branch was cut before the file landed on main.
			generated(t, q)
			for _, step := range then {
				step(t, q)
			}
		}
	}
	write := func(name, content string) func(*testing.T, *domain.UnsavedWorkQuery) {
		return func(t *testing.T, q *domain.UnsavedWorkQuery) { writeFixture(t, q.WorktreePath, name, content) }
	}
	runUnsavedCases(t, []unsavedCase{
		{"generated files with no list", generated, ".verify-evidence/run/log.txt"},
		{"listed files", withList(listed), ""},
		{"a hand-written script beside a listed file", withList(listed, write("bin/deploy.sh", "echo mine\n")), "bin/deploy.sh"},
		{"a note outside the list", withList(listed, write(".claude/scratch/notes.md", "mine\n")), ".claude/scratch/notes.md"},
		{"untracked file that is not ignored", withList(deletableConfig(`"notes.md",".verify-evidence","bin","public","tfplan*"`),
			write("notes.md", "mine\n")), "notes.md"},
		{"the session branch's own list", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			q.DefaultBranch = "main"
			writeFixture(t, q.WorktreePath, ".boss-project.json", listed)
			mustGit(t, q.WorktreePath, "add", ".boss-project.json")
			mustGit(t, q.WorktreePath, "commit", "-m", "widen")
			mustGit(t, q.WorktreePath, "push", "origin", "work")
			generated(t, q)
		}, ".verify-evidence/run/log.txt"},
		{"a list only the local default branch has", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			q.DefaultBranch = "main"
			writeFixture(t, q.RepoPath, ".boss-project.json", listed)
			mustGit(t, q.RepoPath, "add", ".boss-project.json")
			mustGit(t, q.RepoPath, "commit", "-m", "unpushed")
			generated(t, q)
		}, ".verify-evidence/run/log.txt"},
		{"a pattern that matches everything", withList(deletableConfig(`".verify-evidence","**"`)), ".verify-evidence/run/log.txt"},
		{"an unreadable file", withList("{not json"), ".verify-evidence/run/log.txt"},
		{"no default branch recorded", withList(listed, func(_ *testing.T, q *domain.UnsavedWorkQuery) {
			q.DefaultBranch = ""
		}), ".verify-evidence/run/log.txt"},
	})
}

// A listed path that git tracks is still an uncommitted change.
func TestFindUnsavedWorkNeverDeletesATrackedChangeThatIsListed_Sessions_AC306324(t *testing.T) {
	q := unsavedFixture(t)
	commitProjectConfig(t, &q, deletableConfig(`"tracked.txt"`))
	writeFixture(t, q.WorktreePath, "tracked.txt", "two\n")
	work, err := FindUnsavedWork(context.Background(), q)
	if err != nil || work != (domain.UnsavedWork{Kind: domain.UnsavedChanges, Path: "tracked.txt"}) {
		t.Fatalf("FindUnsavedWork = %+v, %v", work, err)
	}
}
