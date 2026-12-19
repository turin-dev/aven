package kubernetes

import "testing"

func TestValidateHelmCredentialTarget(t *testing.T) {
	creds := func(chart, repository string) HelmUpgradeOptions {
		return HelmUpgradeOptions{Chart: chart, Repository: repository, RepositoryUsername: "bot", RepositoryPassword: "secret"}
	}
	cases := []struct {
		name    string
		options HelmUpgradeOptions
		valid   bool
	}{
		{"OCI registry", creds("oci://registry.example.com:5000/charts/app", ""), true},
		{"OCI chart with a repository URL", creds("oci://registry.example.com/charts/app", "https://charts.example.com"), false},
		{"OCI chart without a host", creds("oci:///charts/app", ""), false},
		{"HTTPS repository", creds("app", "https://charts.example.com"), true},
		{"plain HTTP repository", creds("app", "http://charts.example.com"), false},
		{"repository chart given as a URL", creds("https://charts.example.com/app-1.0.0.tgz", "https://charts.example.com"), false},
		{"no repository and no OCI chart", creds("app", ""), false},
		{"password without username", HelmUpgradeOptions{Chart: "oci://registry.example.com/app", RepositoryPassword: "secret"}, false},
	}
	for _, tc := range cases {
		if err := validateHelmCredentialTarget(tc.options); (err == nil) != tc.valid {
			t.Errorf("%s: err = %v, want valid = %v", tc.name, err, tc.valid)
		}
	}
	if host, ok := helmOCIRegistry("oci://registry.example.com:5000/charts/app"); !ok || host != "registry.example.com:5000" {
		t.Fatalf("helmOCIRegistry = %q, %v", host, ok)
	}
}
