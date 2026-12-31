package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// githubAPI answers when a commit reached a branch. A check can point a build
// at its own server with -ldflags "-X".
var githubAPI = "https://api.github.com"

// errNoPushLog means nobody but the author can date a commit: the source is
// not a public GitHub repository, or GitHub recorded no push that brought it.
var errNoPushLog = errors.New("no public push log")

const (
	noCommit = "0000000000000000000000000000000000000000"
	// maxPushPages bounds the walk through a busy branch, 100 pushes a page.
	maxPushPages = 10
)

// branchPush is one entry of GitHub's activity log: a push, merge or force
// push that moved a branch from Before to After at a time GitHub set.
type branchPush struct {
	Before    string    `json:"before"`
	After     string    `json:"after"`
	Timestamp time.Time `json:"timestamp"`
}

var nextPageLink = regexp.MustCompile(`<([^>]+)>;\s*rel="next"`)

// walkPushes hands visit the recorded pushes to the branch of src, newest
// first, until visit returns true or the log ends. A log longer than
// maxPushPages counts as none, because its older part stays unread.
func walkPushes(src externalSkillSource, visit func(branchPush) bool) error {
	slug := githubSlug(src.URL)
	if slug == "" {
		return errNoPushLog
	}
	next := githubAPI + "/repos/" + slug + "/activity?per_page=100&ref=" + url.QueryEscape("refs/heads/"+src.Branch)
	for page := 0; page < maxPushPages && next != ""; page++ {
		var pushes []branchPush
		link, err := getGitHub(next, &pushes)
		if err != nil {
			return err
		}
		for _, p := range pushes {
			if visit(p) {
				return nil
			}
		}
		next = ""
		if m := nextPageLink.FindStringSubmatch(link); m != nil {
			next = m[1]
		}
	}
	if next != "" {
		return errNoPushLog
	}
	return nil
}

// commitPushedAt is when GitHub recorded commit as the head of the branch of
// src. The commit's own dates are never used: whoever makes it sets them.
func commitPushedAt(src externalSkillSource, commit string) (time.Time, error) {
	var at time.Time
	logged := false
	err := walkPushes(src, func(p branchPush) bool {
		logged = true
		if p.After == commit {
			at = p.Timestamp
		}
		return !at.IsZero()
	})
	if err != nil || !at.IsZero() {
		return at, err
	}
	if logged {
		return at, errNoPushLog
	}
	// GitHub keeps the log since March 2023, so it is empty for a branch that
	// has been quiet for longer, for a tag and for an untouched fork. Nothing in
	// the repository is newer than its last push, or than the fork itself.
	var repo struct {
		CreatedAt time.Time `json:"created_at"`
		PushedAt  time.Time `json:"pushed_at"`
	}
	if _, err := getGitHub(githubAPI+"/repos/"+githubSlug(src.URL), &repo); err != nil {
		return at, err
	}
	if repo.PushedAt.IsZero() {
		return at, errNoPushLog
	}
	if repo.CreatedAt.After(repo.PushedAt) {
		return repo.CreatedAt, nil
	}
	return repo.PushedAt, nil
}

// branchHeadAt is the commit the branch of src stood on at that time by
// GitHub's push log, or "" when the branch did not exist yet.
func branchHeadAt(src externalSkillSource, at time.Time) (string, error) {
	head, found := "", false
	var oldest branchPush
	err := walkPushes(src, func(p branchPush) bool {
		oldest = p
		if !p.Timestamp.After(at) {
			head, found = p.After, true
		}
		return found
	})
	if err != nil {
		return "", err
	}
	// A log that starts later than its branch, as in a fork, does not say when
	// the commit under its first push arrived.
	if !found && oldest.Before != noCommit {
		return "", errNoPushLog
	}
	if head == noCommit {
		return "", nil
	}
	return head, nil
}

// getGitHub reads a public GitHub API document and returns its Link header. No
// token is sent, so a private repository answers like a missing one.
func getGitHub(endpoint string, target any) (string, error) {
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Get(endpoint)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound, http.StatusUnavailableForLegalReasons:
		return "", errNoPushLog
	default:
		return "", fmt.Errorf("GitHub returned %s", strings.TrimSpace(resp.Status))
	}
	return resp.Header.Get("Link"), json.NewDecoder(resp.Body).Decode(target)
}
