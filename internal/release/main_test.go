package main

import (
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestNext(t *testing.T) {
	for _, c := range []struct {
		last     version
		messages []string
		want     string
	}{
		{version{}, []string{"feat: a"}, "v0.1.0"},
		{version{0, 1, 0}, []string{"feat: a", "fix: b"}, "v0.2.0"},
		{version{0, 1, 0}, []string{"fix(cli): b", "ci: c"}, "v0.1.1"},
		{version{0, 1, 3}, []string{"feat!: a"}, "v0.2.0"},
		{version{0, 1, 3}, []string{"fix!: a"}, "v0.2.0"},
		{version{0, 1, 3}, []string{"refactor: a\n\ntext\n\nBREAKING CHANGE: b"}, "v0.2.0"},
		{version{1, 4, 2}, []string{"fix(a)!: b", "feat: c"}, "v2.0.0"},
		{version{1, 4, 2}, []string{"Feat: a"}, "v1.5.0"},
		{version{0, 1, 0}, []string{"ci: a", "docs: b", "not conventional", "chore(release): v0.1.0"}, ""},
	} {
		var changes []change
		for _, m := range c.messages {
			if ch, ok := parse(m); ok {
				changes = append(changes, ch)
			}
		}
		got := ""
		if v, ok := c.last.next(changes); ok {
			got = v.String()
		}
		if got != c.want {
			t.Errorf("%v after %v: got %q, want %q", c.messages, c.last, got, c.want)
		}
	}
}

// The command runs with a token that can write to the repository, so it must
// not take in code from other modules.
func TestImports(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	for _, name := range files {
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, i := range f.Imports {
			if path, _ := strconv.Unquote(i.Path.Value); strings.Contains(path, ".") {
				t.Errorf("%s imports %s; use the standard library", name, path)
			}
		}
	}
}

// gh stands in for GitHub: releases are files named by tag that hold "true"
// for a draft, and FAIL makes the calls that start with it fail.
const gh = `#!/bin/sh
echo "$*" | head -1 >> "$GH_STATE/calls"
case "$1 $2" in "$FAIL") exit 1;; esac
case "$1 $2" in
"release view") cat "$GH_STATE/$3" ;;
"release create") echo true > "$GH_STATE/$3" ;;
"pr list") cat "$GH_STATE/pr" 2>/dev/null || true ;;
"pr create") echo 1 > "$GH_STATE/pr"; echo "$6" > "$GH_STATE/title" ;;
"pr edit") echo "$5" > "$GH_STATE/title" ;;
esac
`

type repo struct {
	t             *testing.T
	state, output string
}

func newRepo(t *testing.T) *repo {
	dir := t.TempDir()
	r := &repo{t, filepath.Join(dir, "state"), filepath.Join(dir, "output")}
	bin := filepath.Join(dir, "bin")
	for _, d := range []string{r.state, bin} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(gh), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("GH_STATE", r.state)
	t.Setenv("GITHUB_OUTPUT", r.output)
	for _, who := range []string{"AUTHOR", "COMMITTER"} {
		t.Setenv("GIT_"+who+"_NAME", "t")
		t.Setenv("GIT_"+who+"_EMAIL", "t@example.invalid")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	work := filepath.Join(dir, "work")
	r.git("init", "--quiet", "--bare", "--initial-branch=main", filepath.Join(dir, "origin"))
	r.git("init", "--quiet", "--initial-branch=main", work)
	t.Chdir(work)
	r.git("remote", "add", "origin", filepath.Join(dir, "origin"))
	return r
}

func (r *repo) git(args ...string) string {
	r.t.Helper()
	out, err := exec.Command("git", args...).CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *repo) commit(message string) string {
	r.t.Helper()
	r.git("commit", "--quiet", "--allow-empty", "--message", message)
	return r.git("rev-parse", "HEAD")
}

// merge squashes the release pull request into main under the given title.
func (r *repo) merge(title string) string {
	r.t.Helper()
	r.git("checkout", "--quiet", "origin/"+branch, "--", changelog)
	r.git("add", changelog)
	if err := os.Remove(filepath.Join(r.state, "pr")); err != nil {
		r.t.Fatal(err)
	}
	return r.commit(title)
}

// run runs the command on main as a workflow would and returns the tag it
// hands on.
func (r *repo) run() (string, error) {
	r.t.Helper()
	r.git("checkout", "--quiet", "main")
	r.write(r.output, "")
	err := run()
	r.git("checkout", "--quiet", "--force", "main")
	out, _ := os.ReadFile(r.output)
	return strings.TrimSpace(strings.TrimPrefix(string(out), "tag=")), err
}

// propose is a run that has nothing to release yet.
func (r *repo) propose() {
	r.t.Helper()
	if tag, err := r.run(); err != nil || tag != "" {
		r.t.Fatalf("tag %q, error %v", tag, err)
	}
}

func (r *repo) write(name, text string) {
	r.t.Helper()
	if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *repo) want(tag, title string) {
	r.t.Helper()
	got, err := r.run()
	if err != nil {
		r.t.Fatal(err)
	}
	proposed, _ := os.ReadFile(filepath.Join(r.state, "title"))
	if got != tag || strings.TrimSpace(string(proposed)) != title {
		r.t.Fatalf("got tag %q and pull request %q, want %q and %q", got, proposed, tag, title)
	}
}

func (r *repo) published(tag string) {
	r.write(filepath.Join(r.state, tag), "false\n")
}

func (r *repo) tagged(tag, commit string) {
	r.t.Helper()
	if got := r.git("ls-remote", "origin", "refs/tags/"+tag); !strings.HasPrefix(got, commit) {
		r.t.Errorf("%s is at %q, want %s", tag, got, commit)
	}
}

func TestRelease(t *testing.T) {
	r := newRepo(t)
	r.commit("feat: one")
	r.want("", "chore(release): v0.1.0")
	merged := r.merge("chore(release): v0.1.0 (#1)")
	r.want("v0.1.0", "chore(release): v0.1.0")
	r.tagged("v0.1.0", merged)
	r.published("v0.1.0")
	r.commit("ci: two")
	r.want("", "chore(release): v0.1.0")
	r.commit("feat!: three")
	r.want("", "chore(release): v0.2.0")
}

func TestSkippedRun(t *testing.T) {
	r := newRepo(t)
	r.commit("feat: one")
	r.propose()
	merged := r.merge("any title at all")
	r.commit("fix: two")
	r.commit("docs: three")
	r.want("v0.1.0", "chore(release): v0.1.1")
	r.tagged("v0.1.0", merged)
}

func TestInterruptedRun(t *testing.T) {
	for _, step := range []string{"release create", "pr list"} {
		r := newRepo(t)
		r.commit("feat: one")
		r.propose()
		merged := r.merge("chore(release): v0.1.0")
		r.commit("fix: two")
		t.Setenv("FAIL", step)
		if _, err := r.run(); err == nil {
			t.Fatalf("no error from a failed %s", step)
		}
		t.Setenv("FAIL", "")
		r.want("v0.1.0", "chore(release): v0.1.1")
		r.tagged("v0.1.0", merged)
	}
}

func TestEditedVersion(t *testing.T) {
	for edited, ok := range map[string]bool{"v1.0.0": true, "v0.0.1": true, "v9.9.9": false, "v0.3.0": false} {
		r := newRepo(t)
		r.commit("feat: one")
		r.propose()
		text := r.git("show", "origin/"+branch+":"+changelog)
		r.write(changelog, strings.Replace(text, "v0.1.0", edited, 1)+"\n")
		r.git("add", changelog)
		r.commit("chore: release")
		tag, err := r.run()
		if ok != (err == nil) || ok != (tag == edited) {
			t.Errorf("%s: tag %q, error %v", edited, tag, err)
		}
	}
}

func TestHostileMessages(t *testing.T) {
	r := newRepo(t)
	r.commit("fix: $(touch pwned) `touch pwned` ; touch pwned\n\nx\x1ey\x1f\n## v9.9.9\ntag=v9.9.9")
	r.commit("fix: --draft=false ## v9.9.9")
	r.commit("fix: a\rtag=v9.9.9")
	r.want("", "chore(release): v0.0.1")
	merged := r.merge("chore(release): v9.9.9\n\n## v9.9.9")
	r.want("v0.0.1", "chore(release): v0.0.1")
	r.tagged("v0.0.1", merged)
	if tags := r.git("ls-remote", "--tags", "origin"); strings.Count(tags, "refs/tags/") != 1 {
		t.Errorf("tags: %s", tags)
	}
	if _, err := os.Stat("pwned"); err == nil {
		t.Error("a commit message ran as a command")
	}
}

func TestCurrentPullRequest(t *testing.T) {
	r := newRepo(t)
	r.commit("feat: one")
	r.propose()
	before := r.git("ls-remote", "origin", branch)
	r.commit("ci: two")
	r.propose()
	if after := r.git("ls-remote", "origin", branch); after != before {
		t.Error("pushed the release branch again without a change")
	}
}

func TestSection(t *testing.T) {
	text := title + "## v0.2.0\n\n- b\n\n## [0.1.0](https://example.invalid) (2026-01-02)\n\n- a ## v0.2.0\n"
	if got := section(text, version{0, 2, 0}); got != "- b" {
		t.Errorf("got %q", got)
	}
}
