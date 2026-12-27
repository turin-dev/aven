package proxy

import (
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func TestLockedAuthHashMatchesNoPassword(t *testing.T) {
	if !validBcrypt(LockedAuthHash) {
		t.Fatal("locked hash must be well formed: older agents refuse the whole route set otherwise")
	}
	if _, err := bcrypt.Cost([]byte(LockedAuthHash)); err != nil {
		t.Fatal(err)
	}
	// bcrypt(23바이트)의 마지막 글자는 아래 2비트가 0이다. 이 해시는 그렇지 않아 어떤 비밀번호로도 만들 수 없다.
	const alphabet = "./ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	if strings.IndexByte(alphabet, LockedAuthHash[len(LockedAuthHash)-1])%4 == 0 {
		t.Fatal("locked hash could be the output of a real password")
	}
	for _, pw := range []string{"", "locked", LockedAuthHash} {
		if bcrypt.CompareHashAndPassword([]byte(LockedAuthHash), []byte(pw)) == nil {
			t.Errorf("password %q opens a locked host", pw)
		}
	}
}

func TestHostAuth(t *testing.T) {
	if a := HostAuth("admin", validTestHash); a.Locked() || a.User != "admin" || a.Hash != validTestHash {
		t.Errorf("usable auth changed: %+v", a)
	}
	for _, c := range [][2]string{{"admin", ""}, {"admin", "plaintext"}, {"", validTestHash}, {"a b", validTestHash}, {"a:b", validTestHash}} {
		if a := HostAuth(c[0], c[1]); a == nil || !a.Locked() || !hostAuthUserRe.MatchString(a.User) {
			t.Errorf("HostAuth(%q, %q) = %+v, want locked", c[0], c[1], a)
		}
	}
}

// 잠긴 호스트는 엣지를 켰어도 503이고, basic auth를 하지 않는 origin 서버에도 나오지 않는다.
func TestLockedHostNotOnEdgeOrigin(t *testing.T) {
	c := New(Config{TLS: TLSAuto})
	c.SetEdge(&fakeEdge{})
	_, s := buildCfg(t, c, []Route{
		{Hosts: []string{"p.example.com"}, Upstreams: []string{"aven-a-1:80"}, Auth: HostAuth("u", ""), InstanceID: "ins_a", Edge: edgeOn()},
		{Hosts: []string{"p.example.com"}, Path: "/api/*", Upstreams: []string{"aven-b-1:80"}},
	})
	for _, bad := range []string{"aven-a-1", "aven-b-1", EdgeOriginServer, EdgeSocket, LockedAuthHash} {
		if strings.Contains(s, bad) {
			t.Errorf("%q in the config of a locked host: %s", bad, s)
		}
	}
	if !strings.Contains(s, `"status_code":503`) {
		t.Errorf("want 503: %s", s)
	}
}
