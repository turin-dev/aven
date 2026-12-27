package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/turin-dev/aven/internal/store"
)

// telegramAPI는 Telegram Bot API 주소다.
const telegramAPI = "https://api.telegram.org"

const (
	// telegramTextLimit은 메시지 하나의 최대 길이다(UTF-16 코드 단위).
	telegramTextLimit = 4096
	// telegramMaxWait는 429의 retry_after를 기다려 주는 최대 시간이다. 더 길면 실패로 기록한다.
	telegramMaxWait = 60 * time.Second
	// dispatchTimeout은 이벤트 하나를 보내는 시간 제한이다. Telegram 채널은 기다림이 길 수 있어 채널마다 따로 센다.
	dispatchTimeout = 3 * time.Minute
)

var (
	telegramTokenRe = regexp.MustCompile(`^[0-9]{3,20}:[A-Za-z0-9_-]{20,100}$`)
	telegramChatRe  = regexp.MustCompile(`^(-?[1-9][0-9]{0,18}|@[A-Za-z][A-Za-z0-9_]{3,31})$`)
)

// ValidTelegramToken은 BotFather가 주는 토큰 모양인지 본다. 토큰은 요청 경로에 들어가므로 다른 문자는 받지 않는다.
func ValidTelegramToken(s string) bool { return telegramTokenRe.MatchString(s) }

// ValidTelegramChat은 채팅 ID(그룹은 음수)나 공개 채널의 @이름인지 본다.
func ValidTelegramChat(s string) bool { return telegramChatRe.MatchString(s) }

// telegramText는 s를 Telegram 길이 제한 안으로 자른다. 제한은 글자 수가 아니라 UTF-16 단위로 센다.
func telegramText(s string) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	total := 0
	cut := len(s) // 말줄임표까지 넣을 수 있는 위치
	for i, r := range s {
		n := utf16.RuneLen(r)
		if total+n <= telegramTextLimit-1 {
			cut = i + len(string(r))
		}
		if total += n; total > telegramTextLimit {
			return s[:cut] + "…"
		}
	}
	return s
}

// telegramBody는 sendMessage 본문이다. parse_mode를 주지 않아 메시지의 마크업은 글자 그대로 보인다.
func telegramBody(cfg store.ChannelConfig, p *Payload) []byte {
	m := map[string]any{"chat_id": cfg.ChatID, "text": telegramText(p.Text()), "link_preview_options": map[string]bool{"is_disabled": true}}
	if cfg.TopicID > 0 {
		m["message_thread_id"] = cfg.TopicID
	}
	b, _ := json.Marshal(m)
	return b
}

// sendTelegram은 메시지를 보낸다. 네트워크 오류·5xx·429는 다시 시도하고, 429면 Telegram이 알려 준 시간만큼 기다린다.
// 오류에는 토큰이 들어가지 않는다(토큰은 요청 URL의 경로에 있다).
func (n *Notifier) sendTelegram(ctx context.Context, cfg store.ChannelConfig, p *Payload) Result {
	start := time.Now()
	var res Result
	if !ValidTelegramToken(cfg.BotToken) || !ValidTelegramChat(cfg.ChatID) {
		res.Err = errors.New("Telegram 봇 토큰이나 채팅 ID가 올바르지 않습니다")
		res.Duration = time.Since(start)
		return res
	}
	base := n.telegramBase
	if base == "" {
		base = telegramAPI
	}
	target := base + "/bot" + cfg.BotToken + "/sendMessage"
	body := telegramBody(cfg, p)
	backoff := n.backoff()
	for attempt := 0; ; attempt++ {
		res.Attempts = attempt + 1
		code, retryAfter, err := telegramOnce(ctx, n.httpClient(), target, cfg.BotToken, body)
		if code != 0 {
			res.StatusCode = &code
		}
		var re errRetry
		retry := errors.As(err, &re)
		if retry {
			err = re.error
		}
		res.Err = redactToken(err, cfg.BotToken)
		if !retry || attempt >= len(backoff) {
			break
		}
		wait := max(backoff[attempt], retryAfter)
		if dl, ok := ctx.Deadline(); wait > telegramMaxWait || (ok && time.Until(dl) <= wait) {
			break // 기다려도 보낼 수 없다: 마지막 오류를 그대로 남긴다
		}
		stop := false
		select {
		case <-ctx.Done():
			stop = true
		case <-n.after(wait):
		}
		if stop {
			break
		}
	}
	res.Duration = time.Since(start)
	return res
}

func (n *Notifier) after(d time.Duration) <-chan time.Time {
	if n.wait != nil {
		return n.wait(d)
	}
	return time.After(d)
}

// redactToken은 오류 글에 토큰이 있으면 가린다(응답이 요청 경로를 되돌려 주는 경우 등).
func redactToken(err error, token string) error {
	if err == nil || token == "" || !strings.Contains(err.Error(), token) {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), token, "•••"))
}

func telegramOnce(ctx context.Context, client *http.Client, target, token string, body []byte) (int, time.Duration, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return 0, 0, redactURL(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "aven-notify/1")
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, ErrBlockedAddress) {
			return 0, 0, ErrBlockedAddress
		}
		return 0, 0, errRetry{redactURL(err)}
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	var out struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
		Parameters  struct {
			RetryAfter      int   `json:"retry_after"`
			MigrateToChatID int64 `json:"migrate_to_chat_id"`
		} `json:"parameters"`
	}
	parsed := json.Unmarshal(raw, &out) == nil
	if resp.StatusCode == http.StatusOK && parsed && out.OK {
		return resp.StatusCode, 0, nil
	}
	msg := fmt.Sprintf("HTTP %d", resp.StatusCode)
	if d := strings.Join(strings.Fields(out.Description), " "); d != "" {
		msg += ": " + truncate(strings.ReplaceAll(d, token, "•••"), 200) // 자른 뒤에는 토큰의 일부만 남아 가릴 수 없다
	}
	if out.Parameters.MigrateToChatID != 0 {
		msg += fmt.Sprintf(" (새 채팅 ID: %d)", out.Parameters.MigrateToChatID)
	}
	err = errors.New(msg)
	if resp.StatusCode == http.StatusTooManyRequests {
		secs := out.Parameters.RetryAfter
		if secs <= 0 {
			secs, _ = strconv.Atoi(resp.Header.Get("Retry-After"))
		}
		// 큰 값에서 Duration이 넘치지 않게 자른다(telegramMaxWait보다 길면 어차피 기다리지 않는다).
		return resp.StatusCode, time.Duration(min(max(secs, 0), 86400)) * time.Second, errRetry{err}
	}
	if resp.StatusCode >= 500 {
		return resp.StatusCode, 0, errRetry{err}
	}
	return resp.StatusCode, 0, err
}
