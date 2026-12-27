package main

import (
	"encoding/json"
	"fmt"
	"strings"
)

// aven deploy-hook: 서비스×환경의 배포 웹훅(비밀 URL). API: GET/POST/DELETE …/deploy-hook, POST …/deploy-hook/rotate.
// 자격 증명이므로 만들기·교체·폐기는 로그인 세션으로만 할 수 있다(범위 있는 API 토큰은 403).

type deployHookStatus struct {
	Enabled    bool    `json:"enabled"`
	CreatedBy  string  `json:"created_by"`
	RotatedAt  string  `json:"rotated_at"`
	LastUsedAt *string `json:"last_used_at"`
	URL        string  `json:"url"`
}

const deployHookUsage = "usage: aven deploy-hook [status|create|rotate [-y]|revoke [-y]] [-s service] [-e env] [--json]"

func cmdDeployHook(c *config, args []string) {
	fl := newFlagSet("deploy-hook")
	yes := fl.Bool("y", false, "don't ask for confirmation")
	fl.BoolVar(yes, "yes", false, "don't ask for confirmation")
	jsonOut := fl.Bool("json", false, "print the response as JSON")
	tf := addTargetFlags(fl)
	fl.Parse(reorderFlags(args))
	sub := "status"
	if fl.NArg() > 1 {
		die(deployHookUsage)
	} else if fl.NArg() == 1 {
		sub = fl.Arg(0)
	}
	method, suffix := "", ""
	switch sub {
	case "status":
		method = "GET"
	case "create":
		method = "POST"
	case "rotate":
		method, suffix = "POST", "/rotate"
	case "revoke":
		method = "DELETE"
	default:
		die(deployHookUsage)
	}
	l := tf.service(c)
	path := l.instPath() + "/deploy-hook"
	switch sub {
	case "rotate":
		confirm(*yes, fmt.Sprintf("replace the deploy webhook URL of %s (%s)? the current URL stops working", l.Service, l.Environment))
	case "revoke":
		confirm(*yes, fmt.Sprintf("revoke the deploy webhook of %s (%s)?", l.Service, l.Environment))
		if err := c.call(method, path, nil, nil); err != nil {
			die("%v", err)
		}
		fmt.Printf("revoked the deploy webhook of %s (%s)\n", l.Service, l.Environment)
		return
	}
	raw := rawJSON(c, method, path+suffix, nil)
	var v deployHookStatus
	json.Unmarshal(raw, &v)
	printJSONOr(*jsonOut, raw, formatDeployHook(l.Service, l.Environment, &v))
}

func formatDeployHook(svc, env string, v *deployHookStatus) string {
	var b strings.Builder
	switch {
	case v.URL != "":
		fmt.Fprintf(&b, "deploy webhook of %s (%s), shown only once:\n  %s\n", svc, env, v.URL)
		fmt.Fprintf(&b, "deploy with: curl -fsS -X POST '%s'\nanyone with this URL can deploy; keep it in your CI's secret store\n", v.URL)
	case v.Enabled:
		used := "never"
		if v.LastUsedAt != nil {
			used = *v.LastUsedAt
		}
		fmt.Fprintf(&b, "deploy webhook of %s (%s): on\n  issued %s by %s, last used %s\n", svc, env, v.RotatedAt, v.CreatedBy, used)
	default:
		fmt.Fprintf(&b, "deploy webhook of %s (%s): off (create one: aven deploy-hook create)\n", svc, env)
	}
	return b.String()
}
