package catalog

import (
	"strings"
	"testing"

	"github.com/turin-dev/aven/internal/store"
)

func TestMariaDBService(t *testing.T) {
	def, ok := DatabaseService("mariadb")
	if !ok {
		t.Fatal("mariadb is not in the catalog")
	}
	if def.Port != 3306 || def.HealthcheckType != "tcp" || len(def.Volumes) != 1 || def.Volumes[0] != "/var/lib/mysql" || !strings.HasPrefix(def.Image, "mariadb:") {
		t.Fatalf("definition: %+v", def)
	}
	in := &store.Instance{}
	def.ApplyToInstance(in)
	if in.Variables["MARIADB_ROOT_PASSWORD"] != def.GeneratedPassword || len(def.GeneratedPassword) < 24 {
		t.Errorf("root password: %v", in.Variables)
	}
	// MySQL 서비스가 주는 접속 변수는 모두 같은 이름과 값 모양으로 있어야 한다(앱이 엔진을 바꿔도 변수 참조가 그대로다).
	my := Databases["mysql"].Variables("pw")
	for _, k := range []string{"MYSQLUSER", "MYSQLHOST", "MYSQLPORT", "MYSQL_URL", "MYSQL_PUBLIC_URL"} {
		if in.Variables[k] == "" || in.Variables[k] != my[k] {
			t.Errorf("%s = %q, mysql has %q", k, in.Variables[k], my[k])
		}
	}
	for k, v := range in.Variables {
		if k != "MARIADB_ROOT_PASSWORD" && strings.Contains(v, def.GeneratedPassword) {
			t.Errorf("%s copies the password instead of referring to it", k)
		}
	}
	keys := CredentialKeys("mariadb")
	if len(keys) != 2 || !keys["MARIADB_ROOT_PASSWORD"] || !keys["MYSQLPASSWORD"] {
		t.Errorf("credential keys: %v", keys)
	}
	if again := def.ForAnotherEnvironment(); again.Variables["MARIADB_ROOT_PASSWORD"] == def.GeneratedPassword {
		t.Error("another environment must get a new password")
	}
}
