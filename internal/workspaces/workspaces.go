package workspaces

import (
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type Config struct {
	Root       string
	Project    string
	DefaultRef string
}

type Workspace struct {
	Name   string
	Path   string
	Branch string
	Log    string
	Dirty  bool
	Num    int

	prunable bool
}

func LoadConfig() (Config, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Config{}, err
	}

	base := os.Getenv("PRE_BASE")
	if base == "" {
		base = filepath.Join(home, "local", "work", "project")
	}
	if strings.HasPrefix(base, "~/") {
		base = filepath.Join(home, base[2:])
	}

	base = filepath.Clean(base)
	root := filepath.Dir(base)
	project := filepath.Base(base)

	return Config{
		Root:       root,
		Project:    project,
		DefaultRef: os.Getenv("PRE_DEFAULT_REF"),
	}, nil
}

func Collect(cfg Config) ([]Workspace, error) {
	items, err := managedWorktrees(cfg)
	if err != nil {
		return nil, err
	}

	var result []Workspace
	for _, ws := range items {
		// Git may retain a registration after the worktree has been deleted.
		if ws.prunable {
			continue
		}
		stat, err := os.Stat(ws.Path)
		if os.IsNotExist(err) || (err == nil && !stat.IsDir()) {
			continue
		}
		if err != nil {
			return nil, err
		}
		ws.Branch = branchOrSHA(ws.Path)
		ws.Log = lastCommitLine(ws.Path)
		ws.Dirty = hasChanges(ws.Path)
		result = append(result, ws)
	}

	sort.Slice(result, func(i, j int) bool {
		return result[i].Num < result[j].Num
	})
	return result, nil
}

func managedWorktrees(cfg Config) ([]Workspace, error) {
	items, err := readWorktrees(cfg)
	if err != nil {
		return nil, err
	}
	root, err := filepath.Abs(cfg.Root)
	if err != nil {
		return nil, err
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}

	var managed []Workspace
	for _, ws := range items {
		parent := filepath.Dir(ws.Path)
		if _, ok := workspaceNum(cfg.Project, ws.Name); !ok || (parent != root && parent != realRoot) {
			continue
		}
		ws.Path = filepath.Join(root, ws.Name)
		managed = append(managed, ws)
	}
	return managed, nil
}

func List(cfg Config) ([]Workspace, error) {
	items, err := readWorktrees(cfg)
	if err != nil {
		return nil, err
	}
	for i := range items {
		items[i].Log = lastCommitLine(items[i].Path)
		items[i].Dirty = hasChanges(items[i].Path)
	}
	return items, nil
}

func readWorktrees(cfg Config) ([]Workspace, error) {
	baseRepoPath := filepath.Join(cfg.Root, cfg.Project)
	stat, err := os.Stat(baseRepoPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("base repo not found: %s", baseRepoPath)
		}
		return nil, err
	}
	if !stat.IsDir() {
		return nil, fmt.Errorf("base repo path is not a directory: %s", baseRepoPath)
	}

	cmd := exec.Command("git", "-C", baseRepoPath, "worktree", "list", "--porcelain", "-z")
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}

	return parseWorktreeList(cfg.Project, string(out)), nil
}

func SwitchPath(cfg Config, target string) (string, error) {
	items, err := Collect(cfg)
	if err != nil {
		return "", err
	}

	name, err := NormalizeTarget(cfg.Project, target)
	if err != nil {
		return "", err
	}

	for _, ws := range items {
		if ws.Name == name {
			return ws.Path, nil
		}
	}

	return "", fmt.Errorf("no workspace found for %q", target)
}

func CreateNext(cfg Config, rawRef string) (string, error) {
	items, err := managedWorktrees(cfg)
	if err != nil {
		return "", err
	}
	root, err := filepath.Abs(cfg.Root)
	if err != nil {
		return "", err
	}

	last := 0
	for _, ws := range items {
		last = max(last, ws.Num)
	}

	var newPath string
	for {
		if last == math.MaxInt {
			return "", errors.New("no workspace numbers available")
		}
		last++
		newPath = filepath.Join(root, fmt.Sprintf("%s-%02d", cfg.Project, last))
		if _, err := os.Lstat(newPath); os.IsNotExist(err) {
			break
		} else if err != nil {
			return "", err
		}
	}

	baseRepoPath := filepath.Join(root, cfg.Project)
	baseRef := resolveBaseRef(baseRepoPath, rawRef, cfg.DefaultRef)
	if err := verifyRefExists(baseRepoPath, baseRef); err != nil {
		return "", err
	}

	cmd := exec.Command("git", "-C", baseRepoPath, "worktree", "add", newPath, baseRef)
	// Git must not write directly to the terminal while the picker owns it.
	if _, err := cmd.Output(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			if message := strings.TrimSpace(string(exitErr.Stderr)); message != "" {
				return "", errors.New(message)
			}
		}
		return "", err
	}

	return newPath, nil
}

func Remove(cfg Config, rawTarget string, force bool) (Workspace, error) {
	name, err := NormalizeTarget(cfg.Project, rawTarget)
	if err != nil {
		return Workspace{}, err
	}

	items, err := Collect(cfg)
	if err != nil {
		return Workspace{}, err
	}

	for _, ws := range items {
		if ws.Name == name {
			if err := RemovePath(cfg, ws.Path, force); err != nil {
				return Workspace{}, err
			}
			return ws, nil
		}
	}

	return Workspace{}, fmt.Errorf("no workspace found for %q", rawTarget)
}

func RemovePath(cfg Config, workspacePath string, force bool) error {
	baseRepoPath := filepath.Join(cfg.Root, cfg.Project)
	gitArgs := []string{"-C", baseRepoPath, "worktree", "remove"}
	if force {
		gitArgs = append(gitArgs, "--force")
	}
	gitArgs = append(gitArgs, workspacePath)

	cmd := exec.Command("git", gitArgs...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return errors.New(msg)
		}
		return err
	}

	return nil
}

func ResolveBaseRef(rawRef string) string {
	if rawRef == "" {
		return "origin/main"
	}

	if strings.HasPrefix(rawRef, "origin/") ||
		strings.HasPrefix(rawRef, "refs/") ||
		strings.HasPrefix(rawRef, "HEAD") ||
		strings.HasPrefix(rawRef, "remotes/") {
		return rawRef
	}

	return "origin/" + rawRef
}

func resolveBaseRef(repoPath, rawRef, configuredDefault string) string {
	if rawRef != "" {
		return ResolveBaseRef(rawRef)
	}
	if configuredDefault != "" {
		return configuredDefault
	}

	ref, err := gitOutput(repoPath, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD")
	if err == nil && ref != "" {
		return ref
	}
	return "origin/main"
}

func NormalizeTarget(project, target string) (string, error) {
	name := target
	if target != "" && isAllDigits(target) {
		if len(target) == 1 {
			target = "0" + target
		}
		name = project + "-" + target
	}
	if _, ok := workspaceNum(project, name); ok {
		return name, nil
	}
	return "", fmt.Errorf("expected a workspace number or a name like %s-08", project)
}

func verifyRefExists(repoPath, ref string) error {
	cmd := exec.Command("git", "-C", repoPath, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("base ref not found: %s (try: git -C %s fetch origin)", ref, repoPath)
	}
	return nil
}

func branchOrSHA(repoPath string) string {
	branch, err := gitOutput(repoPath, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err == nil && branch != "" {
		return branch
	}

	sha, err := gitOutput(repoPath, "rev-parse", "--short", "HEAD")
	if err == nil {
		return sha
	}

	return ""
}

func lastCommitLine(repoPath string) string {
	logLine, err := gitOutput(repoPath, "log", "-1", "--pretty=format:%s")
	if err != nil {
		return ""
	}

	return logLine
}

func hasChanges(repoPath string) bool {
	status, err := gitOutput(repoPath, "status", "--porcelain")
	return err == nil && status != ""
}

func gitOutput(repoPath string, args ...string) (string, error) {
	gitArgs := append([]string{"-C", repoPath}, args...)
	cmd := exec.Command("git", gitArgs...)
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func parseWorktreeList(project string, output string) []Workspace {
	var result []Workspace
	var current Workspace
	flush := func() {
		if current.Path == "" {
			return
		}
		current.Name = filepath.Base(current.Path)
		current.Num, _ = workspaceNum(project, current.Name)
		result = append(result, current)
		current = Workspace{}
	}

	for _, line := range strings.Split(output, "\x00") {
		if line == "" {
			flush()
			continue
		}

		key, value, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}

		switch key {
		case "worktree":
			flush()
			current.Path = value
		case "HEAD":
			if current.Branch == "" {
				current.Branch = value
			}
		case "branch":
			current.Branch = shortBranchName(value)
		case "prunable":
			current.prunable = true
		}
	}
	flush()

	return result
}

func shortBranchName(ref string) string {
	ref = strings.TrimPrefix(ref, "refs/heads/")
	ref = strings.TrimPrefix(ref, "refs/remotes/")
	return ref
}

func workspaceNum(project, name string) (int, bool) {
	suffix, ok := strings.CutPrefix(name, project+"-")
	if !ok {
		return 0, false
	}
	num, err := strconv.Atoi(suffix)
	if err != nil || num < 0 || fmt.Sprintf("%02d", num) != suffix {
		return 0, false
	}
	return num, true
}

func isAllDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
