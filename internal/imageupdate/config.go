package imageupdate

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// imageManifest is the part of an image manifest or index that ExposedPorts reads.
type imageManifest struct {
	Config struct {
		Digest string `json:"digest"`
	} `json:"config"`
	Manifests []struct {
		Digest   string `json:"digest"`
		Platform struct {
			OS           string `json:"os"`
			Architecture string `json:"architecture"`
		} `json:"platform"`
	} `json:"manifests"`
}

// ExposedPorts returns the TCP ports an image declares with EXPOSE, read from its config in the
// registry. For a multi-platform image it reads the linux/amd64 variant, or the first one listed.
func (c *Client) ExposedPorts(ctx context.Context, image string) ([]int, error) {
	r, err := Parse(image)
	if err != nil {
		return nil, err
	}
	ref := r.Tag
	if r.Digest != "" {
		ref = r.Digest
	}
	var manifest imageManifest
	if err := c.getJSON(ctx, c.baseURL(r)+"/manifests/"+url.PathEscape(ref), r, manifestAccept, &manifest); err != nil {
		return nil, err
	}
	if len(manifest.Manifests) > 0 {
		chosen := manifest.Manifests[0].Digest
		for _, m := range manifest.Manifests {
			if m.Platform.OS == "linux" && m.Platform.Architecture == "amd64" {
				chosen = m.Digest
				break
			}
		}
		manifest = imageManifest{}
		if err := c.getJSON(ctx, c.baseURL(r)+"/manifests/"+url.PathEscape(chosen), r, manifestAccept, &manifest); err != nil {
			return nil, err
		}
	}
	if manifest.Config.Digest == "" {
		return nil, errors.New("image manifest has no config")
	}
	var config struct {
		Config struct {
			ExposedPorts map[string]struct{} `json:"ExposedPorts"`
		} `json:"config"`
	}
	if err := c.getJSON(ctx, c.baseURL(r)+"/blobs/"+url.PathEscape(manifest.Config.Digest), r, "", &config); err != nil {
		return nil, err
	}
	var ports []int
	for spec := range config.Config.ExposedPorts {
		number, protocol, _ := strings.Cut(spec, "/")
		port, err := strconv.Atoi(number)
		if err == nil && port > 0 && port < 65536 && (protocol == "" || protocol == "tcp") {
			ports = append(ports, port)
		}
	}
	sort.Ints(ports)
	return ports, nil
}

func (c *Client) getJSON(ctx context.Context, rawURL string, r Reference, accept string, out any) error {
	resp, err := c.request(ctx, http.MethodGet, rawURL, r, accept)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out)
}
