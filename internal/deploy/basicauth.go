package deploy

import (
	"context"
	"errors"

	"github.com/turin-dev/aven/internal/proxy"
	"github.com/turin-dev/aven/internal/store"
)

// domainAuth는 도메인 라우트의 basic auth다. 설정하지 않았으면 nil이다. 설정했는데 해시가 없거나 읽지 못하면 nil 대신
// 잠긴 값을 돌려준다(proxy.HostAuth): 라우트는 남지만 아무도 통과하지 못한다. 라우트를 빼면 다른 서비스의 와일드카드
// 도메인이 그 이름을 대신 받을 수 있다. 읽기 오류가 사라지면 다음 SyncProxy(ReconcileLoop)가 되돌린다.
func (m *Manager) domainAuth(ctx context.Context, in *store.Instance, dm store.Domain) *proxy.BasicAuth {
	if dm.BasicAuth == nil {
		return nil
	}
	hash, err := m.Store.GetSetting(ctx, store.DomainAuthKey(in.ID, dm.Host))
	if err != nil {
		hash = ""
	}
	a := proxy.HostAuth(dm.BasicAuth.Username, hash)
	if a.Locked() {
		if errors.Is(err, store.ErrNotFound) {
			err = nil // 읽기 오류와 구분한다: 비밀번호가 저장돼 있지 않다
		}
		m.log().Warn("basic auth has no usable password; domain blocked until a password is saved", "host", dm.Host, "instance", in.ID, "err", err)
	}
	return a
}
