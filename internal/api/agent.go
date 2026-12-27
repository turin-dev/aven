package api

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/turin-dev/aven/internal/agentchat"
	"github.com/turin-dev/aven/internal/store"
)

type agentSettingsView struct {
	Endpoint string `json:"endpoint"`
	Model    string `json:"model"`
	KeySet   bool   `json:"key_set"`
	KeyHint  string `json:"key_hint,omitempty"`
	// Configured는 채팅을 쓸 수 있는지다(일반 사용자에게는 endpoint를 보여 주지 않으므로 따로 알린다).
	Configured bool `json:"configured"`
}

func agentSettingsOf(cfg store.AgentModelSettings) agentSettingsView {
	v := agentSettingsView{Endpoint: cfg.Endpoint, Model: cfg.Model, KeySet: cfg.APIKey != "", Configured: cfg.Endpoint != "" && cfg.Model != ""}
	if k := cfg.APIKey; len(k) >= 12 {
		v.KeyHint = k[len(k)-4:]
	}
	return v
}

func (s *Server) getAgentSettings(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.Store.AgentModelSettings(r.Context())
	if err != nil {
		s.storeErr(w, err)
		return
	}
	v := agentSettingsOf(cfg)
	if p := principalFrom(r); p != nil && s.instanceLevel(p) < lvAdmin {
		// 일반 사용자는 연결 여부와 모델 이름만 본다(endpoint는 내부 주소일 수 있다).
		v.Endpoint, v.KeyHint = "", ""
	}
	writeJSON(w, 200, v)
}

func (s *Server) putAgentSettings(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Endpoint    string  `json:"endpoint"`
		Model       string  `json:"model"`
		APIKey      *string `json:"api_key"`
		ClearAPIKey bool    `json:"clear_api_key"`
	}
	if !decode(w, r, &in) {
		return
	}
	in.Endpoint = strings.TrimSpace(in.Endpoint)
	in.Model = strings.TrimSpace(in.Model)
	if in.Endpoint == "" && in.Model == "" {
		// 둘 다 비우면 Aven Agent를 끈다(키도 지운다).
		if err := s.Store.SetAgentModelSettings(r.Context(), store.AgentModelSettings{}); err != nil {
			s.storeErr(w, err)
			return
		}
		s.audit(r, "agent_model.updated", "", "Aven Agent 모델 연결 해제")
		writeJSON(w, 200, agentSettingsView{})
		return
	}
	u, err := url.Parse(in.Endpoint)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		writeErr(w, 400, "endpoint must be an absolute HTTP or HTTPS URL without credentials or query parameters")
		return
	}
	if in.Model == "" || len(in.Model) > 200 || strings.ContainsAny(in.Model, "\r\n") {
		writeErr(w, 400, "model is required (max 200 characters)")
		return
	}
	if in.APIKey != nil && (len(*in.APIKey) > 4096 || strings.ContainsAny(*in.APIKey, "\r\n")) {
		writeErr(w, 400, "invalid API key")
		return
	}
	cfg, err := s.Store.AgentModelSettings(r.Context())
	if err != nil {
		s.storeErr(w, err)
		return
	}
	cfg.Endpoint, cfg.Model = strings.TrimRight(in.Endpoint, "/"), in.Model
	if in.ClearAPIKey {
		cfg.APIKey = ""
	} else if in.APIKey != nil && strings.TrimSpace(*in.APIKey) != "" {
		cfg.APIKey = strings.TrimSpace(*in.APIKey)
	}
	if err := s.Store.SetAgentModelSettings(r.Context(), cfg); err != nil {
		s.storeErr(w, err)
		return
	}
	s.audit(r, "agent_model.updated", "", fmt.Sprintf("Aven Agent 모델을 %s (%s)로 설정", cfg.Model, u.Host))
	writeJSON(w, 200, agentSettingsOf(cfg))
}

// testAgentSettings는 저장된 모델 설정으로 짧은 요청을 보내 연결을 확인한다.
func (s *Server) testAgentSettings(w http.ResponseWriter, r *http.Request) {
	cfg, ok := s.agentModel(w, r)
	if !ok {
		return
	}
	client := &agentchat.Client{BaseURL: cfg.Endpoint, APIKey: cfg.APIKey, Model: cfg.Model}
	reply, err := client.Complete(r.Context(), []agentchat.Message{{Role: "user", Content: "Reply with the single word: ok"}}, nil, nil)
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "error": redactModelError(cfg.APIKey, err.Error())})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "reply": truncate(reply.Content, 200)})
}

func (s *Server) agentModel(w http.ResponseWriter, r *http.Request) (store.AgentModelSettings, bool) {
	cfg, err := s.Store.AgentModelSettings(r.Context())
	if err != nil {
		s.storeErr(w, err)
		return cfg, false
	}
	if cfg.Endpoint == "" || cfg.Model == "" {
		writeErr(w, 503, "Aven Agent 모델이 설정되지 않았습니다. 작업 공간 admin이 설정 > Aven Agent에서 연결하세요")
		return cfg, false
	}
	return cfg, true
}
