package workspaces

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveBaseRef(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "default", input: "", want: "origin/main"},
		{name: "branch name", input: "feature", want: "origin/feature"},
		{name: "origin ref", input: "origin/dev", want: "origin/dev"},
		{name: "refs ref", input: "refs/heads/dev", want: "refs/heads/dev"},
		{name: "head ref", input: "HEAD~1", want: "HEAD~1"},
		{name: "remotes ref", input: "remotes/upstream/main", want: "remotes/upstream/main"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ResolveBaseRef(tt.input); got != tt.want {
				t.Fatalf("ResolveBaseRef(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestResolveBaseRefUsesConfiguredDefault(t *testing.T) {
	got := resolveBaseRef(t.TempDir(), "", "upstream/trunk")
	if got != "upstream/trunk" {
		t.Fatalf("resolveBaseRef() = %q, want upstream/trunk", got)
	}
}

func TestResolveBaseRefDetectsOriginHEAD(t *testing.T) {
	repo := newTestRepository(t)
	runGit(t, repo, "update-ref", "refs/remotes/origin/trunk", "HEAD")
	runGit(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")

	got := resolveBaseRef(repo, "", "")
	if got != "origin/trunk" {
		t.Fatalf("resolveBaseRef() = %q, want origin/trunk", got)
	}
}

func TestNormalizeTarget(t *testing.T) {
	tests := []struct {
		name    string
		project string
		target  string
		want    string
		wantErr bool
	}{
		{name: "single digit", project: "project", target: "8", want: "project-08"},
		{name: "two digits", project: "project", target: "08", want: "project-08"},
		{name: "full name", project: "project", target: "project-08", want: "project-08"},
		{name: "three digits", project: "project", target: "100", want: "project-100"},
		{name: "three digit full name", project: "project", target: "project-100", want: "project-100"},
		{name: "noncanonical padding", project: "project", target: "008", wantErr: true},
		{name: "bad prefix", project: "project", target: "foo-08", wantErr: true},
		{name: "bad text", project: "project", target: "abc", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := NormalizeTarget(tt.project, tt.target)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("NormalizeTarget(%q, %q) error = nil, want error", tt.project, tt.target)
				}
				return
			}

			if err != nil {
				t.Fatalf("NormalizeTarget(%q, %q) unexpected error: %v", tt.project, tt.target, err)
			}
			if got != tt.want {
				t.Fatalf("NormalizeTarget(%q, %q) = %q, want %q", tt.project, tt.target, got, tt.want)
			}
		})
	}
}

func TestCollectSortsOnlyRegisteredNumberedSiblings(t *testing.T) {
	cfg, repo := newTestProject(t)
	root := cfg.Root
	if err := os.Mkdir(filepath.Join(root, "project-03"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"project-100", "project-10", "project-02", "project-01", "skip-me"} {
		runGit(t, repo, "worktree", "add", "--detach", filepath.Join(root, name), "HEAD")
	}
	runGit(t, repo, "worktree", "add", "--detach", filepath.Join(t.TempDir(), "project-01"), "HEAD")
	runGit(t, repo, "worktree", "add", "--detach", filepath.Join(root, "project-04"), "HEAD")
	if err := os.RemoveAll(filepath.Join(root, "project-04")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "project-04"), 0o755); err != nil {
		t.Fatal(err)
	}

	items, err := Collect(cfg)
	if err != nil {
		t.Fatalf("Collect unexpected error: %v", err)
	}

	want := []string{"project-01", "project-02", "project-10", "project-100"}
	if len(items) != len(want) {
		t.Fatalf("Collect = %v, want %v", items, want)
	}

	for i, name := range want {
		if items[i].Name != name {
			t.Fatalf("Collect[%d].Name = %q, want %q", i, items[i].Name, name)
		}
	}
}

func TestParseWorktreeList(t *testing.T) {
	output := `worktree /tmp/project
HEAD 1111111111111111111111111111111111111111
branch refs/heads/main

worktree /tmp/project-23
HEAD 2222222222222222222222222222222222222222
branch refs/heads/OPS-2321

worktree /tmp/project-review
HEAD 3333333333333333333333333333333333333333
detached
`

	items := parseWorktreeList("project", strings.ReplaceAll(output, "\n", "\x00"))

	if len(items) != 3 {
		t.Fatalf("parseWorktreeList length = %d, want 3", len(items))
	}

	if items[0].Name != "project" || items[0].Branch != "main" || items[0].Num != 0 {
		t.Fatalf("parseWorktreeList[0] = %#v, want base worktree on main", items[0])
	}
	if items[1].Name != "project-23" || items[1].Branch != "OPS-2321" || items[1].Num != 23 {
		t.Fatalf("parseWorktreeList[1] = %#v, want project-23 on OPS-2321", items[1])
	}
	if items[2].Name != "project-review" || items[2].Branch != "3333333333333333333333333333333333333333" || items[2].Num != 0 {
		t.Fatalf("parseWorktreeList[2] = %#v, want detached project-review", items[2])
	}
}

func TestHasChanges(t *testing.T) {
	repo := newTestRepository(t)

	if hasChanges(repo) {
		t.Fatal("hasChanges() = true for clean repo, want false")
	}

	writeFile(t, filepath.Join(repo, "tracked.txt"), "unstaged\n")
	if !hasChanges(repo) {
		t.Fatal("hasChanges() = false for unstaged modification, want true")
	}

	runGit(t, repo, "add", "tracked.txt")
	if !hasChanges(repo) {
		t.Fatal("hasChanges() = false for staged modification, want true")
	}

	runGit(t, repo, "commit", "-m", "update tracked")
	writeFile(t, filepath.Join(repo, "untracked.txt"), "new\n")
	if !hasChanges(repo) {
		t.Fatal("hasChanges() = false for untracked file, want true")
	}
}

func TestCreateNextAndRemove(t *testing.T) {
	cfg, _ := newTestProject(t)
	workspacePath, err := CreateNext(cfg, "")
	if err != nil {
		t.Fatalf("CreateNext() unexpected error: %v", err)
	}
	if workspacePath != filepath.Join(cfg.Root, "project-01") {
		t.Fatalf("CreateNext() path = %q, want project-01", workspacePath)
	}

	writeFile(t, filepath.Join(workspacePath, "dirty.txt"), "dirty\n")
	if _, err := Remove(cfg, "01", false); err == nil {
		t.Fatal("Remove() dirty worktree error = nil, want error")
	}
	if _, err := Remove(cfg, "01", true); err != nil {
		t.Fatalf("Remove() with force unexpected error: %v", err)
	}
	if _, err := os.Stat(workspacePath); !os.IsNotExist(err) {
		t.Fatalf("removed workspace still exists: %v", err)
	}
}

func TestCreateNextCrossesTwoDigitBoundary(t *testing.T) {
	cfg, repo := newTestProject(t)
	runGit(t, repo, "worktree", "add", "--detach", filepath.Join(cfg.Root, "project-99"), "HEAD")
	if path, err := CreateNext(cfg, ""); err != nil || path != filepath.Join(cfg.Root, "project-100") {
		t.Fatalf("CreateNext() = %q, %v; want project-100", path, err)
	}
	if path, err := SwitchPath(cfg, "100"); err != nil || path != filepath.Join(cfg.Root, "project-100") {
		t.Fatalf("SwitchPath(100) = %q, %v; want project-100", path, err)
	}
	if path, err := CreateNext(cfg, ""); err != nil || path != filepath.Join(cfg.Root, "project-101") {
		t.Fatalf("CreateNext() = %q, %v; want project-101", path, err)
	}
	if _, err := Remove(cfg, "100", false); err != nil {
		t.Fatalf("Remove(100): %v", err)
	}
}

func TestCreateNextSkipsOccupiedPath(t *testing.T) {
	cfg, _ := newTestProject(t)
	if err := os.Mkdir(filepath.Join(cfg.Root, "project-01"), 0o755); err != nil {
		t.Fatal(err)
	}
	if path, err := CreateNext(cfg, ""); err != nil || path != filepath.Join(cfg.Root, "project-02") {
		t.Fatalf("CreateNext() = %q, %v; want project-02", path, err)
	}
}

func TestCreateNextReportsGitCheckoutFailure(t *testing.T) {
	cfg, repo := newTestProject(t)
	runGit(t, repo, "branch", "-m", "checked-out")
	cfg.DefaultRef = "checked-out"

	_, err := CreateNext(cfg, "")
	if err == nil || !strings.Contains(err.Error(), "already") || !strings.Contains(err.Error(), "checked-out") {
		t.Fatalf("CreateNext() error = %v, want Git's checked-out branch error", err)
	}
}

func TestCreateNextReportsMissingDefaultRef(t *testing.T) {
	cfg, _ := newTestProject(t)
	cfg.DefaultRef = "origin/missing"
	_, err := CreateNext(cfg, "")
	if err == nil || !strings.Contains(err.Error(), "base ref not found: origin/missing") {
		t.Fatalf("CreateNext() error = %v, want missing ref error", err)
	}
}

func newTestProject(t *testing.T) (Config, string) {
	t.Helper()
	cfg := Config{Root: t.TempDir(), Project: "project", DefaultRef: "HEAD"}
	repo := filepath.Join(cfg.Root, cfg.Project)
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	initTestRepository(t, repo)
	return cfg, repo
}

func newTestRepository(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	initTestRepository(t, repo)
	return repo
}

func initTestRepository(t *testing.T, repo string) {
	t.Helper()
	runGit(t, repo, "init")
	runGit(t, repo, "config", "user.email", "pre@example.test")
	runGit(t, repo, "config", "user.name", "pre test")
	writeFile(t, filepath.Join(repo, "tracked.txt"), "clean\n")
	runGit(t, repo, "add", "tracked.txt")
	runGit(t, repo, "commit", "-m", "initial")
}

func runGit(t *testing.T, repo string, args ...string) {
	t.Helper()

	gitArgs := append([]string{"-C", repo}, args...)
	cmd := exec.Command("git", gitArgs...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
}

func writeFile(t *testing.T, path string, content string) {
	t.Helper()

	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
