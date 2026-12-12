package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/turin-dev/aven/internal/deploy"
	"github.com/turin-dev/aven/internal/store"
)

const (
	testSelfServicePath = "/api/owner/self-service"
	testStableTag       = "winter-rollout"
	testPreviewTag      = "canary-blue"
	testPublishedAt     = "2026-10-25T10:00:00Z"
)

type testGitHubRelease struct {
	Tag         string  `json:"tag_name"`
	Name        string  `json:"name"`
	Notes       string  `json:"body"`
	URL         string  `json:"html_url"`
	PublishedAt *string `json:"published_at"`
	Draft       bool    `json:"draft"`
	Prerelease  bool    `json:"prerelease"`
	Target      string  `json:"target_commitish"`
}

func publishedTestRelease(tag, at string, prerelease bool) testGitHubRelease {
	return testGitHubRelease{Tag: tag, Name: "Release " + tag, Notes: "Highlights\n\n* Change for " + tag,
		URL: "https://github.com/acme/aven/releases/tag/" + tag, PublishedAt: &at, Prerelease: prerelease, Target: "stable"}
}

// Tests replace the whole feed when GitHub changes a tag or publishes a release.
type testReleaseFeed struct {
	releases []testGitHubRelease
	pins     map[string]string
}

func singleTestRelease(tag, pin string) *testReleaseFeed {
	return &testReleaseFeed{releases: []testGitHubRelease{publishedTestRelease(tag, testPublishedAt, false)}, pins: map[string]string{tag: pin}}
}

type selfUpdateFixture struct {
	*ghFixture
	h         http.Handler
	owner     func(*http.Request)
	in        *store.Instance
	projectID string
	feed      atomic.Pointer[testReleaseFeed]
}

func newSelfUpdateFixture(t *testing.T, current string) *selfUpdateFixture {
	t.Helper()
	base, h := authServer(t) // The manager records dispatch IDs without running a deploy worker.
	_, owner := freshAccount(t, base, "owner@example.com", store.RoleOwner)
	w := req(h, "POST", testSelfServicePath, `{"repo_url":"https://github.com/acme/aven.git","branch":"stable"}`, owner)
	requireUpdateCode(t, w, 201)
	v := decodeBody[selfServiceView](t, w)
	in, err := base.st.GetInstanceFor(base.ctx, v.ServiceID, v.EnvironmentID)
	if err != nil {
		t.Fatal(err)
	}
	f := &selfUpdateFixture{ghFixture: base, h: h, owner: owner, in: in, projectID: v.ProjectID}
	if current != "" {
		f.seedCurrent(t, in, current)
	}
	f.feed.Store(singleTestRelease(testStableTag, sha('b')))
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		const repo = "/repos/acme/aven"
		feed := f.feed.Load()
		path := r.URL.Path
		if r.Method == "GET" && path == repo+"/releases" && r.URL.Query().Get("per_page") == "100" {
			page := 1
			if q := r.URL.Query().Get("page"); q != "" {
				page, _ = strconv.Atoi(q)
			}
			if page >= 1 && page <= len(feed.releases)/100+2 {
				start := min((page-1)*100, len(feed.releases))
				end := min(start+100, len(feed.releases))
				if end < len(feed.releases) {
					w.Header().Set("Link", fmt.Sprintf(`<http://%s%s?per_page=100&page=%d>; rel="next"`, r.Host, path, page+1))
				}
				json.NewEncoder(w).Encode(feed.releases[start:end])
				return
			}
		}
		if tag, ok := strings.CutPrefix(path, repo+"/commits/refs/tags/"); ok && r.Method == "GET" {
			if pin, ok := feed.pins[tag]; ok {
				fmt.Fprintf(w, `{"sha":%q,"commit":{"message":"Reviewed commit"}}`, pin)
				return
			}
		}
		t.Errorf("unexpected GitHub request %s %s", r.Method, r.URL.RequestURI())
		http.NotFound(w, r)
	}))
	t.Cleanup(gh.Close)
	f.srv.GitHubAPIBase = gh.URL
	return f
}

func (f *selfUpdateFixture) seedCurrent(t *testing.T, in *store.Instance, pin string) {
	t.Helper()
	d := &store.Deployment{ServiceID: in.ServiceID, EnvironmentID: in.EnvironmentID, InstanceID: in.ID,
		CommitSHA: &pin, Branch: &in.Branch, Trigger: "manual", Status: store.DepLive, Spec: in.Spec, ReqSpec: in.Spec}
	if err := f.st.CreateDeployment(f.ctx, d); err != nil {
		t.Fatal(err)
	}
	if err := f.st.SetInstanceStatus(f.ctx, in.ID, store.InstOnline, &d.ID); err != nil {
		t.Fatal(err)
	}
}

func requireUpdateCode(t *testing.T, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	if w.Code != want {
		t.Fatalf("HTTP %d, want %d: %s", w.Code, want, w.Body)
	}
}

// Read the fields an API client sees, including the instance and tag it will send back on apply.
type testReleaseReview struct {
	InstanceID string                `json:"instance_id"`
	Channel    string                `json:"channel"`
	Status     string                `json:"status"`
	Available  bool                  `json:"available"`
	Latest     *struct{ SHA string } `json:"latest"`
	Release    *struct {
		Tag, Name, Notes, URL string
		PublishedAt           time.Time `json:"published_at"`
	} `json:"release"`
}

func (f *selfUpdateFixture) review(t *testing.T, method, channel, status string) testReleaseReview {
	t.Helper()
	path, body := testSelfServicePath, ""
	switch method {
	case "POST":
		path += "/check"
	case "PUT":
		path += "/channel"
		body = fmt.Sprintf(`{"channel":%q}`, channel)
	}
	w := req(f.h, method, path, body, f.owner)
	requireUpdateCode(t, w, 200)
	v := decodeBody[struct {
		ServiceID string            `json:"service_id"`
		Update    testReleaseReview `json:"update"`
	}](t, w)
	u := v.Update
	if v.ServiceID != f.in.ServiceID || u.InstanceID != f.in.ID || u.Channel != channel || u.Status != status || u.Available != (status == "available") {
		t.Fatalf("%s %s: want %s/%s for %s, got %s", method, path, channel, status, f.in.ID, w.Body)
	}
	return u
}

func updateRequestBody(instanceID, channel, tag, pin string) string {
	return fmt.Sprintf(`{"instance_id":%q,"channel":%q,"tag":%q,"sha":%q}`, instanceID, channel, tag, pin)
}

func (f *selfUpdateFixture) apply(t *testing.T, instanceID, channel, tag, pin string, code int) *httptest.ResponseRecorder {
	t.Helper()
	w := req(f.h, "POST", testSelfServicePath+"/update", updateRequestBody(instanceID, channel, tag, pin), f.owner)
	requireUpdateCode(t, w, code)
	return w
}

func (f *selfUpdateFixture) acceptedID(t *testing.T, w *httptest.ResponseRecorder, pin string) string {
	t.Helper()
	requireUpdateCode(t, w, 202)
	d := decodeBody[store.Deployment](t, w)
	if d.ID == "" || d.ServiceID != f.in.ServiceID || d.EnvironmentID != f.in.EnvironmentID || d.InstanceID != f.in.ID ||
		d.Trigger != "self-update" || d.CommitSHA == nil || *d.CommitSHA != pin || d.Status != store.DepQueued || d.CreatedAt.IsZero() {
		t.Fatalf("want queued self-update of %s on %s, got %s", pin, f.in.ID, w.Body)
	}
	return d.ID
}

func (f *selfUpdateFixture) dispatchedRelease(t *testing.T, tag, pin, configuredBranch string) *store.Deployment {
	t.Helper()
	ids := f.queued()
	if len(ids) != 1 {
		t.Fatalf("want one release dispatch, got %v", ids)
	}
	d, err := f.st.GetDeployment(f.ctx, ids[0])
	if err != nil {
		t.Fatal(err)
	}
	if d.InstanceID != f.in.ID || d.Trigger != "self-update" || d.CommitSHA == nil || *d.CommitSHA != pin ||
		d.Spec.Branch != tag || d.ReqSpec.Branch != configuredBranch {
		t.Fatalf("want %s at %s with configured branch %s, got deployment %+v", tag, pin, configuredBranch, d)
	}
	return d
}

func requireRelease(t *testing.T, u testReleaseReview, want testGitHubRelease, pin string) {
	t.Helper()
	at, err := time.Parse(time.RFC3339, *want.PublishedAt)
	if err != nil {
		t.Fatal(err)
	}
	if u.Latest == nil || u.Latest.SHA != pin || u.Release == nil || u.Release.Tag != want.Tag || u.Release.Name != want.Name ||
		u.Release.Notes != want.Notes || u.Release.URL != want.URL || !u.Release.PublishedAt.Equal(at) {
		t.Fatalf("want release %+v pinned to %s, got release %+v and latest %+v", want, pin, u.Release, u.Latest)
	}
}

func TestSelfUpdateReleaseSelection(t *testing.T) {
	f := newSelfUpdateFixture(t, sha('a'))
	stable := publishedTestRelease(testStableTag, testPublishedAt, false)
	preview := publishedTestRelease(testPreviewTag, "2026-11-01T00:00:00Z", true)
	preview.Target = "experimental"
	var releases []testGitHubRelease
	for i := range 100 {
		releases = append(releases, publishedTestRelease(fmt.Sprintf("v99.%d.0", i), "2025-01-01T00:00:00Z", i%2 != 0))
	}
	releases = append(releases, preview, stable, publishedTestRelease("old-stable", "2024-01-01T00:00:00Z", false))
	for _, pre := range []bool{false, true} {
		draft := publishedTestRelease(fmt.Sprintf("draft-%t", pre), "2026-12-01T00:00:00Z", pre)
		draft.Draft = true
		unpublished := publishedTestRelease(fmt.Sprintf("unpublished-%t", pre), "", pre)
		unpublished.PublishedAt = nil
		releases = append(releases, draft, unpublished)
	}
	f.feed.Store(&testReleaseFeed{releases: releases, pins: map[string]string{stable.Tag: sha('b'), preview.Tag: sha('c')}})

	f.review(t, "GET", "stable", "unchecked")
	f.apply(t, f.in.ID, "stable", stable.Tag, sha('b'), 409)
	for _, method := range []string{"POST", "GET"} {
		requireRelease(t, f.review(t, method, "stable", "available"), stable, sha('b'))
	}
	f.review(t, "PUT", "prerelease", "unchecked")
	f.apply(t, f.in.ID, "stable", stable.Tag, sha('b'), 409)
	f.apply(t, f.in.ID, "prerelease", preview.Tag, sha('c'), 409)
	// Switching back before another check must not resurrect the original stable review.
	f.review(t, "PUT", "stable", "unchecked")
	f.apply(t, f.in.ID, "stable", stable.Tag, sha('b'), 409)
	f.review(t, "PUT", "prerelease", "unchecked")
	for _, method := range []string{"POST", "GET"} {
		requireRelease(t, f.review(t, method, "prerelease", "available"), preview, sha('c'))
	}
	if ids := f.queued(); len(ids) != 0 {
		t.Fatalf("dispatched after channel switch: %v", ids)
	}
}

func TestSelfUpdateChannelPersistsInDatabase(t *testing.T) {
	f := newSelfUpdateFixture(t, "")
	f.review(t, "PUT", "prerelease", "unchecked")
	// A separate store and server can only recover the channel from the database copy.
	path := filepath.Join(t.TempDir(), "restored.db")
	if err := f.st.BackupTo(f.ctx, path); err != nil {
		t.Fatal(err)
	}
	restored, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { restored.Close() })
	s := &Server{Store: restored, AdminPassword: f.srv.AdminPassword, SessionKey: f.srv.SessionKey, Log: f.srv.Log,
		GitHubAPIBase: f.srv.GitHubAPIBase, Deploy: &deploy.Manager{Store: restored, Cfg: deploy.Config{SelfServiceID: f.in.ServiceID}, Dispatch: f.mgr.Dispatch}}
	f.h = s.Handler()
	f.review(t, "GET", "prerelease", "unchecked")
}

func TestSelfUpdateCurrentRelease(t *testing.T) {
	for _, tc := range []struct{ name, version, deployed string }{
		{"running binary tag", testStableTag, ""},
		{"legacy deployment SHA", "", sha('b')},
		{"binary built at the release commit", "bbbbbbb", ""},
		{"legacy short build version", "bbbbbbb", sha('b')},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSelfUpdateFixture(t, tc.deployed)
			f.srv.Version = tc.version
			f.review(t, "POST", "stable", "current")
			f.review(t, "GET", "stable", "current")
			f.apply(t, f.in.ID, "stable", testStableTag, sha('b'), 409)
			if ids := f.queued(); len(ids) != 0 {
				t.Fatalf("dispatched current release: %v", ids)
			}
		})
	}
}

func TestSelfUpdateNoEligibleRelease(t *testing.T) {
	for _, channel := range []string{"stable", "prerelease"} {
		t.Run(channel, func(t *testing.T) {
			f := newSelfUpdateFixture(t, "")
			pre := channel == "prerelease"
			if pre {
				f.review(t, "PUT", channel, "unchecked")
			}
			feed := singleTestRelease("reviewed-tag", sha('b'))
			feed.releases[0].Prerelease = pre
			f.feed.Store(feed)
			f.review(t, "POST", channel, "available")
			other := publishedTestRelease("other-channel", testPublishedAt, !pre)
			draft := publishedTestRelease("draft", testPublishedAt, pre)
			draft.Draft = true
			unpublished := publishedTestRelease("unpublished", "", pre)
			unpublished.PublishedAt = nil
			for _, releases := range [][]testGitHubRelease{{other, draft, unpublished}, {}} {
				f.feed.Store(&testReleaseFeed{releases: releases})
				for _, method := range []string{"POST", "GET"} {
					u := f.review(t, method, channel, "empty")
					if u.Latest != nil || u.Release != nil {
						t.Fatalf("empty %s channel retained release %+v or commit %+v", channel, u.Release, u.Latest)
					}
				}
				f.apply(t, f.in.ID, channel, "reviewed-tag", sha('b'), 409)
			}
			if ids := f.queued(); len(ids) != 0 {
				t.Fatalf("dispatched without an eligible release: %v", ids)
			}
		})
	}
}

func TestSelfUpdateFailedTagResolutionInvalidatesReview(t *testing.T) {
	f := newSelfUpdateFixture(t, sha('a'))
	f.review(t, "POST", "stable", "available")
	f.feed.Store(singleTestRelease(testStableTag, "deadbee"))
	f.review(t, "POST", "stable", "error")
	f.review(t, "GET", "stable", "error")
	f.apply(t, f.in.ID, "stable", testStableTag, sha('b'), 409)
	if ids := f.queued(); len(ids) != 0 {
		t.Fatalf("dispatched after failed tag resolution: %v", ids)
	}
}

func TestSelfUpdateApplyRequiresReviewedRelease(t *testing.T) {
	f := newSelfUpdateFixture(t, sha('a'))
	f.review(t, "POST", "stable", "available")
	for _, key := range []string{"instance_id", "channel", "tag", "sha"} {
		t.Run("missing "+key, func(t *testing.T) {
			fields := map[string]string{"instance_id": f.in.ID, "channel": "stable", "tag": testStableTag, "sha": sha('b')}
			delete(fields, key)
			body, err := json.Marshal(fields)
			if err != nil {
				t.Fatal(err)
			}
			requireUpdateCode(t, req(f.h, "POST", testSelfServicePath+"/update", string(body), f.owner), 400)
		})
	}
	requireUpdateCode(t, req(f.h, "POST", testSelfServicePath+"/update", "{", f.owner), 400)
	for _, pin := range []string{"deadbee", sha('x'), sha('b') + "b"} {
		f.apply(t, f.in.ID, "stable", testStableTag, pin, 400)
	}
	f.apply(t, f.in.ID, "nightly", testStableTag, sha('b'), 400)
	f.apply(t, store.NewID("ins"), "stable", testStableTag, sha('b'), 409)
	f.apply(t, f.in.ID, "prerelease", testStableTag, sha('b'), 409)
	f.apply(t, f.in.ID, "stable", "other-tag", sha('b'), 409)
	f.apply(t, f.in.ID, "stable", testStableTag, sha('c'), 409)
	requireUpdateCode(t, req(f.h, "PUT", testSelfServicePath+"/channel", `{"channel":"nightly"}`, f.owner), 400)
	f.review(t, "GET", "stable", "available")
	if ids := f.queued(); len(ids) != 0 {
		t.Fatalf("dispatched an unreviewed release: %v", ids)
	}
}

func TestSelfUpdateNewCheckReplacesReviewedRelease(t *testing.T) {
	for _, tc := range []struct{ name, tag, pin string }{
		{"tag moved to a new commit", testStableTag, sha('c')},
		{"new tag at the same commit", "spring-rollout", sha('b')},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSelfUpdateFixture(t, "")
			f.review(t, "POST", "stable", "available")
			feed := singleTestRelease(tc.tag, tc.pin)
			f.feed.Store(feed)
			requireRelease(t, f.review(t, "POST", "stable", "available"), feed.releases[0], tc.pin)
			f.apply(t, f.in.ID, "stable", testStableTag, sha('b'), 409)
			id := f.acceptedID(t, f.apply(t, f.in.ID, "stable", tc.tag, tc.pin, 202), tc.pin)
			if ids := f.queued(); len(ids) != 1 || ids[0] != id {
				t.Fatalf("dispatched %v, want only %s", ids, id)
			}
		})
	}
}

func TestSelfUpdateConcurrentReleaseApplyPinsReviewedCommit(t *testing.T) {
	f := newSelfUpdateFixture(t, "")
	u := f.review(t, "POST", "stable", "available")
	requireRelease(t, u, publishedTestRelease(testStableTag, testPublishedAt, false), sha('b'))
	body := updateRequestBody(u.InstanceID, u.Channel, u.Release.Tag, u.Latest.SHA)
	// GitHub now resolves the same tag to another commit. The owner has not checked again.
	f.feed.Store(singleTestRelease(testStableTag, sha('c')))
	requireRelease(t, f.review(t, "GET", "stable", "available"), publishedTestRelease(testStableTag, testPublishedAt, false), sha('b'))
	f.apply(t, f.in.ID, "stable", testStableTag, sha('c'), 409)
	const attempts = 8
	var ready, done sync.WaitGroup
	ready.Add(attempts)
	start := make(chan struct{})
	responses := make([]*httptest.ResponseRecorder, attempts)
	for i := range responses {
		done.Go(func() {
			ready.Done()
			<-start
			responses[i] = req(f.h, "POST", testSelfServicePath+"/update", body, f.owner)
		})
	}
	ready.Wait()
	close(start)
	done.Wait()
	id := f.acceptedID(t, responses[0], sha('b'))
	for _, w := range responses[1:] {
		if other := f.acceptedID(t, w, sha('b')); other != id {
			t.Fatalf("concurrent retries returned deployments %s and %s", id, other)
		}
	}
	// An in-flight retry still has to present the correct tag and channel.
	f.apply(t, f.in.ID, "stable", "other-tag", sha('b'), 409)
	f.apply(t, f.in.ID, "prerelease", testStableTag, sha('b'), 409)
	if d := f.dispatchedRelease(t, testStableTag, sha('b'), "stable"); d.ID != id {
		t.Fatalf("response ID %s differs from dispatched ID %s", id, d.ID)
	}
	deps, err := f.st.ListDeployments(f.ctx, f.in.ID, attempts+1)
	if err != nil {
		t.Fatal(err)
	}
	if len(deps) != 1 {
		t.Fatalf("%d retries created %d deployments, want 1", attempts, len(deps))
	}
}

func TestSelfUpdateReleaseReviewBoundToTarget(t *testing.T) {
	for _, change := range []string{"repository", "current commit", "default instance"} {
		t.Run(change, func(t *testing.T) {
			f := newSelfUpdateFixture(t, sha('a'))
			f.review(t, "POST", "stable", "available")
			original := f.in.ID
			switch change {
			case "repository":
				repo := "https://github.com/acme/another-fork"
				f.in.RepoURL = &repo
				if err := f.st.UpdateInstanceConfig(f.ctx, f.in); err != nil {
					t.Fatal(err)
				}
			case "current commit":
				f.seedCurrent(t, f.in, sha('c'))
			case "default instance":
				p, err := f.st.GetProject(f.ctx, f.projectID)
				if err != nil {
					t.Fatal(err)
				}
				env := &store.Environment{ProjectID: p.ID, Name: "standby"}
				if err := f.st.CreateEnvironment(f.ctx, env); err != nil {
					t.Fatal(err)
				}
				f.in = &store.Instance{ServiceID: f.in.ServiceID, EnvironmentID: env.ID, Spec: f.in.Spec}
				if err := f.st.CreateInstance(f.ctx, f.in); err != nil {
					t.Fatal(err)
				}
				f.seedCurrent(t, f.in, sha('a'))
				p.DefaultEnvironmentID = env.ID
				if err := f.st.UpdateProject(f.ctx, p); err != nil {
					t.Fatal(err)
				}
			}
			f.review(t, "GET", "stable", "unchecked")
			f.apply(t, original, "stable", testStableTag, sha('b'), 409)
			if f.in.ID != original {
				f.apply(t, f.in.ID, "stable", testStableTag, sha('b'), 409)
			}
			if ids := f.queued(); len(ids) != 0 {
				t.Fatalf("dispatched stale target: %v", ids)
			}
		})
	}
}

func TestSelfUpdateBranchChangePreservesReviewedRelease(t *testing.T) {
	f := newSelfUpdateFixture(t, sha('a'))
	f.review(t, "POST", "stable", "available")
	path := fmt.Sprintf("/api/services/%s/instances/%s", f.in.ServiceID, f.in.EnvironmentID)
	requireUpdateCode(t, req(f.h, "PATCH", path, `{"branch":"next"}`, f.owner), 200)
	requireRelease(t, f.review(t, "GET", "stable", "available"), publishedTestRelease(testStableTag, testPublishedAt, false), sha('b'))
	id := f.acceptedID(t, f.apply(t, f.in.ID, "stable", testStableTag, sha('b'), 202), sha('b'))
	if d := f.dispatchedRelease(t, testStableTag, sha('b'), "next"); d.ID != id {
		t.Fatalf("dispatched %s, apply returned %s", d.ID, id)
	}
}

func TestSelfUpdateManualDeployBootstrapsCurrentTag(t *testing.T) {
	f := newSelfUpdateFixture(t, "")
	f.srv.Version = testStableTag
	feed := singleTestRelease(testStableTag, sha('b'))
	preview := publishedTestRelease(testPreviewTag, testPublishedAt, true)
	feed.releases = append(feed.releases, preview)
	feed.pins[preview.Tag] = sha('b')
	f.feed.Store(feed)

	// The running binary already has the selected release, but has no managed deployment yet.
	path := fmt.Sprintf("/api/services/%s/instances/%s/deploy", f.in.ServiceID, f.in.EnvironmentID)
	w := req(f.h, "POST", path, `{"force_build":true}`, f.owner)
	id := f.acceptedID(t, w, sha('b'))
	d := f.dispatchedRelease(t, testStableTag, sha('b'), "stable")
	if d.ID != id || !d.ForceBuild {
		t.Fatalf("bootstrap deploy returned %s, dispatched %s with force_build=%t", id, d.ID, d.ForceBuild)
	}
	// Record the simulated cutover. A different release tag at the same SHA is still installable.
	if err := f.st.SetDeploymentStatus(f.ctx, id, store.DepLive); err != nil {
		t.Fatal(err)
	}
	if err := f.st.SetInstanceStatus(f.ctx, f.in.ID, store.InstOnline, &id); err != nil {
		t.Fatal(err)
	}
	f.review(t, "GET", "stable", "current")
	f.review(t, "PUT", "prerelease", "unchecked")
	requireRelease(t, f.review(t, "POST", "prerelease", "available"), preview, sha('b'))
	w = f.apply(t, f.in.ID, "prerelease", preview.Tag, sha('b'), 202)
	if next := f.acceptedID(t, w, sha('b')); next == id {
		t.Fatalf("installing a different tag reused the completed deployment %s", id)
	}
}

// A settings save with deploy=true must not install a release the owner has not reviewed.
func TestSelfUpdatePatchAndDeployRefusesUnreviewedRelease(t *testing.T) {
	f := newSelfUpdateFixture(t, sha('a'))
	feed := singleTestRelease(testStableTag, sha('b'))
	feed.releases = append(feed.releases, publishedTestRelease(testPreviewTag, testPublishedAt, true))
	feed.pins[testPreviewTag] = sha('c')
	f.feed.Store(feed)
	f.review(t, "PUT", "prerelease", "unchecked")
	path := fmt.Sprintf("/api/services/%s/instances/%s?deploy=true", f.in.ServiceID, f.in.EnvironmentID)
	w := req(f.h, "PATCH", path, `{"branch":"workbench"}`, f.owner)
	requireUpdateCode(t, w, 409)
	if !strings.Contains(w.Body.String(), testPreviewTag) {
		t.Fatalf("the refusal should name the release to review: %s", w.Body)
	}
	if ids := f.queued(); len(ids) != 0 {
		t.Fatalf("dispatched an unreviewed release: %v", ids)
	}
	// The reviewed path still installs it.
	requireRelease(t, f.review(t, "POST", "prerelease", "available"), publishedTestRelease(testPreviewTag, testPublishedAt, true), sha('c'))
	f.acceptedID(t, f.apply(t, f.in.ID, "prerelease", testPreviewTag, sha('c'), 202), sha('c'))
	f.dispatchedRelease(t, testPreviewTag, sha('c'), "workbench")
}

// goLive records a simulated cutover: the deployment is live and current, with an image when it has none yet.
func (f *selfUpdateFixture) goLive(t *testing.T, id string) {
	t.Helper()
	d, err := f.st.GetDeployment(f.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if d.Image == nil {
		img := "aven/self:" + id
		d.Image = &img
		if err := f.st.UpdateDeployment(f.ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.st.SetDeploymentStatus(f.ctx, id, store.DepLive); err != nil {
		t.Fatal(err)
	}
	if err := f.st.SetInstanceStatus(f.ctx, f.in.ID, store.InstOnline, &id); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.dispatched = nil // later assertions only see what comes after this cutover
	f.mu.Unlock()
}

// After a release is installed, Deploy rebuilds that release even when a newer one has been published since,
// also after the release image was redeployed (Save and deploy) or rolled back under another trigger.
func TestSelfUpdateManualDeployPinsInstalledRelease(t *testing.T) {
	f := newSelfUpdateFixture(t, "")
	f.review(t, "POST", "stable", "available")
	built := f.acceptedID(t, f.apply(t, f.in.ID, "stable", testStableTag, sha('b'), 202), sha('b'))
	f.goLive(t, built)

	newer := publishedTestRelease("spring-rollout", "2026-11-01T10:00:00Z", false)
	feed := singleTestRelease(testStableTag, sha('b'))
	feed.releases = append([]testGitHubRelease{newer}, feed.releases...)
	feed.pins[newer.Tag] = sha('d')
	f.feed.Store(feed)

	deployPath := fmt.Sprintf("/api/services/%s/instances/%s/deploy", f.in.ServiceID, f.in.EnvironmentID)
	requirePinned := func(step string, previous string) string {
		t.Helper()
		w := req(f.h, "POST", deployPath, `{"force_build":true}`, f.owner)
		if w.Code != 202 {
			t.Fatalf("%s: Deploy returned HTTP %d: %s", step, w.Code, w.Body)
		}
		next := f.acceptedID(t, w, sha('b'))
		d := f.dispatchedRelease(t, testStableTag, sha('b'), "stable")
		if d.ID != next || d.ID == previous || !d.ForceBuild {
			t.Fatalf("%s: redeploy returned %s, dispatched %+v", step, next, d)
		}
		// End it so the next step's Deploy is not answered with this queued deployment.
		if err := f.st.SetDeploymentStatus(f.ctx, next, store.DepRemoved); err != nil {
			t.Fatal(err)
		}
		f.mu.Lock()
		f.dispatched = nil
		f.mu.Unlock()
		return next
	}
	requirePinned("after the release build", built)

	for _, action := range []string{"redeploy", "rollback"} {
		w := req(f.h, "POST", fmt.Sprintf("/api/deployments/%s/%s", built, action), ``, f.owner)
		requireUpdateCode(t, w, 202)
		copied := decodeBody[store.Deployment](t, w)
		if copied.Trigger != action {
			t.Fatalf("%s recorded trigger %q", action, copied.Trigger)
		}
		f.goLive(t, copied.ID)
		requirePinned("after "+action, copied.ID)
	}
}

func TestSelfUpdateOtherDeploymentInProgress(t *testing.T) {
	t.Run("supersedes a branch push still waiting for CI", func(t *testing.T) {
		f := newSelfUpdateFixture(t, "")
		f.review(t, "POST", "stable", "available")
		previous := &store.Deployment{InstanceID: f.in.ID, ServiceID: f.in.ServiceID, EnvironmentID: f.in.EnvironmentID,
			Trigger: "github", Status: store.DepWaiting, Spec: f.in.Spec}
		if err := f.st.CreateDeployment(f.ctx, previous); err != nil {
			t.Fatal(err)
		}
		f.apply(t, f.in.ID, "stable", testStableTag, sha('b'), 202)
		ended, err := f.st.GetDeployment(f.ctx, previous.ID)
		if err != nil || ended.Status != store.DepRemoved {
			t.Fatalf("superseded CI deployment: %+v, %v", ended, err)
		}
	})
	for _, tc := range []struct{ trigger, pin string }{{"manual", sha('b')}, {"self-update", sha('c')}} {
		t.Run(tc.trigger, func(t *testing.T) {
			f := newSelfUpdateFixture(t, "")
			f.review(t, "POST", "stable", "available")
			spec := f.in.Spec
			spec.Branch = testStableTag
			pending := &store.Deployment{InstanceID: f.in.ID, ServiceID: f.in.ServiceID, EnvironmentID: f.in.EnvironmentID,
				Trigger: tc.trigger, Status: store.DepBuilding, CommitSHA: &tc.pin, Branch: &spec.Branch, Spec: spec, ReqSpec: f.in.Spec}
			if err := f.st.CreateDeployment(f.ctx, pending); err != nil {
				t.Fatal(err)
			}
			f.apply(t, f.in.ID, "stable", testStableTag, sha('b'), 409)
			if ids := f.queued(); len(ids) != 0 {
				t.Fatalf("dispatched during another build: %v", ids)
			}
		})
	}
}

func TestSelfUpdateReleaseAccess(t *testing.T) {
	f := newSelfUpdateFixture(t, "")
	f.review(t, "POST", "stable", "available")
	_, admin := freshAccount(t, f.ghFixture, "operator@example.com", store.RoleAdmin)
	routes := []struct{ method, suffix, body string }{
		{"GET", "", ""}, {"POST", "/check", ""}, {"PUT", "/channel", `{"channel":"prerelease"}`},
		{"POST", "/update", updateRequestBody(f.in.ID, "stable", testStableTag, sha('b'))},
	}
	for _, route := range routes {
		path := testSelfServicePath + route.suffix
		requireUpdateCode(t, req(f.h, route.method, path, route.body, nil), 401)
		requireUpdateCode(t, req(f.h, route.method, path, route.body, admin), 403)
	}
	f.srv.DisableSelfService = true // Native Windows service mode chooses its handlers at registration.
	h := f.srv.Handler()
	for _, route := range routes[1:] {
		requireUpdateCode(t, req(h, route.method, testSelfServicePath+route.suffix, route.body, f.owner), 501)
	}
	if ids := f.queued(); len(ids) != 0 {
		t.Fatalf("dispatched through a restricted route: %v", ids)
	}
}
