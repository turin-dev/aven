package agent

import (
	"context"
	"time"

	"github.com/turin-dev/aven/internal/agentprotocol"
	"github.com/turin-dev/aven/internal/applogin"
)

// maxAppLoginCalls는 서버에 동시에 묻는 로그인 확인 수다. 서버가 연결마다 받는 수(agentprotocol.MaxUpRequests)보다 작아서
// 로그인하지 않은 요청이 몰려도 잠든 서비스를 깨우는 요청이 밀려나지 않는다.
const maxAppLoginCalls = 12

// appLoginGate는 이 노드의 aven-proxy가 보낸 로그인 확인에 답한다. agent에는 세션이 없으므로 서버에 묻는다.
// 서버와 연결이 끊기면 기억한 허용(applogin.GrantTTL)이 끝나는 대로 모두 막는다.
func (h *Handler) appLoginGate() *applogin.Gate {
	slots := make(chan struct{}, maxAppLoginCalls)
	return &applogin.Gate{Backend: func(ctx context.Context, c applogin.Call) (applogin.Reply, error) {
		ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return applogin.Reply{}, ctx.Err()
		}
		defer func() { <-slots }()
		var rep applogin.Reply
		err := h.AskServer(ctx, agentprotocol.OpAppLogin, c, &rep)
		return rep, err
	}}
}
