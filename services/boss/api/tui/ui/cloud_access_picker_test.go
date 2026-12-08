package ui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/recurser/bossalib/kit/config"
)

func pickerModes(p CloudAccessPicker) []string {
	modes := make([]string, len(p.Choices))
	for i, c := range p.Choices {
		modes[i] = c.Mode
	}
	return modes
}

func TestCloudAccessPicker_ListsLevelsMostToLeastAccess(t *testing.T) {
	p := NewCloudAccessPicker("t", "read-only", "")
	want := []string{"full", "signed", "read-only", "private"}
	if got := pickerModes(p); len(got) != len(want) {
		t.Fatalf("modes = %v, want %v", got, want)
	}
	for i, mode := range want {
		if p.Choices[i].Mode != mode {
			t.Fatalf("modes = %v, want %v", pickerModes(p), want)
		}
	}
	if !p.Open {
		t.Fatal("new picker is closed")
	}
}

func TestCloudAccessPicker_InheritRowFirstOnlyWhenRequested(t *testing.T) {
	without := NewCloudAccessPicker("t", "full", "")
	for _, c := range without.Choices {
		if c.Mode == CloudAccessInherit {
			t.Fatal("inherit row present without an inherit mode")
		}
	}
	with := NewCloudAccessPicker("t", CloudAccessInherit, config.CloudControlReadOnly)
	if len(with.Choices) != len(without.Choices)+1 || with.Choices[0].Mode != CloudAccessInherit {
		t.Fatalf("modes = %v, want the inherit row first", pickerModes(with))
	}
	if with.Choices[0].Value != config.CloudControlLabel(config.CloudControlReadOnly) {
		t.Fatalf("inherit row value = %q, want the computer's level", with.Choices[0].Value)
	}
}

func TestCloudAccessPicker_CursorStartsOnCurrent(t *testing.T) {
	for _, tc := range []struct {
		current string
		inherit config.CloudControlMode
	}{
		{"signed", ""}, {"private", ""}, {CloudAccessInherit, config.CloudControlFull}, {"read-only", config.CloudControlFull},
	} {
		p := NewCloudAccessPicker("t", tc.current, tc.inherit)
		if p.Choices[p.Cursor].Mode != tc.current || p.Current != tc.current {
			t.Fatalf("current %q: cursor on %q", tc.current, p.Choices[p.Cursor].Mode)
		}
	}
}

func TestCloudAccessPicker_MovesClampsAndPicksFocusedMode(t *testing.T) {
	p := NewCloudAccessPicker("t", "full", "")
	p, _, chosen := p.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if chosen || p.Cursor != 0 {
		t.Fatalf("up from the top: cursor %d chosen %v", p.Cursor, chosen)
	}
	for range len(p.Choices) + 2 {
		p, _, _ = p.Update(tea.KeyPressMsg{Code: 'j', Text: "j"})
	}
	if p.Cursor != len(p.Choices)-1 {
		t.Fatalf("down past the end: cursor %d", p.Cursor)
	}
	p, _, _ = p.Update(tea.KeyPressMsg{Code: 'k', Text: "k"})
	next, picked, chosen := p.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !chosen || picked != "read-only" || next.Open {
		t.Fatalf("enter picked %q chosen=%v open=%v, want read-only and closed", picked, chosen, next.Open)
	}
}

func TestCloudAccessPicker_EscClosesWithoutPick(t *testing.T) {
	p := NewCloudAccessPicker("t", "full", config.CloudControlFull)
	p, _, _ = p.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	next, picked, chosen := p.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if chosen || picked != "" || next.Open {
		t.Fatalf("esc picked %q chosen=%v open=%v", picked, chosen, next.Open)
	}
}

func TestCloudAccessPicker_EveryLevelExplainsItself(t *testing.T) {
	p := NewCloudAccessPicker("t", "full", config.CloudControlSigned)
	for _, c := range p.Choices {
		if c.Label == "" || c.Detail == "" {
			t.Fatalf("choice %q lacks a label or detail", c.Mode)
		}
		if (len(c.StopsWorking) > 0) != (c.StopsHeader != "") {
			t.Fatalf("choice %q has stops %v under header %q", c.Mode, c.StopsWorking, c.StopsHeader)
		}
	}
	if len(p.Choices[0].StopsWorking) == 0 {
		t.Fatal("inherit row does not carry the computer level's consequences")
	}
	for _, c := range p.Choices[1:] {
		if (c.Mode == "full") != (len(c.StopsWorking) == 0) {
			t.Fatalf("choice %q stops %v; only Full access stops nothing", c.Mode, c.StopsWorking)
		}
	}
}

func TestCloudAccessPicker_ViewRendersWithoutWidth(t *testing.T) {
	p := NewCloudAccessPicker("t", "full", config.CloudControlFull)
	p.Note = "note"
	for i := range p.Choices {
		p.Cursor = i
		if p.View(0) == "" || p.View(80) == "" {
			t.Fatalf("empty view at cursor %d", i)
		}
	}
}

func TestCloudAccessGrantsFullCoversInheritingAFullComputer(t *testing.T) {
	for _, tc := range []struct {
		mode    string
		machine config.CloudControlMode
		want    bool
	}{
		{"full", config.CloudControlReadOnly, true},
		{CloudAccessInherit, config.CloudControlFull, true},
		{CloudAccessInherit, config.CloudControlSigned, false},
		{CloudAccessInherit, config.CloudControlReadOnly, false},
		{"signed", config.CloudControlFull, false},
		{"read-only", config.CloudControlFull, false},
		{"private", config.CloudControlFull, false},
	} {
		if got := CloudAccessGrantsFull(tc.mode, tc.machine); got != tc.want {
			t.Fatalf("CloudAccessGrantsFull(%q, %q) = %v, want %v", tc.mode, tc.machine, got, tc.want)
		}
	}
}
