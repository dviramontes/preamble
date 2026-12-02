package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	z "github.com/tekugo/zeichenwerk"
)

func TestPickerEscape(t *testing.T) {
	esc := tcell.NewEventKey(tcell.KeyEscape, "", tcell.ModNone)
	newPicker := func(t *testing.T) *pickerController {
		t.Helper()
		picker, err := newPickerController(config{}, []workspace{{Name: "project-01", Path: t.TempDir()}})
		if err != nil {
			t.Fatal(err)
		}
		return picker
	}

	for _, id := range []string{"picker-list", "picker-open"} {
		t.Run(id, func(t *testing.T) {
			picker := newPicker(t)
			picker.ui.Focus(z.Find(picker.ui, id))
			picker.ui.Handle(esc)
			if !picker.cancelled || picker.selected != "" {
				t.Fatal("Escape should cancel the picker without selecting a workspace")
			}
		})
	}

	for _, dialog := range []struct {
		name string
		open func(*pickerController)
	}{
		{"actions", (*pickerController).openActionsDialog},
		{"delete", (*pickerController).openDeleteDialog},
	} {
		t.Run(dialog.name, func(t *testing.T) {
			picker := newPicker(t)
			dialog.open(picker)
			if got := len(picker.ui.Children()); got != 2 {
				t.Fatalf("expected two layers with dialog open, got %d", got)
			}
			picker.ui.Handle(esc)
			if len(picker.ui.Children()) != 1 || picker.cancelled || picker.selected != "" {
				t.Fatal("Escape should dismiss only the dialog")
			}
		})
	}
}

func TestPickerNewSelectsCreatedWorkspace(t *testing.T) {
	cfg := config{Root: t.TempDir(), Project: "project", DefaultRef: "HEAD"}
	repo := filepath.Join(cfg.Root, cfg.Project)
	for _, args := range [][]string{
		{"init", "-q", repo},
		{"-C", repo, "-c", "user.name=Test", "-c", "user.email=test@example.test", "-c", "core.hooksPath=/dev/null", "commit", "--allow-empty", "-m", "initial"},
	} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	picker, err := newPickerController(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, ok := picker.currentWorkspace(); ok {
		t.Fatal("empty picker should not have a selection")
	}
	picker.ui.Focus(picker.list)
	picker.ui.Handle(tcell.NewEventKey(tcell.KeyRune, "n", tcell.ModNone))
	if want := filepath.Join(cfg.Root, "project-01"); picker.selected != want || picker.cancelled {
		t.Fatalf("selected path = %q, want %q", picker.selected, want)
	}

	items, err := collectWorkspaces(cfg)
	if err != nil {
		t.Fatal(err)
	}
	picker, err = newPickerController(cfg, items)
	if err != nil {
		t.Fatal(err)
	}
	picker.ui.Focus(z.Find(picker.ui, "picker-open"))
	picker.ui.Handle(tcell.NewEventKey(tcell.KeyRune, "n", tcell.ModNone))
	if want := filepath.Join(cfg.Root, "project-02"); picker.selected != want || picker.cancelled {
		t.Fatalf("selected path from button focus = %q, want %q", picker.selected, want)
	}
}

func TestParseRemoveArgs(t *testing.T) {
	tests := []struct {
		name        string
		args        []string
		wantTarget  string
		wantConfirm bool
		wantForce   bool
		wantErr     bool
	}{
		{name: "target only", args: []string{"08"}, wantTarget: "08"},
		{name: "confirm and force", args: []string{"08", "--yes", "--force"}, wantTarget: "08", wantConfirm: true, wantForce: true},
		{name: "short flags", args: []string{"-y", "-f", "08"}, wantTarget: "08", wantConfirm: true, wantForce: true},
		{name: "missing target", args: []string{"--yes"}, wantErr: true},
		{name: "duplicate targets", args: []string{"08", "09"}, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			target, confirm, force, err := parseRemoveArgs(tt.args)
			if tt.wantErr {
				if !errors.Is(err, errUsage) {
					t.Fatalf("parseRemoveArgs(%v) error = %v, want errUsage", tt.args, err)
				}
				return
			}

			if err != nil {
				t.Fatalf("parseRemoveArgs(%v) unexpected error: %v", tt.args, err)
			}
			if target != tt.wantTarget || confirm != tt.wantConfirm || force != tt.wantForce {
				t.Fatalf("parseRemoveArgs(%v) = (%q, %v, %v), want (%q, %v, %v)", tt.args, target, confirm, force, tt.wantTarget, tt.wantConfirm, tt.wantForce)
			}
		})
	}
}

func TestCurrentVersion(t *testing.T) {
	originalVersion := version
	t.Cleanup(func() { version = originalVersion })

	version = "1.2.3"
	if got, want := currentVersion(), "1.2.3"; got != want {
		t.Fatalf("currentVersion() = %q, want %q", got, want)
	}
}

func TestFormatWorkspaceDisplayShowsDirtyMarker(t *testing.T) {
	ws := workspace{
		Name:   "project-08",
		Branch: "feature",
		Log:    "last commit",
		Dirty:  true,
	}

	got := formatWorkspaceDisplay(ws, false)
	want := `/\ 08 -> feature`
	if got != want {
		t.Fatalf("formatWorkspaceDisplay() = %q, want %q", got, want)
	}
}

func TestFormatWorkspaceDisplayKeepsCleanRowsAligned(t *testing.T) {
	ws := workspace{
		Name:   "project-08",
		Branch: "feature",
		Log:    "last commit",
	}

	got := formatWorkspaceDisplay(ws, false)
	want := "   08 -> feature"
	if got != want {
		t.Fatalf("formatWorkspaceDisplay() = %q, want %q", got, want)
	}
}

func TestFormatWorkspaceDisplayUsesSuffixForNumberedWorkspaces(t *testing.T) {
	ws := workspace{
		Name:   "project-23",
		Branch: "OPS-2321",
		Log:    "last commit",
		Num:    23,
	}

	got := formatWorkspaceDisplay(ws, false)
	want := "   23 -> OPS-2321"
	if got != want {
		t.Fatalf("formatWorkspaceDisplay() = %q, want %q", got, want)
	}
}

func TestInstallZshWrapperIsPersistentAndIdempotent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	if err := installZshWrapper(); err != nil {
		t.Fatalf("installZshWrapper() unexpected error: %v", err)
	}
	if err := installZshWrapper(); err != nil {
		t.Fatalf("second installZshWrapper() unexpected error: %v", err)
	}

	wrapperPath := filepath.Join(home, ".config", "preamble", "pre.zsh")
	wrapper, err := os.ReadFile(wrapperPath)
	if err != nil {
		t.Fatalf("read wrapper: %v", err)
	}
	if !strings.Contains(string(wrapper), "pre()") {
		t.Fatalf("wrapper does not define pre(): %s", wrapper)
	}

	zshrc, err := os.ReadFile(filepath.Join(home, ".zshrc"))
	if err != nil {
		t.Fatalf("read .zshrc: %v", err)
	}
	sourceLine := `[ -f "$HOME/.config/preamble/pre.zsh" ] && source "$HOME/.config/preamble/pre.zsh"`
	if got := strings.Count(string(zshrc), sourceLine); got != 1 {
		t.Fatalf(".zshrc source line count = %d, want 1\n%s", got, zshrc)
	}
}
