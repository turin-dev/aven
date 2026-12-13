package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/turin-dev/aven/internal/store"
)

const appearancePath = "/api/auth/me/appearance"

func checkMeAppearance(t *testing.T, h http.Handler, auth func(*http.Request), want *store.Appearance) {
	t.Helper()
	w := req(h, "GET", "/api/auth/me", "", auth)
	if w.Code != 200 {
		t.Fatalf("get me: %d %s", w.Code, w.Body)
	}
	me := decodeBody[struct {
		Appearance *store.Appearance `json:"appearance"`
	}](t, w)
	if !reflect.DeepEqual(me.Appearance, want) {
		t.Fatalf("me.appearance = %+v, want %+v", me.Appearance, want)
	}
}

func TestAccountAppearance(t *testing.T) {
	f, h := authServer(t)
	alice, aliceC := freshAccount(t, f, "alice@example.com", store.RoleViewer)
	bob, bobC := freshAccount(t, f, "bob@example.com", store.RoleMember)
	samlLogin := httptest.NewRecorder()
	if err := f.srv.startSAMLSession(t.Context(), samlLogin, httptest.NewRequest("GET", "/", nil), alice); err != nil {
		t.Fatal(err)
	}
	secondDevice := withCookie(sessionFrom(t, samlLogin))
	checkMeAppearance(t, h, aliceC, nil)
	put := func(auth func(*http.Request), body string, want store.Appearance) {
		t.Helper()
		w := req(h, "PUT", appearancePath, body, auth)
		if w.Code != 200 || decodeBody[store.Appearance](t, w) != want {
			t.Fatalf("save %s: %d %s, want %+v", body, w.Code, w.Body, want)
		}
	}
	classic := store.Appearance{Theme: "classic", Mode: "dark"}
	railway := store.Appearance{Theme: "railway", Mode: "light"}
	system := store.Appearance{Theme: "classic", Mode: "system"}
	put(aliceC, fmt.Sprintf(`{"theme":"classic","mode":"dark","only_if_unset":true,"user_id":%q}`, bob.ID), classic)
	checkMeAppearance(t, h, secondDevice, &classic)
	checkMeAppearance(t, h, bobC, nil)
	put(bobC, `{"theme":"classic","mode":"system"}`, system)
	put(secondDevice, `{"theme":"railway","mode":"light","only_if_unset":true}`, classic)
	put(secondDevice, `{"theme":"railway","mode":"light"}`, railway)
	put(aliceC, `{"theme":"classic","mode":"dark","only_if_unset":true}`, railway)
	for _, body := range []string{
		`null`, `{}`, `{"theme":"classic"}`, `{"mode":"dark"}`,
		`{"theme":"Classic","mode":"dark"}`, `{"theme":"railway","mode":"auto","only_if_unset":true}`,
		`{"theme":1,"mode":"light"}`, `{"theme":"classic","mode":"dark","only_if_unset":"true"}`,
	} {
		if w := req(h, "PUT", appearancePath, body, aliceC); w.Code != 400 {
			t.Errorf("invalid appearance %s: %d %s", body, w.Code, w.Body)
		}
	}
	checkMeAppearance(t, h, aliceC, &railway)
	checkMeAppearance(t, h, bobC, &system)
}

func TestAccountAppearanceRequiresOwnSession(t *testing.T) {
	f := newOAuthFixture(t)
	f.s.AdminPassword, f.s.APIToken = "owner-password", "env-token"
	builtin, err := f.st.GetUser(t.Context(), store.BuiltinUserID)
	if err != nil {
		t.Fatal(err)
	}
	ownerC := withCookie(testSessionCookie(t, f.s, builtin))
	memberC := withCookie(f.memberC)
	const saved = `{"theme":"railway","mode":"dark"}`
	const change = `{"theme":"classic","mode":"light"}`
	for _, auth := range []func(*http.Request){ownerC, memberC} {
		if w := req(f.h, "PUT", appearancePath, saved, auth); w.Code != 200 {
			t.Fatalf("save with session: %d %s", w.Code, w.Body)
		}
	}
	apiToken := apiTokenPrefix + "appearance"
	if err := f.st.CreateAPIToken(t.Context(), &store.APIToken{UserID: builtin.ID, Name: "appearance", Scope: store.ScopeInstance, Role: store.RoleAdmin}, hashSecret(apiToken)); err != nil {
		t.Fatal(err)
	}
	back := f.consent(f.memberC, authorizeURL(f.clientID, oauthTestRedirect, "openid profile", pkce()),
		map[string]any{"decision": "approve", "scopes": []string{"openid", "profile"}})
	w, oauth := f.exchange(back.Query().Get("code"), oauthTestVerifier)
	if w.Code != 200 {
		t.Fatalf("issue OAuth token: %d %s", w.Code, w.Body)
	}
	for _, token := range []string{f.s.APIToken, apiToken, oauth.AccessToken} {
		auth := withBearer(token)
		checkMeAppearance(t, f.h, auth, nil)
		if w := req(f.h, "PUT", appearancePath, change, auth); w.Code != 403 {
			t.Errorf("bearer write: %d %s", w.Code, w.Body)
		}
	}
	if w := req(f.h, "PUT", appearancePath, change, nil); w.Code != 401 {
		t.Errorf("anonymous write: %d %s", w.Code, w.Body)
	}
	if w := req(f.h, "PUT", appearancePath, change, func(r *http.Request) {
		memberC(r)
		r.Header.Set("Origin", "https://other.example")
	}); w.Code != 403 {
		t.Errorf("cross-origin write: %d %s", w.Code, w.Body)
	}
	if w := req(f.h, "POST", "/api/owner/view-as", fmt.Sprintf(`{"user_id":%q}`, f.member.ID), ownerC); w.Code != 200 {
		t.Fatalf("start view-as: %d %s", w.Code, w.Body)
	}
	checkMeAppearance(t, f.h, ownerC, nil)
	if w := req(f.h, "PUT", appearancePath, change, ownerC); w.Code != 403 {
		t.Errorf("view-as write: %d %s", w.Code, w.Body)
	}
	if err := f.st.SetWorkspace2FAEnforced(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	if w := req(f.h, "PUT", appearancePath, change, memberC); w.Code != 403 {
		t.Errorf("MFA setup required: %d %s", w.Code, w.Body)
	}
	checkMeAppearance(t, f.h, memberC, &store.Appearance{Theme: "railway", Mode: "dark"})
}
