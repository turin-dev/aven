package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/turin-dev/aven/internal/deploy"
	"github.com/turin-dev/aven/internal/node"
	"github.com/turin-dev/aven/internal/platform"
	"github.com/turin-dev/aven/internal/store"
)

// Self updates track published releases in the owner's selected channel.

const (
	settingSelfUpdate  = "self_update"
	settingSelfChannel = "self_update_channel"
	channelStable      = "stable"
	channelPrerelease  = "prerelease"
	updateUnchecked    = "unchecked"
	updateAvailable    = "available"
	updateCurrent      = "current"
	updateEmpty        = "empty"
	updateError        = "error"
)

// selfUpdateInterval은 확인 주기다(AVEN_SELF_UPDATE_INTERVAL, 기본 30분, off면 끈다).
func selfUpdateInterval() time.Duration {
	v := strings.TrimSpace(platform.Env("SELF_UPDATE_INTERVAL"))
	if strings.EqualFold(v, "off") {
		return 0
	}
	if d, err := time.ParseDuration(v); err == nil && d >= time.Minute {
		return d
	}
	return 30 * time.Minute
}

type selfUpdateCommit struct {
	SHA     string    `json:"sha"`
	Message string    `json:"message"` // 첫 줄
	Author  string    `json:"author"`
	At      time.Time `json:"at"`
}

// selfUpdate는 마지막 확인 결과다(settings.self_update). Available은 읽을 때 지금 배포와 다시 비교한다.
type selfUpdate struct {
	Channel    string            `json:"channel"`
	Release    *selfRelease      `json:"release,omitempty"`
	CurrentTag string            `json:"current_tag,omitempty"`
	Status     string            `json:"status"`
	InstanceID string            `json:"instance_id"`
	CheckedAt  time.Time         `json:"checked_at"`
	Repo       string            `json:"repo"`
	Branch     string            `json:"branch"`
	Latest     *selfUpdateCommit `json:"latest,omitempty"`
	CurrentSHA string            `json:"current_sha,omitempty"` // 확인할 때 배포돼 있던 커밋
	Behind     int               `json:"behind"`                // Kept at zero for older dashboards.
	Error      string            `json:"error,omitempty"`
	Notified   string            `json:"notified,omitempty"` // 활동 기록에 알린 릴리스 태그
	Available  bool              `json:"available"`
	Interval   string            `json:"interval"`
}

var githubRepoRe = regexp.MustCompile(`^(?:https://github\.com/|git@github\.com:|ssh://git@github\.com/)([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+?)(?:\.git)?/?$`)

type selfRelease struct {
	Tag         string    `json:"tag"`
	Name        string    `json:"name"`
	Notes       string    `json:"notes"`
	URL         string    `json:"url"`
	PublishedAt time.Time `json:"published_at"`
}

type selfRevision struct{ sha, tag string }

var errNoSelfService = errors.New("self service is not set")

// selfTarget은 self 서비스와 그 기본 환경 인스턴스, 지금 배포된 커밋이다.
func (s *Server) selfTarget(ctx context.Context) (*store.Service, *store.Instance, selfRevision, error) {
	id := s.selfServiceID()
	if id == "" {
		return nil, nil, selfRevision{}, errNoSelfService
	}
	svc, err := s.Store.GetService(ctx, id)
	if err != nil {
		return nil, nil, selfRevision{}, err
	}
	p, err := s.Store.GetProject(ctx, svc.ProjectID)
	if err != nil {
		return nil, nil, selfRevision{}, err
	}
	in, err := s.Store.GetInstanceFor(ctx, svc.ID, p.DefaultEnvironmentID)
	if err != nil {
		return nil, nil, selfRevision{}, err
	}
	cur := selfRevision{tag: s.Version}
	if in.CurrentDeploymentID != nil {
		d, err := s.Store.GetDeployment(ctx, *in.CurrentDeploymentID)
		if err != nil {
			return nil, nil, selfRevision{}, err
		}
		if d.CommitSHA != nil {
			cur.sha = *d.CommitSHA
			release, err := s.isReleaseDeployment(ctx, in, d)
			if err != nil {
				return nil, nil, selfRevision{}, err
			}
			if release {
				cur.tag = *d.Branch
			} else if cur.tag == "dev" || (len(cur.tag) >= 7 && strings.HasPrefix(cur.sha, cur.tag)) {
				cur.tag = "" // Older source builds embedded the short SHA.
			}
		}
	}
	return svc, in, cur, nil
}

func (s *Server) loadSelfUpdate(ctx context.Context) *selfUpdate {
	var u selfUpdate
	v, err := s.Store.GetSetting(ctx, settingSelfUpdate)
	if err != nil || json.Unmarshal([]byte(v), &u) != nil {
		return &selfUpdate{}
	}
	return &u
}

func (s *Server) selfChannel(ctx context.Context) (string, error) {
	v, err := s.Store.GetSetting(ctx, settingSelfChannel)
	if errors.Is(err, store.ErrNotFound) {
		return channelStable, nil
	}
	return v, err
}

func uncheckedSelfUpdate(in *store.Instance, cur selfRevision, channel string) *selfUpdate {
	u := &selfUpdate{Status: updateUnchecked, Channel: channel, InstanceID: in.ID, Branch: in.Branch, CurrentSHA: cur.sha, CurrentTag: cur.tag, Interval: "off"}
	if in.RepoURL != nil {
		u.Repo = *in.RepoURL
	}
	if d := selfUpdateInterval(); d > 0 {
		u.Interval = d.String()
	}
	return u
}

func (u *selfUpdate) installed(cur selfRevision) bool {
	if u.Release == nil || u.Latest == nil {
		return false
	}
	if cur.sha == "" {
		return cur.tag == u.Release.Tag || (len(cur.tag) >= 7 && strings.HasPrefix(u.Latest.SHA, cur.tag))
	}
	return cur.sha == u.Latest.SHA && (cur.tag == "" || cur.tag == u.Release.Tag)
}

func (s *Server) selfUpdateView(ctx context.Context) *selfUpdate {
	_, in, cur, err := s.selfTarget(ctx)
	if err != nil {
		return &selfUpdate{Status: updateError, Error: err.Error()}
	}
	channel, err := s.selfChannel(ctx)
	if err != nil {
		return &selfUpdate{Status: updateError, Error: err.Error()}
	}
	return s.reviewedSelfUpdate(ctx, in, cur, channel)
}

func (s *Server) reviewedSelfUpdate(ctx context.Context, in *store.Instance, cur selfRevision, channel string) *selfUpdate {
	fresh := uncheckedSelfUpdate(in, cur, channel)
	u := s.loadSelfUpdate(ctx)
	// An older server cached branch commits here. Only a release check can authorize an update.
	if u.InstanceID != in.ID || u.Repo != fresh.Repo || u.Channel != channel || u.Status == "" {
		return fresh
	}
	if u.Error == "" && u.installed(cur) {
		u.Status, u.CurrentSHA, u.CurrentTag = updateCurrent, cur.sha, cur.tag
	} else if u.CurrentSHA != cur.sha || u.CurrentTag != cur.tag {
		return fresh
	}
	u.Branch, u.Interval = fresh.Branch, fresh.Interval
	u.Available = u.Status == updateAvailable && u.Release != nil && u.Latest != nil && u.Error == ""
	return u
}

func (s *Server) checkSelfUpdate(ctx context.Context) (*selfUpdate, error) {
	s.selfCheckMu.Lock()
	defer s.selfCheckMu.Unlock()
	svc, in, cur, err := s.selfTarget(ctx)
	if err != nil {
		return nil, err
	}
	channel, err := s.selfChannel(ctx)
	if err != nil {
		return nil, err
	}
	u := uncheckedSelfUpdate(in, cur, channel)
	u.CheckedAt = time.Now().UTC()
	if err := s.fetchSelfUpdate(ctx, svc.ProjectID, u); err != nil {
		u.Status, u.Error = updateError, err.Error()
	} else if u.installed(cur) {
		u.Status = updateCurrent
	}
	// A slow GitHub request must not overwrite a selection changed in another tab.
	s.selfUpdateMu.Lock()
	defer s.selfUpdateMu.Unlock()
	view := s.selfUpdateView(ctx)
	if view.Channel != channel || view.InstanceID != in.ID || view.Repo != u.Repo || view.CurrentSHA != cur.sha || view.CurrentTag != cur.tag {
		return view, nil
	}
	u.Notified = view.Notified
	u.Available = u.Status == updateAvailable
	notify := u.Available && s.Events != nil && u.Release.Tag != u.Notified
	if notify {
		u.Notified = u.Release.Tag
	}
	b, err := json.Marshal(u)
	if err != nil {
		return nil, err
	}
	if err := s.Store.SetSetting(ctx, settingSelfUpdate, string(b)); err != nil {
		return nil, err
	}
	if notify {
		s.Events.Emit(ctx, svc.ProjectID, &in.EnvironmentID, &svc.ID, "aven.update_available", "aven-server 릴리스: "+u.Release.Tag)
	}
	return u, nil
}

func (s *Server) fetchSelfUpdate(ctx context.Context, projectID string, u *selfUpdate) error {
	m := githubRepoRe.FindStringSubmatch(strings.TrimSpace(u.Repo))
	if m == nil {
		return errors.New("GitHub 저장소만 업데이트를 확인할 수 있습니다")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	repo := url.PathEscape(m[1]) + "/" + url.PathEscape(m[2])
	base := "/repos/" + repo
	token := s.Deploy.ProjectGitHubToken(ctx, projectID)
	// GitHub permits backdated tags and publishing a draft later. Choose by publication time across pages.
	var selectedID int64
	for page := 1; ; page++ {
		var releases []struct {
			ID          int64     `json:"id"`
			Tag         string    `json:"tag_name"`
			Name        string    `json:"name"`
			Notes       string    `json:"body"`
			PublishedAt time.Time `json:"published_at"`
			Draft       bool      `json:"draft"`
			Prerelease  bool      `json:"prerelease"`
		}
		path := fmt.Sprintf("%s/releases?per_page=100&page=%d", base, page)
		if err := s.githubJSON(ctx, token, path, &releases); err != nil {
			return err
		}
		for _, r := range releases {
			if r.Draft || r.Tag == "" || r.PublishedAt.IsZero() || r.Prerelease != (u.Channel == channelPrerelease) {
				continue
			}
			if u.Release == nil || r.PublishedAt.After(u.Release.PublishedAt) || (r.PublishedAt.Equal(u.Release.PublishedAt) && r.ID > selectedID) {
				u.Release = &selfRelease{Tag: r.Tag, Name: r.Name, Notes: r.Notes, PublishedAt: r.PublishedAt,
					URL: "https://github.com/" + repo + "/releases/tag/" + url.PathEscape(r.Tag)}
				selectedID = r.ID
			}
		}
		if len(releases) < 100 {
			break
		}
	}
	if u.Release == nil {
		u.Status = updateEmpty
		return nil
	}
	var head struct {
		SHA    string     `json:"sha"`
		Commit ghCommitV2 `json:"commit"`
	}
	// target_commitish can be a moving branch. Resolve the published tag itself, including annotated tags.
	if err := s.githubJSON(ctx, token, base+"/commits/"+url.PathEscape("refs/tags/"+u.Release.Tag), &head); err != nil {
		return err
	}
	if !fullSHARe.MatchString(head.SHA) {
		return errors.New("GitHub 응답에 올바른 커밋 SHA가 없습니다")
	}
	u.Latest = &selfUpdateCommit{SHA: head.SHA, Message: firstLine(strings.TrimSpace(head.Commit.Message)), Author: head.Commit.Author.Name, At: head.Commit.Author.Date}
	u.Status = updateAvailable
	return nil
}

type ghCommitV2 struct {
	Message string `json:"message"`
	Author  struct {
		Name string    `json:"name"`
		Date time.Time `json:"date"`
	} `json:"author"`
}

func (s *Server) githubJSON(ctx context.Context, token, path string, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.githubAPI()+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("GitHub: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		if resp.StatusCode == http.StatusNotFound {
			return fmt.Errorf("GitHub: 저장소나 릴리스 태그를 찾을 수 없습니다(비공개 저장소면 프로젝트에 GitHub 연결이 필요합니다)")
		}
		return fmt.Errorf("GitHub: HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out)
}

// SelfUpdateLoop은 self 서비스가 있으면 주기적으로 업데이트를 확인한다(시작 1분 뒤 처음).
func (s *Server) SelfUpdateLoop(ctx context.Context) {
	every := selfUpdateInterval()
	if every == 0 {
		return
	}
	timer := time.NewTimer(time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		if s.selfServiceID() != "" {
			if _, err := s.checkSelfUpdate(ctx); err != nil && ctx.Err() == nil {
				s.Log.Warn("self update check", "err", err)
			}
		}
		timer.Reset(every)
	}
}

// checkSelfUpdateNow는 POST /api/owner/self-service/check다.
func (s *Server) checkSelfUpdateNow(w http.ResponseWriter, r *http.Request) {
	if _, err := s.checkSelfUpdate(r.Context()); err != nil {
		writeErr(w, 409, err.Error())
		return
	}
	writeJSON(w, 200, s.selfServiceView(r.Context()))
}

func (s *Server) putSelfUpdateChannel(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Channel string `json:"channel"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Channel != channelStable && body.Channel != channelPrerelease {
		writeErr(w, http.StatusBadRequest, "channel must be stable or prerelease")
		return
	}
	s.selfUpdateMu.Lock()
	defer s.selfUpdateMu.Unlock()
	ctx := r.Context()
	if s.selfServiceID() == "" {
		writeErr(w, http.StatusConflict, errNoSelfService.Error())
		return
	}
	channel, err := s.selfChannel(ctx)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	if channel != body.Channel {
		err := s.Store.Tx(ctx, func(tx *store.Store) error {
			if err := tx.SetSetting(ctx, settingSelfChannel, body.Channel); err != nil {
				return err
			}
			return tx.DeleteSetting(ctx, settingSelfUpdate)
		})
		if err != nil {
			s.storeErr(w, err)
			return
		}
		s.audit(r, "owner.self_service", s.selfServiceID(), "Aven 릴리스 채널: "+body.Channel)
	}
	writeJSON(w, http.StatusOK, s.selfServiceView(ctx))
}

type selfReleaseSelection struct {
	InstanceID string `json:"instance_id"`
	Channel    string `json:"channel"`
	Tag        string `json:"tag"`
	SHA        string `json:"sha"`
}

func (s *Server) applySelfUpdate(w http.ResponseWriter, r *http.Request) {
	var selection selfReleaseSelection
	if !decode(w, r, &selection) {
		return
	}
	if selection.InstanceID == "" || selection.Tag == "" || !fullSHARe.MatchString(selection.SHA) || (selection.Channel != channelStable && selection.Channel != channelPrerelease) {
		writeErr(w, http.StatusBadRequest, "instance_id, release channel, tag and full commit SHA are required")
		return
	}
	if d := s.queueSelfRelease(w, r, selection, selfApplyReviewed, false); d != nil {
		writeJSON(w, http.StatusAccepted, d)
	}
}

// selfQueueMode says what a self-service deployment request may install.
type selfQueueMode int

const (
	selfApplyReviewed  selfQueueMode = iota // the release the owner reviewed (tag and SHA from the review)
	selfBootstrap                           // no release deployed yet: only the release the running binary already is
	selfRedeployPinned                      // the release that is deployed now, without asking GitHub
)

// isReleaseDeployment reports whether d runs a release image. A self-update deployment built it; a redeploy or
// rollback (including Save and deploy in server settings) copies the image, commit and tag of an earlier deployment
// under its own trigger, so those are traced back to the self-update deployment that built the same image.
func (s *Server) isReleaseDeployment(ctx context.Context, in *store.Instance, d *store.Deployment) (bool, error) {
	if d.Branch == nil || *d.Branch == "" || d.CommitSHA == nil || !fullSHARe.MatchString(*d.CommitSHA) {
		return false, nil
	}
	if d.Trigger == deploy.TriggerSelfUpdate {
		return true, nil
	}
	if d.Image == nil || *d.Image == "" {
		return false, nil
	}
	recent, err := s.Store.ListDeployments(ctx, in.ID, releaseLookback)
	if err != nil {
		return false, err
	}
	for _, o := range recent {
		if o.Trigger == deploy.TriggerSelfUpdate && o.Image != nil && *o.Image == *d.Image &&
			o.CommitSHA != nil && *o.CommitSHA == *d.CommitSHA && o.Branch != nil && *o.Branch == *d.Branch {
			return true, nil
		}
	}
	return false, nil
}

// releaseLookback bounds how many deployments of the self service are searched for the build of a redeployed image.
const releaseLookback = 500

// installedSelfRelease is the current deployment if it runs a release, else nil.
func (s *Server) installedSelfRelease(ctx context.Context, in *store.Instance) (*store.Deployment, error) {
	if in.CurrentDeploymentID == nil {
		return nil, nil
	}
	d, err := s.Store.GetDeployment(ctx, *in.CurrentDeploymentID)
	if err != nil {
		return nil, err
	}
	if ok, err := s.isReleaseDeployment(ctx, in, d); err != nil || !ok {
		return nil, err
	}
	return d, nil
}

// manualSelfDeploy handles Deploy and a settings save with deploy=true. It redeploys the installed release, pinned
// to its tag and commit. A different release is installed only through applySelfUpdate with the tag and SHA the owner
// reviewed, so a release published after the page loaded cannot arrive through what looked like a redeploy. Before
// any release is deployed, it installs the channel's release only when that is the version already running.
func (s *Server) manualSelfDeploy(w http.ResponseWriter, r *http.Request, instanceID string, forceBuild bool) *store.Deployment {
	if s.DisableSelfService {
		selfServiceUnavailable(w, r)
		return nil
	}
	ctx := r.Context()
	_, in, _, err := s.selfTarget(ctx)
	if errors.Is(err, errNoSelfService) || errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusConflict, "Aven on Aven is no longer configured for this instance")
		return nil
	}
	if err != nil {
		s.storeErr(w, err)
		return nil
	}
	installed, err := s.installedSelfRelease(ctx, in)
	if err != nil {
		s.storeErr(w, err)
		return nil
	}
	if installed != nil {
		return s.queueSelfRelease(w, r, selfReleaseSelection{InstanceID: instanceID, Tag: *installed.Branch, SHA: *installed.CommitSHA}, selfRedeployPinned, forceBuild)
	}
	u, err := s.checkSelfUpdate(ctx)
	if err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return nil
	}
	if u.Error != "" {
		writeErr(w, http.StatusBadGateway, u.Error)
		return nil
	}
	if u.Release == nil || u.Latest == nil {
		writeErr(w, http.StatusConflict, "there is no published release to deploy in the selected channel")
		return nil
	}
	if u.Status != updateCurrent {
		writeErr(w, http.StatusConflict, fmt.Sprintf("release %s is not the running version. Review it under Aven on Aven and apply it there", u.Release.Tag))
		return nil
	}
	return s.queueSelfRelease(w, r, selfReleaseSelection{instanceID, u.Channel, u.Release.Tag, u.Latest.SHA}, selfBootstrap, forceBuild)
}

func (s *Server) queueSelfRelease(w http.ResponseWriter, r *http.Request, selection selfReleaseSelection, mode selfQueueMode, forceBuild bool) *store.Deployment {
	s.selfUpdateMu.Lock()
	defer s.selfUpdateMu.Unlock()
	ctx := r.Context()
	svc, in, cur, err := s.selfTarget(ctx)
	if errors.Is(err, errNoSelfService) || errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusConflict, "Aven on Aven is no longer configured for this instance")
		return nil
	}
	if err != nil {
		s.storeErr(w, err)
		return nil
	}
	if svc.SourceType != "repo" || in.ID != selection.InstanceID {
		writeErr(w, http.StatusConflict, "the reviewed update has changed or is unavailable. Check for updates again")
		return nil
	}
	var commit node.Commit
	if mode == selfRedeployPinned {
		// The deployment may have changed since the request started; redeploy only what is still installed.
		installed, err := s.installedSelfRelease(ctx, in)
		if err != nil {
			s.storeErr(w, err)
			return nil
		}
		if installed == nil || *installed.Branch != selection.Tag || *installed.CommitSHA != selection.SHA {
			writeErr(w, http.StatusConflict, "the installed release has changed. Reload and try again")
			return nil
		}
		commit = node.Commit{SHA: selection.SHA}
		if installed.CommitMessage != nil {
			commit.Message = *installed.CommitMessage
		}
		if installed.CommitAuthor != nil {
			commit.Author = *installed.CommitAuthor
		}
	} else {
		channel, err := s.selfChannel(ctx)
		if err != nil {
			s.storeErr(w, err)
			return nil
		}
		u := s.reviewedSelfUpdate(ctx, in, cur, channel)
		ready := u.Available
		if mode == selfBootstrap {
			ready = u.Status == updateCurrent
		}
		if !ready || channel != selection.Channel || u.Release == nil || u.Release.Tag != selection.Tag || u.Latest == nil || u.Latest.SHA != selection.SHA {
			writeErr(w, http.StatusConflict, "the reviewed update has changed or is unavailable. Check for updates again")
			return nil
		}
		commit = node.Commit{SHA: u.Latest.SHA, Message: u.Latest.Message, Author: u.Latest.Author}
	}
	repo := ""
	if in.RepoURL != nil {
		repo = *in.RepoURL
	}
	pending, err := s.Store.PendingServiceDeployment(ctx, svc.ID)
	switch {
	case err == nil:
		sameRelease := pending.Spec.RepoURL != nil && *pending.Spec.RepoURL == repo && pending.Spec.Branch == selection.Tag
		if sameRelease && pending.InstanceID == in.ID && pending.Trigger == deploy.TriggerSelfUpdate && pending.CommitSHA != nil && *pending.CommitSHA == selection.SHA {
			return pending
		}
		writeErr(w, http.StatusConflict, "another aven-server deployment is in progress")
		return nil
	case !errors.Is(err, store.ErrNotFound):
		s.storeErr(w, err)
		return nil
	}
	env, err := s.Store.GetEnvironment(ctx, in.EnvironmentID)
	if err != nil {
		s.storeErr(w, err)
		return nil
	}
	spec := in.Spec
	spec.Branch = selection.Tag
	d, err := s.Deploy.Enqueue(ctx, in, deploy.EnqueueOpts{
		Trigger: deploy.TriggerSelfUpdate,
		Commit:  &commit,
		Spec:    &spec, ReqSpec: &in.Spec, ForceBuild: forceBuild,
	})
	if err != nil {
		s.storeErr(w, err)
		return nil
	}
	s.emitDeployRequested(r, svc.ProjectID, env, svc, d)
	return d
}
