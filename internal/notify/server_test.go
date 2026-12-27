package notify

import (
	"context"
	"testing"

	"github.com/turin-dev/aven/internal/store"
	"github.com/turin-dev/aven/internal/store/storetest"
)

func TestDispatchServerReachesOnlyChosenUsersAndServerChannels(t *testing.T) {
	ctx := context.Background()
	st, err := storetest.Open(t)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	owner := &store.User{Email: "boss@example.com", Name: "Boss", Role: store.RoleOwner}
	admin := &store.User{Email: "op@example.com", Name: "Op", Role: store.RoleAdmin}
	for _, u := range []*store.User{owner, admin} {
		if err := st.CreateUser(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	p := &store.Project{Name: "app"}
	if _, err := st.CreateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	// 메일 서버가 없는 이메일 채널은 네트워크 없이 전달 기록만 남긴다.
	mk := func(pid *string, events ...string) *store.NotificationChannel {
		c := &store.NotificationChannel{ProjectID: pid, Kind: store.ChannelEmail, Name: "c", Events: events, Enabled: true}
		if err := st.CreateChannel(ctx, c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	server, other, project := mk(nil, "serverbackup.*"), mk(nil, "deploy.failed"), mk(&p.ID, "*")
	n := &Notifier{Store: st}
	n.DispatchServer("serverbackup.failed", "broken", func(u *store.User) bool { return u.Role == store.RoleOwner })

	if got, _, _ := st.ListUserNotifications(ctx, owner.ID, false, 10); len(got) != 1 || got[0].Kind != "serverbackup.failed" || got[0].ProjectID != "" {
		t.Errorf("owner inbox: %+v", got)
	}
	if got, _, _ := st.ListUserNotifications(ctx, admin.ID, false, 10); len(got) != 0 {
		t.Errorf("admin inbox: %+v", got)
	}
	for c, want := range map[*store.NotificationChannel]int{server: 1, other: 0, project: 0} {
		ds, err := st.ListDeliveries(ctx, c.ID)
		if err != nil || len(ds) != want {
			t.Errorf("channel %v: %d deliveries, want %d (%v)", c.Events, len(ds), want, err)
		}
	}
}
