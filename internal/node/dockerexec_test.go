//go:build !windows

package node

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeEngine은 exec에 필요한 Docker Engine API만 흉내 낸다(unix socket).
type fakeEngine struct {
	mu      sync.Mutex
	created map[string]any
	resized string
}

func (f *fakeEngine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == "GET" && r.URL.Path == "/containers/aven-web-a/json":
		json.NewEncoder(w).Encode(map[string]any{"Config": map[string]any{"Labels": map[string]string{LabelManaged: "true", LabelRole: RoleApp}}, "State": map[string]any{"Running": true}})
	case r.Method == "GET" && r.URL.Path == "/containers/aven-proxy/json":
		json.NewEncoder(w).Encode(map[string]any{"Config": map[string]any{"Labels": map[string]string{LabelManaged: "true", LabelRole: "proxy"}}, "State": map[string]any{"Running": true}})
	case r.Method == "POST" && r.URL.Path == "/containers/aven-web-a/exec":
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.created = body
		f.mu.Unlock()
		w.WriteHeader(201)
		w.Write([]byte(`{"Id":"e1"}`))
	case r.Method == "POST" && r.URL.Path == "/exec/e1/start":
		if r.Header.Get("Upgrade") != "tcp" {
			http.Error(w, "no upgrade", 400)
			return
		}
		conn, brw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		brw.WriteString("HTTP/1.1 101 UPGRADED\r\nContent-Type: application/vnd.docker.raw-stream\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\nwelcome\r\n")
		brw.Flush()
		// 입력을 그대로 돌려주다가 "exit"이 오면 끝낸다
		rd := bufio.NewReader(brw)
		buf := make([]byte, 256)
		for {
			n, err := rd.Read(buf)
			if n > 0 {
				if strings.Contains(string(buf[:n]), "exit") {
					return
				}
				conn.Write(buf[:n])
			}
			if err != nil {
				return
			}
		}
	case r.Method == "POST" && r.URL.Path == "/exec/e1/resize":
		f.mu.Lock()
		f.resized = r.URL.RawQuery
		f.mu.Unlock()
		w.WriteHeader(201)
	case r.Method == "GET" && r.URL.Path == "/exec/e1/json":
		w.Write([]byte(`{"Running":false,"ExitCode":4}`))
	default:
		http.Error(w, `{"message":"no such container"}`, 404)
	}
}

func TestEngineExec(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "docker.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Skip("unix socket:", err)
	}
	fe := &fakeEngine{}
	srv := &http.Server{Handler: fe}
	go srv.Serve(ln)
	defer srv.Close()
	t.Setenv("DOCKER_HOST", "unix://"+sock)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	d := &Docker{}
	if _, err := d.Exec(ctx, "aven-proxy", []string{"sh"}, 80, 24); err == nil || !strings.Contains(err.Error(), "not an Aven-managed workload") {
		t.Errorf("proxy container allowed: %v", err)
	}
	if _, err := d.Exec(ctx, "aven-missing", []string{"sh"}, 80, 24); err != ErrNoContainer {
		t.Errorf("missing: %v", err)
	}
	s, err := d.Exec(ctx, "aven-web-a", []string{"sh", "-lc", "exec sh"}, 100, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	fe.mu.Lock()
	c := fe.created
	fe.mu.Unlock()
	if c["Tty"] != true || c["AttachStdin"] != true || len(c["Cmd"].([]any)) != 3 {
		t.Errorf("create body: %v", c)
	}
	if cs, _ := json.Marshal(c["ConsoleSize"]); string(cs) != "[30,100]" {
		t.Errorf("console size: %s", cs)
	}
	buf := make([]byte, 64)
	got := ""
	for !strings.Contains(got, "welcome") {
		n, err := s.Read(buf)
		if err != nil {
			t.Fatal(err)
		}
		got += string(buf[:n])
	}
	s.Write([]byte("hi"))
	got = ""
	for !strings.Contains(got, "hi") {
		n, err := s.Read(buf)
		if err != nil {
			t.Fatal(err)
		}
		got += string(buf[:n])
	}
	if err := s.Resize(ctx, 120, 40); err != nil {
		t.Fatal(err)
	}
	fe.mu.Lock()
	if fe.resized != "h=40&w=120" {
		t.Errorf("resize query: %s", fe.resized)
	}
	fe.mu.Unlock()
	s.Write([]byte("exit"))
	io.Copy(io.Discard, s)
	if code, err := s.Wait(ctx); err != nil || code != 4 {
		t.Errorf("wait: %d %v", code, err)
	}
}

// net.Pipe exercises the actual HTTP transport without requiring an OS socket.
func TestEngineClientClosesConnection(t *testing.T) {
	client := (&engine{}).client()
	transport := client.Transport.(*http.Transport)
	defer client.CloseIdleConnections()
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()
	transport.DialContext = func(context.Context, string, string) (net.Conn, error) {
		return left, nil
	}
	closed := make(chan error, 1)
	go func() {
		br := bufio.NewReader(right)
		request, err := http.ReadRequest(br)
		if err != nil {
			closed <- err
			return
		}
		request.Body.Close()
		if _, err := io.WriteString(right, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\n{}"); err != nil {
			closed <- err
			return
		}
		_, err = br.ReadByte()
		closed <- err
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker/test", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(resp.Body); err != nil {
		resp.Body.Close()
		t.Fatal(err)
	}
	resp.Body.Close()
	select {
	case err := <-closed:
		if err != io.EOF {
			t.Fatalf("connection closure: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("completed request did not close the connection")
	}
}

// JSON requests use short-lived transports, so a completed request must
// close its socket even if the daemon supports HTTP keep-alive.
func TestEngineRequestClosesSocket(t *testing.T) {
	for _, tc := range []struct {
		name      string
		status    int
		body      string
		decode    bool
		wantError bool
	}{
		{name: "decoded", status: http.StatusOK, body: `{"Id":"e1"}`, decode: true},
		{name: "empty", status: http.StatusNoContent},
		{name: "not found", status: http.StatusNotFound, body: `{"message":"missing"}`, wantError: true},
		{name: "daemon error", status: http.StatusInternalServerError, body: `{"message":"failed"}`, wantError: true},
		{name: "invalid JSON", status: http.StatusOK, body: `not-json`, decode: true, wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sock := filepath.Join(t.TempDir(), "docker.sock")
			ln, err := net.Listen("unix", sock)
			if err != nil {
				t.Skip("unix socket:", err)
			}
			closed := make(chan struct{}, 1)
			srv := &http.Server{
				Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(tc.status)
					io.WriteString(w, tc.body)
				}),
				ConnState: func(_ net.Conn, state http.ConnState) {
					if state == http.StateClosed {
						closed <- struct{}{}
					}
				},
			}
			go srv.Serve(ln)
			defer srv.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			e := &engine{sock: sock}
			var decoded struct {
				ID string `json:"Id"`
			}
			var out any
			if tc.decode {
				out = &decoded
			}
			if err := e.do(ctx, http.MethodGet, "/test", nil, out); (err != nil) != tc.wantError {
				t.Fatalf("unexpected request result: %v", err)
			}
			if tc.decode && !tc.wantError && decoded.ID != "e1" {
				t.Fatalf("decoded ID = %q", decoded.ID)
			}
			select {
			case <-closed:
			case <-ctx.Done():
				t.Fatal("completed JSON request left an open Docker API connection")
			}
		})
	}
}

func TestExecHelpers(t *testing.T) {
	if c, r := ClampTermSize(0, 0); c != 80 || r != 24 {
		t.Error(c, r)
	}
	if c, r := ClampTermSize(5000, 2); c != 1000 || r != 2 {
		t.Error(c, r)
	}
	for role, ok := range map[string]bool{RoleApp: true, RoleCron: true, RoleHelper: false, RoleTCPProxy: false, "proxy": false, "": false} {
		err := CheckExecTarget("aven-x", map[string]string{LabelManaged: "true", LabelRole: role})
		if (err == nil) != ok {
			t.Errorf("role %q: %v", role, err)
		}
	}
	if CheckExecTarget("aven-x", map[string]string{LabelRole: RoleApp}) == nil {
		t.Error("unmanaged allowed")
	}
	t.Setenv("DOCKER_HOST", "tcp://1.2.3.4:2375")
	if _, err := DockerSocket(); err == nil {
		t.Error("tcp DOCKER_HOST accepted")
	}
	t.Setenv("DOCKER_HOST", "")
	if s, _ := DockerSocket(); s != "/var/run/docker.sock" {
		t.Error(s)
	}
}
