package main

import (
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"time"
)

// gateView is the deployment's "gate": who asked for it and what it still waits for.
type gateView struct {
	RequestedBy string     `json:"requested_by"`
	WaitingFor  []string   `json:"waiting_for"`
	FrozenUntil *time.Time `json:"frozen_until"`
	CIDetail    string     `json:"ci_detail"`
	Fingerprint string     `json:"fingerprint"`
}

type pendingDeployment struct {
	ID            string    `json:"id"`
	Status        string    `json:"status"`
	Trigger       string    `json:"trigger"`
	CommitSHA     *string   `json:"commit_sha"`
	CommitMessage *string   `json:"commit_message"`
	Branch        *string   `json:"branch"`
	Image         *string   `json:"image"`
	CreatedAt     time.Time `json:"created_at"`
	Gate          *gateView `json:"gate"`
}

type approvalView struct {
	Deployment  pendingDeployment `json:"deployment"`
	ServiceName string            `json:"service_name"`
	Environment string            `json:"environment"`
	FirstDeploy bool              `json:"first_deploy"`
	Changes     []string          `json:"changes"`
}

func (g *gateView) waits(reason string) bool {
	if g != nil {
		for _, w := range g.WaitingFor {
			if w == reason {
				return true
			}
		}
	}
	return false
}

// waitingText says in words what a waiting deployment waits for.
func waitingText(g *gateView) string {
	var parts []string
	if g.waits("ci") {
		s := "CI"
		if g.CIDetail != "" {
			s += " (" + g.CIDetail + ")"
		}
		parts = append(parts, s)
	}
	if g.waits("dependency") {
		parts = append(parts, "the services it depends on")
	}
	if g.waits("approval") {
		parts = append(parts, "approval by a project admin")
	}
	if g.waits("freeze") {
		s := "the end of a freeze window"
		if g.FrozenUntil != nil {
			s += " (" + g.FrozenUntil.UTC().Format("2006-01-02 15:04 UTC") + ")"
		}
		parts = append(parts, s)
	}
	if g.waits("status_check") {
		parts = append(parts, "another status check, because the server could not read its data")
	}
	return strings.Join(parts, ", ")
}

// noteWaiting explains on w why the deployment did not start yet.
func noteWaiting(w io.Writer, id, status string, g *gateView) {
	if status != "waiting" {
		return
	}
	if t := waitingText(g); t != "" {
		fmt.Fprintf(w, "waiting for %s\n", t)
	}
	if g.waits("approval") || g.waits("freeze") {
		fmt.Fprintf(w, "a project admin can review it with: aven approve %s\n", id)
	}
}

func formatApproval(v *approvalView) string {
	var b strings.Builder
	row := func(k, s string) { fmt.Fprintf(&b, "%s %s\n", pad(out(styleDim, k+":"), k+":", 14), s) }
	d := &v.Deployment
	row("Deployment", d.ID+" ("+outStatus(d.Status)+")")
	row("Service", v.ServiceName+" ("+v.Environment+")")
	if d.Gate != nil && d.Gate.RequestedBy != "" {
		row("Requested by", d.Gate.RequestedBy+" ("+d.Trigger+")")
	}
	if d.CommitSHA != nil {
		s := *d.CommitSHA
		if d.CommitMessage != nil {
			s += " " + firstLine(*d.CommitMessage)
		}
		row("Commit", s)
	}
	if d.Branch != nil {
		row("Branch", *d.Branch)
	}
	if d.Image != nil {
		row("Image", *d.Image)
	}
	switch {
	case v.FirstDeploy:
		row("Changes", "first deployment of this service")
	case len(v.Changes) > 0:
		row("Changes", strings.Join(v.Changes, ", "))
	default:
		row("Changes", "no setting or variable changes")
	}
	if t := waitingText(d.Gate); t != "" {
		row("Waiting for", t)
	}
	return b.String()
}

func (c *config) approval(id string) *approvalView {
	var v approvalView
	if err := c.call("GET", "/deployments/"+url.PathEscape(id)+"/approval", nil, &v); err != nil {
		die("%v", err)
	}
	if v.Deployment.Status != "waiting" {
		die("deployment %s is not waiting (status: %s)", id, v.Deployment.Status)
	}
	return &v
}

// cmdApprove lists the pending deployments of the environment (no argument), or shows one and approves exactly what it showed.
func cmdApprove(c *config, args []string) {
	fl := newFlagSet("approve")
	yes := fl.Bool("y", false, "don't ask for confirmation")
	fl.BoolVar(yes, "yes", false, "don't ask for confirmation")
	comment := fl.String("m", "", "comment, or the reason for overriding a freeze")
	fl.StringVar(comment, "message", "", "comment, or the reason for overriding a freeze")
	override := fl.Bool("override-freeze", false, "deploy during the current freeze window (needs -m)")
	commit := fl.String("commit", "", "approve only if the deployment is for this commit (full or short SHA)")
	asJSON := fl.Bool("json", false, "print JSON")
	tf := addTargetFlags(fl)
	pos := interspersed(fl, args)
	if len(pos) > 1 {
		dieUsage("usage: aven approve [<deployment>] [-m comment] [--commit sha] [--override-freeze] [-y] [--json]")
	}
	if len(pos) == 0 {
		l := tf.resolve(c)
		vs := []approvalView{}
		if err := c.call("GET", "/environments/"+url.PathEscape(l.EnvironmentID)+"/pending-deployments", nil, &vs); err != nil {
			die("%v", err)
		}
		if *asJSON {
			printJSON(vs)
			return
		}
		if len(vs) == 0 {
			fmt.Printf("no deployments are waiting in %s\n", l.Environment)
			return
		}
		for i := range vs {
			if i > 0 {
				fmt.Println()
			}
			fmt.Print(formatApproval(&vs[i]))
		}
		return
	}
	if *override && strings.TrimSpace(*comment) == "" {
		dieUsage("--override-freeze needs a reason: -m \"...\"")
	}
	v := c.approval(pos[0])
	if err := matchCommit(*commit, v.Deployment.CommitSHA); err != nil {
		die("%v", err)
	}
	if !*asJSON {
		fmt.Fprint(os.Stderr, formatApproval(v))
	}
	what := "approve"
	if *override {
		what = "override the freeze window and deploy"
	}
	confirm(*yes, what+" "+v.Deployment.ID+"?")
	fp := ""
	if v.Deployment.Gate != nil {
		fp = v.Deployment.Gate.Fingerprint
	}
	var res struct {
		Released   bool              `json:"released"`
		Deployment pendingDeployment `json:"deployment"`
	}
	if err := c.call("POST", "/deployments/"+url.PathEscape(v.Deployment.ID)+"/approve",
		map[string]any{"fingerprint": fp, "comment": *comment, "override_freeze": *override}, &res); err != nil {
		die("%v", err)
	}
	if *asJSON {
		printJSON(res)
		return
	}
	fmt.Println("approved", res.Deployment.ID, res.Deployment.Status)
	if !res.Released {
		noteWaiting(os.Stderr, res.Deployment.ID, res.Deployment.Status, res.Deployment.Gate)
	}
}

// matchCommit checks --commit against the commit the server will deploy.
func matchCommit(want string, got *string) error {
	want = strings.ToLower(strings.TrimSpace(want))
	switch {
	case want == "":
		return nil
	case len(want) < 7:
		return fmt.Errorf("--commit needs at least 7 characters")
	case got == nil:
		return fmt.Errorf("the deployment has no commit, so --commit %s cannot match", want)
	case !strings.HasPrefix(*got, want):
		return fmt.Errorf("the deployment is for commit %s, not %s", *got, want)
	}
	return nil
}

func cmdReject(c *config, args []string) {
	fl := newFlagSet("reject")
	yes := fl.Bool("y", false, "don't ask for confirmation")
	fl.BoolVar(yes, "yes", false, "don't ask for confirmation")
	comment := fl.String("m", "", "reason")
	fl.StringVar(comment, "message", "", "reason")
	pos := interspersed(fl, args)
	if len(pos) != 1 {
		dieUsage("usage: aven reject <deployment> [-m reason] [-y]")
	}
	v := c.approval(pos[0])
	fmt.Fprint(os.Stderr, formatApproval(v))
	confirm(*yes, "reject "+v.Deployment.ID+"?")
	if err := c.call("POST", "/deployments/"+url.PathEscape(v.Deployment.ID)+"/reject", map[string]any{"comment": *comment}, nil); err != nil {
		die("%v", err)
	}
	fmt.Println("rejected", v.Deployment.ID)
}
