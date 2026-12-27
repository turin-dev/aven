package proxy

import "regexp"

// LockedAuthHash는 "이 호스트는 basic auth가 필요하지만 쓸 수 있는 비밀번호가 없다"는 표시다. 이 proxy는 503으로 답한다.
//
// 빈 해시를 보내지 않는 이유: agent는 bcrypt 모양이 아닌 해시가 하나라도 있으면 라우트 전체를 거부하고 예전 설정(열려 있을 수
// 있다)을 계속 쓴다. 이 값은 모양이 맞아 옛 agent도 받아들이고, 거기서는 어떤 비밀번호로도 통과할 수 없는 basic auth(401)가 된다.
// bcrypt 결과는 23바이트라 마지막 글자의 아래 2비트가 항상 0인데, 이 값의 마지막 글자 '/'(1)는 그렇지 않아 나올 수 없다.
const LockedAuthHash = "$2a$10$avenlockedavenlockedavnoPasswordMatchesThisHashAven./"

// lockedAuthUser는 사용자 이름을 쓸 수 없을 때 잠긴 라우트에 넣는 이름이다(agent의 검사를 통과해야 한다).
const lockedAuthUser = "locked"

// hostAuthUserRe는 API와 agent가 받는 basic auth 사용자 이름이다.
var hostAuthUserRe = regexp.MustCompile(`^[A-Za-z0-9._@-]{1,64}$`)

// HostAuth는 basic auth가 설정된 호스트의 Auth다. 사용자 이름이나 해시를 쓸 수 없으면 아무도 통과하지 못하는 잠긴 값을
// 돌려준다. nil을 돌려주지 않으므로 보호가 조용히 빠지지 않는다.
func HostAuth(user, hash string) *BasicAuth {
	a := &BasicAuth{User: user, Hash: hash}
	if !hostAuthUserRe.MatchString(user) {
		a.User, a.Hash = lockedAuthUser, LockedAuthHash
	}
	if !validBcrypt(a.Hash) {
		a.Hash = LockedAuthHash
	}
	return a
}

// Locked는 쓸 수 있는 비밀번호가 없어 막힌 호스트인지다.
func (a *BasicAuth) Locked() bool { return a != nil && a.Hash == LockedAuthHash }
