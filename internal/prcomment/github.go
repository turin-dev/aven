package prcomment

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/turin-dev/aven/internal/ghstatus"
)

// apiError는 GitHub가 돌려준 오류 응답이다. 응답 본문은 로그에 남기지 않으므로 담지 않는다.
type apiError struct {
	op     string
	status int
	wait   time.Duration // 0보다 크면 요청 한도에 걸렸고 이만큼 쉬어야 한다
}

func (e *apiError) Error() string { return fmt.Sprintf("github %s: HTTP %d", e.op, e.status) }

func statusOf(err error) int {
	var e *apiError
	if errors.As(err, &e) {
		return e.status
	}
	return 0
}

// gone은 댓글이 없다는 응답이다. 토큰이 저장소를 보지 못할 때도 404가 온다.
func gone(err error) bool {
	s := statusOf(err)
	return s == http.StatusNotFound || s == http.StatusGone
}

const (
	maxRateWait     = 2 * time.Hour
	defaultRateWait = time.Minute // GitHub 문서: 헤더 없는 secondary limit이면 1분 이상 쉰다
)

// rateWait는 응답이 요청 한도 때문이면 쉬어야 할 시간을 돌려준다(아니면 0).
func rateWait(status int, h http.Header, body []byte, now time.Time) time.Duration {
	exhausted := h.Get("X-RateLimit-Remaining") == "0"
	limited := status == http.StatusTooManyRequests ||
		(status == http.StatusForbidden && (exhausted || h.Get("Retry-After") != "" || bytes.Contains(bytes.ToLower(body), []byte("rate limit"))))
	if !limited && !exhausted {
		return 0
	}
	wait := time.Duration(0)
	if s, err := strconv.ParseInt(h.Get("Retry-After"), 10, 32); err == nil && s > 0 {
		wait = time.Duration(s) * time.Second
	} else if s, err := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64); err == nil && exhausted {
		wait = time.Unix(s, 0).Sub(now) + time.Second
	}
	if wait <= 0 {
		if !limited {
			return 0 // 한도를 다 썼지만 이미 초기화 시각이 지났다
		}
		wait = defaultRateWait
	}
	return min(wait, maxRateWait)
}

type comment struct {
	ID   int64  `json:"id"`
	Body string `json:"body"`
}

// do는 GitHub API 요청 하나를 보낸다. 리다이렉트는 따라가지 않는다: 이름이 바뀐 저장소의 301을 따라가면 PATCH/POST가 GET이 된다.
func (c *Commenter) do(ctx context.Context, token, op, method, path string, in, out any) error {
	if method != http.MethodGet {
		if err := c.waitWriteSlot(ctx); err != nil {
			return err
		}
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	base := strings.TrimRight(c.APIBase, "/")
	if base == "" {
		base = ghstatus.DefaultAPIBase
	}
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if c.HTTP != nil {
		client.Transport = c.HTTP.Transport
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		e := &apiError{op: op, status: resp.StatusCode, wait: rateWait(resp.StatusCode, resp.Header, b, c.now())}
		if e.wait > 0 {
			c.pause(token, e.wait)
		}
		return e
	}
	if w := rateWait(resp.StatusCode, resp.Header, nil, c.now()); w > 0 { // 성공했지만 남은 요청이 없다
		c.pause(token, w)
	}
	if out == nil {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(out)
}

func repoPath(owner, repo string) string {
	return "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repo)
}

func (c *Commenter) createComment(ctx context.Context, token, owner, repo string, number int, body string) (int64, error) {
	var out comment
	err := c.do(ctx, token, "create comment", http.MethodPost, fmt.Sprintf("%s/issues/%d/comments", repoPath(owner, repo), number), map[string]string{"body": body}, &out)
	if err == nil && out.ID <= 0 {
		err = errors.New("github create comment: response has no comment id")
	}
	return out.ID, err
}

func (c *Commenter) editComment(ctx context.Context, token, owner, repo string, id int64, body string) error {
	return c.do(ctx, token, "edit comment", http.MethodPatch, fmt.Sprintf("%s/issues/comments/%d", repoPath(owner, repo), id), map[string]string{"body": body}, nil)
}

const (
	commentsPerPage = 100
	maxCommentPages = 10
)

// findComment는 since 이후의 PR 댓글에서 marker가 든 첫 댓글을 찾는다(오래된 것부터). 없으면 0.
// 끝까지 보지 못했으면 오류다: 없다고 판단하면 댓글이 두 개가 된다.
func (c *Commenter) findComment(ctx context.Context, token, owner, repo string, number int, marker string, since time.Time) (int64, error) {
	marker = strings.TrimSpace(marker)
	for page := 1; page <= maxCommentPages; page++ {
		q := url.Values{"since": {since.UTC().Format(time.RFC3339)}, "per_page": {strconv.Itoa(commentsPerPage)}, "page": {strconv.Itoa(page)}}
		var list []comment
		if err := c.do(ctx, token, "list comments", http.MethodGet, fmt.Sprintf("%s/issues/%d/comments?%s", repoPath(owner, repo), number, q.Encode()), nil, &list); err != nil {
			return 0, err
		}
		for _, cm := range list {
			if strings.HasPrefix(cm.Body, marker) {
				return cm.ID, nil
			}
		}
		if len(list) < commentsPerPage {
			return 0, nil
		}
	}
	return 0, errors.New("github list comments: too many comments to search")
}
