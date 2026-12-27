package notify

import (
	"context"
	"time"

	"github.com/turin-dev/aven/internal/store"
)

// DispatchServer는 프로젝트에 속하지 않는 서버 전체 이벤트를 to가 고른 사용자(구독한 경우)의 알림함과 전체 알림 채널로
// 보낸다. events 표는 프로젝트에 묶여 있어 활동 피드에는 남기지 않는다(호출자가 감사 기록에 남긴다).
func (n *Notifier) DispatchServer(kind, message string, to func(*store.User) bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	e := &store.Event{ID: store.NewID("evt"), Kind: kind, Message: message, CreatedAt: time.Now().UTC()}
	if err := n.fanoutServer(ctx, e, to); err != nil {
		n.warn("notify inbox", "err", err)
	}
	chans, err := n.Store.ListChannels(ctx, "")
	if err != nil {
		n.warn("notify channels", "err", err)
		return
	}
	pl := &Payload{ID: e.ID, Kind: kind, Message: message, Project: Ref{Name: "Aven"}, CreatedAt: e.CreatedAt}
	for _, ch := range chans {
		if ch.Enabled && Match(ch.Events, kind) {
			n.Deliver(ctx, ch, pl)
		}
	}
}

func (n *Notifier) fanoutServer(ctx context.Context, e *store.Event, to func(*store.User) bool) error {
	prefs, err := n.Store.AllUserNotificationEvents(ctx)
	if err != nil {
		return err
	}
	users, err := n.Store.ListUsers(ctx)
	if err != nil {
		return err
	}
	var ids []string
	for _, u := range users {
		if ev, ok := prefs[u.ID]; ok && !u.Disabled && to(u) && Match(ev, e.Kind) {
			ids = append(ids, u.ID)
		}
	}
	if err := n.Store.AddUserNotifications(ctx, e, ids); err != nil {
		return err
	}
	n.inbox.publishEvent(e, ids)
	return nil
}
