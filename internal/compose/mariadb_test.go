package compose

import "testing"

func TestMariaDBImageIcon(t *testing.T) {
	for image, want := range map[string]string{"mariadb:11.8": "mariadb", "docker.io/library/mariadb": "mariadb", "mysql:8.4": "mysql"} {
		if got := imageIcon(image); got != want {
			t.Errorf("%s: %s, want %s", image, got, want)
		}
	}
}
