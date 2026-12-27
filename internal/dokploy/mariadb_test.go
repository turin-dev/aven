package dokploy

import (
	"strings"
	"testing"
)

func mariadbSnapshot(db *Database, env string) *Snapshot {
	return &Snapshot{Projects: []*Project{{Name: "shop", Environments: []*Environment{{Name: "production",
		Databases:    []*Database{db},
		Applications: []*Application{{ID: "a", Name: "web", AppName: "web-1", Status: "done", SourceType: "docker", DockerImage: "ghcr.io/o/web:1", Env: env}},
	}}}}}
}

func TestMariaDBImport(t *testing.T) {
	db := &Database{Kind: "mariadb", ID: "m1", Name: "db", AppName: "shop-db-abc", DatabaseName: "shop", DatabaseUser: "shopper", Password: "app-pw", RootPassword: "root-pw",
		DockerImage: "mariadb:10.11", Mounts: []Mount{{Type: "volume", VolumeName: "shop-db-data", MountPath: "/var/lib/mysql"}}}
	p := Translate(mariadbSnapshot(db, "APP_URL=mariadb://shopper:app-pw@shop-db-abc:3306/shop\nADMIN_URL=mysql://root:root-pw@shop-db-abc:3306/shop\n"+
		"OTHER_URL=mysql://shopper:wrong@shop-db-abc:3306/shop\nDB_HOST=shop-db-abc"), Options{})
	s := find(p, "shop", "db")
	if s == nil || s.Status != Ready || s.Service.DatabaseKind != "mariadb" {
		t.Fatalf("db: %+v", s)
	}
	v := vars(t, s)
	if v["MARIADB_ROOT_PASSWORD"] != "root-pw" || v["MARIADB_USER"] != "shopper" || v["MARIADB_PASSWORD"] != "app-pw" || v["MARIADB_DATABASE"] != "shop" {
		t.Errorf("variables: %v", v)
	}
	var img string
	setting(t, s, "image", &img)
	if img != "mariadb:10.11" || !strings.Contains(s.Data, "mariadb-dump --databases shop") || strings.Contains(s.Data, "-pw") {
		t.Errorf("image %q data %q", img, s.Data)
	}
	w := vars(t, find(p, "shop", "web"))
	for k, want := range map[string]string{
		"APP_URL":   "mariadb://shopper:${{db.MARIADB_PASSWORD}}@${{db.MYSQLHOST}}:${{db.MYSQLPORT}}/shop",
		"ADMIN_URL": "${{db.MYSQL_URL}}",
		"OTHER_URL": "mysql://shopper:wrong@${{db.MYSQLHOST}}:${{db.MYSQLPORT}}/shop",
		"DB_HOST":   "${{db.MYSQLHOST}}",
	} {
		if w[k] != want {
			t.Errorf("%s = %q, want %q", k, w[k], want)
		}
	}
}

func TestMariaDBImportEdgeCases(t *testing.T) {
	// 이미지는 MARIADB_USER=root를 거부한다: root는 앱 사용자로 만들지 않는다.
	s := find(Translate(mariadbSnapshot(&Database{Kind: "mariadb", ID: "m", Name: "db", AppName: "db-1", DatabaseName: "d", DatabaseUser: "root", Password: "p", RootPassword: "r"}, ""), Options{}), "shop", "db")
	if v := vars(t, s); v["MARIADB_USER"] != "" || v["MARIADB_PASSWORD"] != "" || v["MARIADB_ROOT_PASSWORD"] != "r" {
		t.Errorf("root user: %v", v)
	}
	s = find(Translate(mariadbSnapshot(&Database{Kind: "mariadb", ID: "m", Name: "db", AppName: "db-1", DatabaseUser: "u", Password: "p"}, ""), Options{}), "shop", "db")
	if s.Status != Blocked || !strings.Contains(strings.Join(s.Reasons, ""), "root password") {
		t.Errorf("without a root password: %+v", s)
	}
}
