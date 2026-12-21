package imageupdate

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestExposedPortsFollowsTheIndexToTheConfig(t *testing.T) {
	responses := map[string]string{
		"/v2/library/nginx/manifests/1":          `{"manifests":[{"digest":"sha256:arm","platform":{"os":"linux","architecture":"arm64"}},{"digest":"sha256:amd","platform":{"os":"linux","architecture":"amd64"}}]}`,
		"/v2/library/nginx/manifests/sha256:amd": `{"config":{"digest":"sha256:cfg"}}`,
		"/v2/library/nginx/blobs/sha256:cfg":     `{"config":{"ExposedPorts":{"8443/tcp":{},"80/tcp":{},"53/udp":{}}}}`,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := responses[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(body))
	}))
	defer server.Close()
	c := &Client{HTTP: server.Client(), base: server.URL}
	ports, err := c.ExposedPorts(context.Background(), "nginx:1")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ports, []int{80, 8443}) {
		t.Fatalf("ports = %v, want [80 8443]", ports)
	}
}
