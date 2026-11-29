package skillconfig

import (
	"io/fs"
	"path"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/recurser/bossalib/contract/plugin/skillpayload"
)

func TestModuleClosureEmbeddedPayload(t *testing.T) {
	closure, err := moduleClosure(skillpayload.SkillsFS, skillConfigModulePath)
	if err != nil {
		t.Fatalf("moduleClosure: %v", err)
	}
	if !slices.IsSorted(closure) {
		t.Fatalf("closure is not sorted: %v", closure)
	}

	toolboxRoot := path.Dir(skillConfigModulePath)
	for _, wantRel := range []string{
		"skill-config.mjs",
		"tracker/detect-tracker.mjs",
		"tracker/github-config.mjs",
	} {
		want := path.Join(toolboxRoot, wantRel)
		if !slices.Contains(closure, want) {
			t.Errorf("closure missing %s; got %v", want, closure)
		}
	}

	for _, file := range closure {
		info, err := fs.Stat(skillpayload.SkillsFS, file)
		if err != nil {
			t.Errorf("stat %s: %v", file, err)
			continue
		}
		if !info.Mode().IsRegular() {
			t.Errorf("%s is not a regular file", file)
		}
	}
}

func TestModuleClosureNestedAndReExports(t *testing.T) {
	fsys := fstest.MapFS{
		"toolbox/entry.mjs": &fstest.MapFile{Data: []byte(`
import { join } from 'node:path'
import {
  alpha,
  beta,
} from './sub/a.mjs'
export { gamma } from "./sub/b.mjs"
import './side.mjs'
// import fake from './commented.mjs'
export const x = 1
// from './after-export.mjs'
`)},
		"toolbox/sub/a.mjs": &fstest.MapFile{Data: []byte(`
import { c } from '../shared/c.mjs'
import { x } from '../entry.mjs'
export const alpha = c + x
export const beta = 2
`)},
		"toolbox/sub/b.mjs": &fstest.MapFile{Data: []byte(`
export * from './a.mjs'
export const gamma = 3
`)},
		"toolbox/shared/c.mjs": &fstest.MapFile{Data: []byte(`export const c = 1`)},
		"toolbox/side.mjs":     &fstest.MapFile{Data: []byte(`export const s = 1`)},
		"toolbox/unused.mjs":   &fstest.MapFile{Data: []byte(`export const u = 1`)},
	}

	got, err := moduleClosure(fsys, "toolbox/entry.mjs")
	if err != nil {
		t.Fatalf("moduleClosure: %v", err)
	}
	want := []string{
		"toolbox/entry.mjs",
		"toolbox/shared/c.mjs",
		"toolbox/side.mjs",
		"toolbox/sub/a.mjs",
		"toolbox/sub/b.mjs",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("closure = %v, want %v", got, want)
	}
}

func TestModuleClosureRejectsEscapingToolbox(t *testing.T) {
	cases := []struct {
		name  string
		entry string
		files fstest.MapFS
	}{
		{
			name:  "direct parent escape",
			entry: "toolbox/entry.mjs",
			files: fstest.MapFS{
				"toolbox/entry.mjs": &fstest.MapFile{Data: []byte(`import { x } from '../outside.mjs'`)},
				"outside.mjs":       &fstest.MapFile{Data: []byte(`export const x = 1`)},
			},
		},
		{
			name:  "nested escape past toolbox root",
			entry: "toolbox/entry.mjs",
			files: fstest.MapFS{
				"toolbox/entry.mjs": &fstest.MapFile{Data: []byte(`import { a } from './sub/a.mjs'`)},
				"toolbox/sub/a.mjs": &fstest.MapFile{Data: []byte(`import { x } from '../../outside.mjs'`)},
				"outside.mjs":       &fstest.MapFile{Data: []byte(`export const x = 1`)},
			},
		},
		{
			name:  "root entry escape",
			entry: "entry.mjs",
			files: fstest.MapFS{
				"entry.mjs": &fstest.MapFile{Data: []byte(`import { x } from '../outside.mjs'`)},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := moduleClosure(tc.files, tc.entry)
			if err == nil {
				t.Fatalf("expected error for escaping import, got closure %v", got)
			}
		})
	}
}

func TestModuleClosureRejectsMissingModule(t *testing.T) {
	t.Run("missing imported file", func(t *testing.T) {
		fsys := fstest.MapFS{
			"toolbox/entry.mjs": &fstest.MapFile{Data: []byte(`import { x } from './missing.mjs'`)},
		}
		if got, err := moduleClosure(fsys, "toolbox/entry.mjs"); err == nil {
			t.Fatalf("expected error for missing import, got %v", got)
		}
	})

	t.Run("missing entry file", func(t *testing.T) {
		fsys := fstest.MapFS{}
		if got, err := moduleClosure(fsys, "toolbox/entry.mjs"); err == nil {
			t.Fatalf("expected error for missing entry, got %v", got)
		}
	})
}
