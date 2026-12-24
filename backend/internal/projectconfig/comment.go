package projectconfig

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"app/internal/apiwrite"
	"app/internal/gitsource"
	"app/internal/phpvalue"
)

var (
	codeBreak = regexp.MustCompile("[`|\\s\\v]+")
	space     = regexp.MustCompile(`[\s\v]+`)
	markup    = regexp.MustCompile("[\\\\`*_\\[\\]<>|~!#]")
)

// CommentPlan is CommentConfigPlanJob: it plans the file of a pull request and writes the plan as one comment on it.
// Nothing is stored or applied. The comment has keys and kinds of changes, never values.
func CommentPlan(u *apiwrite.Unit, linkID, pullRequest int64, head string) error {
	link, err := loadLink(u, linkID)
	if err != nil || link == nil || link.Raw("source_type") != `App\Models\GithubApp` {
		return err
	}
	var project string
	if err := u.Tx.QueryRowContext(u.Ctx, "SELECT name FROM projects WHERE id=$1", link.Environment.Raw("project_id")).Scan(&project); err != nil {
		return err
	}
	repo := link.newCheckout(u, head)
	place, err := repo.credentials.Locate(u.Ctx, repo.app)
	if err != nil || place.Source == nil {
		return err
	}
	body, unchanged := repo.commentBody(u)
	if err := u.Ctx.Err(); err != nil {
		return err
	}
	if err := u.Restart(); err != nil {
		return err
	}
	client := repo.credentials.Client
	source, err := repo.credentials.Github(u.Ctx, place.Source)
	if err != nil {
		return err
	}
	marker := "<!-- coolify-config-plan:" + link.UUID() + " -->"
	body = marker + "\n### coolify.json plan for " + project + " / " + link.Environment.Text("name") + "\n\nCommit `" + head[:min(7, len(head))] +
		"`. Nothing is applied until the pull request is merged.\n\n" + body

	repository := "/repos/" + gitsource.Slug(link.Text("repository")) + "/issues/"
	comments := fmt.Sprint(repository, pullRequest, "/comments")
	list, _, err := client.GithubAPI(u.Ctx, source, comments+"?per_page=100", "get", nil, true, 0)
	if err != nil {
		return err
	}
	content := apiwrite.M("body", body)
	entries, _ := list.([]any)
	for _, entry := range entries {
		if comment, ok := entry.(*apiwrite.Map); ok && strings.HasPrefix(apiwrite.String(comment.Get("body")), marker) {
			_, _, err := client.GithubAPI(u.Ctx, source, repository+"comments/"+apiwrite.String(comment.Get("id")), "patch", content, true, 0)
			return err
		}
	}
	// A plan without changes only updates an earlier comment, so not every pull request gets one comment per link.
	if unchanged {
		return nil
	}
	_, _, err = client.GithubAPI(u.Ctx, source, comments, "post", content, true, 0)
	return err
}

func (c *checkout) commentBody(u *apiwrite.Unit) (body string, unchanged bool) {
	const unread = "Coolify could not read coolify.json of this pull request."
	l := c.link
	file, err := c.read(u)
	if err != nil {
		return unread, false
	}
	if file.Missing {
		return "coolify.json was not found at `" + l.Text("file_path") + "`.", false
	}
	environment, err := l.Resolve(u, file.Contents)
	var plan *Plan
	if err == nil {
		plan, err = WithoutActor(u, l).Plan(environment)
	}
	var problems Problems
	switch {
	case errors.As(err, &problems):
		lines := make([]string, len(problems))
		for i, problem := range problems {
			path := problem.Path
			if path == "" || path == "0" {
				path = "file"
			}
			lines[i] = "- " + code(path) + ": " + markup.ReplaceAllString(space.ReplaceAllString(problem.Message, " "), `\$0`)
		}
		return "The file is not valid:\n\n" + strings.Join(lines, "\n"), false
	case err != nil:
		return unread, false
	}
	return plan.comment(), len(plan.Changes) == 0 && len(plan.Errors) == 0
}

func (p *Plan) comment() string {
	var lines []string
	if len(p.Errors) > 0 {
		lines = append(lines, "**The plan has errors:**")
		for _, problem := range p.Errors {
			lines = append(lines, "- "+code(problem.Path))
		}
		lines = append(lines, "See the details on the `Config as code` page of the environment.", "")
	}
	if len(p.Changes) == 0 {
		lines = append(lines, "No changes.")
	} else {
		lines = append(lines, "| Resource | Change | Setting |", "| --- | --- | --- |")
		for _, change := range p.Changes {
			kind, setting := change.Kind, "-"
			if change.Destructive {
				kind += " (destructive)"
			}
			if change.Path != "" {
				setting = code(change.Path)
			}
			lines = append(lines, "| "+code(change.Key)+" | "+kind+" | "+setting+" |")
		}
	}
	if p.Destructive() {
		lines = append(lines, "", "Destructive changes wait for approval in Coolify after the merge.")
	}
	return strings.Join(lines, "\n")
}

// code shows a key or a path of the pull request as inline code, without backticks, pipes and line breaks.
func code(text string) string {
	text = strings.Trim(codeBreak.ReplaceAllString(text, " "), " \x00")
	if short := phpvalue.Limit(text, 200); short != text {
		text = short + "..."
	}
	return "`" + text + "`"
}
