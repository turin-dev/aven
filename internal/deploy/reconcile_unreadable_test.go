package deploy

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/turin-dev/aven/internal/node"
	"github.com/turin-dev/aven/internal/secret"
	"github.com/turin-dev/aven/internal/store"
)

// 현재 배포의 변수를 복호화하지 못하면 그 인스턴스의 도는 컨테이너를 고아로 보고 지우면 안 된다.
func TestReconcileKeepsContainersOfUnreadableDeployment(t *testing.T) {
	ctx := context.Background()
	f := newScaleFixture(t)
	key := func(b byte) *secret.Box {
		box, err := secret.NewBox(bytes.Repeat([]byte{b}, 32))
		if err != nil {
			t.Fatal(err)
		}
		return box
	}
	// 인스턴스 변수는 읽히고 배포 변수만 다른 키로 암호화되어 있다.
	f.st.SetSecretBox(key(1))
	d := f.live(t)
	f.st.SetSecretBox(key(2))
	d.Env = map[string]string{"A": "b"}
	if err := f.st.UpdateDeployment(ctx, d); err != nil {
		t.Fatal(err)
	}
	f.st.SetSecretBox(key(1))
	if _, err := f.st.GetDeployment(ctx, d.ID); err == nil {
		t.Fatal("precondition: unreadable deployment")
	}
	managed := map[string]map[string]string{}
	for _, c := range d.Containers {
		managed[c] = map[string]string{node.LabelManaged: "true", node.LabelRole: node.RoleApp, node.LabelInstance: f.in.ID, node.LabelDeploy: d.ID}
	}
	if len(managed) == 0 {
		t.Fatal("precondition: containers")
	}
	f.m.localDrv = &managedFake{localFake: &localFake{n: f.local}, managed: managed}
	if err := f.m.reconcileNode(ctx, store.LocalNodeID); err != nil {
		t.Fatal(err)
	}
	for _, op := range f.log.list() {
		if strings.HasPrefix(op, "local:remove:") {
			t.Errorf("removed a running container: %s", op)
		}
	}
}
