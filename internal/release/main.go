// Command release keeps the release pull request, and tags what it merged.
//
// The newest version in CHANGELOG.md is the state it works from: a version
// without a tag was merged and is still to be released. So a run that was
// skipped or failed is made up for by the next one, and the title and branch
// of the pull request do not matter.
//
// It runs with a token that can write to the repository. It uses git, gh and
// the standard library only; TestImports keeps it so.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	branch    = "release/next"
	changelog = "CHANGELOG.md"
	title     = "# Changelog\n\n"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "release:", err)
		os.Exit(1)
	}
}

func run() error {
	text, err := os.ReadFile(changelog)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	last, err := lastTag()
	if err != nil {
		return err
	}
	if merged, ok := newest(string(text)); ok && last.less(merged) {
		if err := release(last, merged, string(text)); err != nil {
			return err
		}
		last = merged
	}
	if last != (version{}) {
		if err := publish(last); err != nil {
			return err
		}
	}
	changes, err := changesSince(last)
	if err != nil {
		return err
	}
	next, ok := last.next(changes)
	if !ok {
		fmt.Println("no change to release after", last)
		return nil
	}
	return propose(next, changes, string(text))
}

// release drafts the release of the version that was merged, and tags the
// commit that brought it into the changelog. The draft comes first, so that a
// version with a tag always has one.
func release(last, merged version, text string) error {
	if !slices.Contains(last.successors(), merged) {
		return fmt.Errorf("%s has %s after %s; expected one of %v", changelog, merged, last, last.successors())
	}
	commit, err := introducedBy(merged)
	if err != nil {
		return err
	}
	if _, err := output("gh", "release", "view", merged.String()); err != nil {
		if _, err := output("gh", "release", "create", merged.String(), "--draft", "--target", commit, "--title", merged.String(), "--notes", section(text, merged)); err != nil {
			return err
		}
	}
	if _, err := output("git", "push", "origin", commit+":refs/tags/"+merged.String()); err != nil {
		return err
	}
	if _, err := output("git", "tag", "--force", merged.String(), commit); err != nil {
		return err
	}
	fmt.Println("tagged", merged, "at", commit)
	return nil
}

// publish hands v to the workflow that publishes, when its release is still a
// draft.
func publish(v version) error {
	draft, err := output("gh", "release", "view", v.String(), "--json", "isDraft", "--jq", ".isDraft")
	if err != nil || draft != "true" {
		return err
	}
	f, err := os.OpenFile(os.Getenv("GITHUB_OUTPUT"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = fmt.Fprintf(f, "tag=%s\n", v)
	return err
}

// propose puts the next version's notes on the release branch and opens its
// pull request.
func propose(next version, changes []change, old string) error {
	notes := notes(changes)
	text := title + "## " + next.String() + "\n\n" + notes + "\n"
	if rest := strings.TrimPrefix(old, title); rest != "" {
		text += "\n" + rest
	}
	open, err := output("gh", "pr", "list", "--head", branch, "--state", "open", "--json", "number", "--jq", ".[0].number // empty")
	if err != nil {
		return err
	}
	// A push takes back the approval of the pull request's checks.
	if _, err := output("git", "fetch", "origin", branch); err == nil && open != "" {
		if now, err := output("git", "show", "FETCH_HEAD:"+changelog); err == nil && now == strings.TrimSpace(text) {
			fmt.Println("the pull request for", next, "is current")
			return nil
		}
	}
	if err := os.WriteFile(changelog, []byte(text), 0o644); err != nil {
		return err
	}
	subject := "chore(release): " + next.String()
	for _, args := range [][]string{
		{"switch", "--force-create", branch},
		{"add", changelog},
		{"commit", "--message", subject},
		{"push", "--force", "origin", branch},
	} {
		if _, err := output("git", args...); err != nil {
			return err
		}
	}
	if open == "" {
		_, err = output("gh", "pr", "create", "--head", branch, "--title", subject, "--body", notes)
	} else {
		_, err = output("gh", "pr", "edit", open, "--title", subject, "--body", notes)
	}
	fmt.Println("proposed", next)
	return err
}

type version [3]int

var semver = regexp.MustCompile(`^v(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$`)

func parseVersion(s string) (version, bool) {
	m := semver.FindStringSubmatch(s)
	if m == nil {
		return version{}, false
	}
	var v version
	for i := range v {
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			return version{}, false
		}
		v[i] = n
	}
	return v, true
}

func (v version) String() string { return fmt.Sprintf("v%d.%d.%d", v[0], v[1], v[2]) }

func (v version) less(w version) bool { return slices.Compare(v[:], w[:]) < 0 }

// successors are the versions that may follow v. The last is the next major
// version: before v1 only a person's edit of the changelog makes it.
func (v version) successors() []version {
	return []version{{v[0], v[1], v[2] + 1}, {v[0], v[1] + 1, 0}, {v[0] + 1, 0, 0}}
}

// next is the version for changes after v, and false when none calls for one.
func (v version) next(changes []change) (version, bool) {
	var bump string
	for _, c := range changes {
		switch {
		case c.breaking && v[0] > 0:
			return v.successors()[2], true
		case c.breaking, c.kind == "feat":
			bump = "minor"
		case bump == "" && slices.Contains(patchKinds, c.kind):
			bump = "patch"
		}
	}
	switch bump {
	case "minor":
		return v.successors()[1], true
	case "patch":
		return v.successors()[0], true
	}
	return v, false
}

type change struct {
	kind, scope, text string
	breaking          bool
}

var (
	header     = regexp.MustCompile(`^([A-Za-z]+)(?:\(([^()]*)\))?(!)?: +(.+)$`)
	breaking   = regexp.MustCompile(`(?m)^BREAKING[ -]CHANGE: `)
	patchKinds = []string{"fix", "perf", "revert"}
	groups     = []struct{ kind, title string }{{"feat", "Features"}, {"fix", "Bug Fixes"}, {"perf", "Performance"}, {"revert", "Reverts"}}
)

// parse reads a commit message, and reports false for one that does not
// follow Conventional Commits.
func parse(message string) (change, bool) {
	subject, body, _ := strings.Cut(message, "\n")
	m := header.FindStringSubmatch(strings.TrimSpace(subject))
	if m == nil {
		return change{}, false
	}
	return change{
		kind:     strings.ToLower(m[1]),
		scope:    m[2],
		text:     m[4],
		breaking: m[3] == "!" || breaking.MatchString(body),
	}, true
}

func notes(changes []change) string {
	var sections []string
	add := func(title string, keep func(change) bool) {
		var lines []string
		for _, c := range changes {
			if keep(c) {
				scope := ""
				if c.scope != "" {
					scope = "**" + c.scope + ":** "
				}
				lines = append(lines, "- "+scope+c.text)
			}
		}
		if len(lines) > 0 {
			sections = append(sections, "### "+title+"\n\n"+strings.Join(lines, "\n"))
		}
	}
	add("Breaking Changes", func(c change) bool { return c.breaking })
	for _, g := range groups {
		add(g.title, func(c change) bool { return c.kind == g.kind && !c.breaking })
	}
	return strings.Join(sections, "\n\n")
}

var heading = regexp.MustCompile(`(?m)^## (v\S+)$`)

// newest is the first version in the changelog.
func newest(text string) (version, bool) {
	m := heading.FindStringSubmatch(text)
	if m == nil {
		return version{}, false
	}
	return parseVersion(m[1])
}

// section is what the changelog says about v.
func section(text string, v version) string {
	at := heading.FindAllStringSubmatchIndex(text, -1)
	for i, m := range at {
		if text[m[2]:m[3]] == v.String() {
			end := len(text)
			if i+1 < len(at) {
				end = at[i+1][0]
			}
			return strings.TrimSpace(text[m[1]:end])
		}
	}
	return ""
}

// lastTag is the highest version tag in the history of HEAD, or v0.0.0.
func lastTag() (version, error) {
	out, err := output("git", "tag", "--merged", "HEAD", "--list", "v*")
	var last version
	for line := range strings.Lines(out) {
		if v, ok := parseVersion(strings.TrimSpace(line)); ok && last.less(v) {
			last = v
		}
	}
	return last, err
}

// changesSince reads the commits after v, oldest first. Commits are separated
// by NUL, which a commit message cannot contain.
func changesSince(v version) ([]change, error) {
	span := "HEAD"
	if v != (version{}) {
		span = v.String() + "..HEAD"
	}
	out, err := output("git", "log", "--first-parent", "--reverse", "-z", "--format=%B", span)
	if err != nil {
		return nil, err
	}
	var changes []change
	for message := range strings.SplitSeq(out, "\x00") {
		if c, ok := parse(message); ok {
			changes = append(changes, c)
		}
	}
	return changes, nil
}

// introducedBy is the oldest commit whose changelog has v as its newest
// version.
func introducedBy(v version) (string, error) {
	out, err := output("git", "log", "--first-parent", "--format=%H", "--", changelog)
	if err != nil {
		return "", err
	}
	found := ""
	for commit := range strings.FieldsSeq(out) {
		text, err := output("git", "show", commit+":"+changelog)
		if err != nil {
			break
		}
		if got, ok := newest(text); !ok || got != v {
			break
		}
		found = commit
	}
	if found == "" {
		return "", fmt.Errorf("no commit brought %s into %s", v, changelog)
	}
	return found, nil
}

func output(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w\n%s", name, strings.Join(args, " "), err, stderr.String())
	}
	return strings.TrimSpace(string(out)), nil
}
