package main

import (
	"errors"
	"strings"
	"testing"
)

func TestAddMariaDB(t *testing.T) {
	body, err := parseAddArgs([]string{"--database", "mariadb"})
	if err != nil || body["source_type"] != "database" || body["database_kind"] != "mariadb" {
		t.Fatalf("%v %v", body, err)
	}
	kind := "mariadb"
	if p := devServicePort(&devService{service: svcRef{DatabaseKind: &kind}}); p != 3306 {
		t.Errorf("dev port %d", p)
	}
}

func TestConnectMariaDB(t *testing.T) {
	bin, args, env, err := dbClient("mariadb", "mysql://root:s3cret@proxy.example.com:20002/app")
	if err != nil || bin != "mariadb" || strings.Join(args, " ") != "--protocol=TCP -h proxy.example.com -P 20002 -u root app" || strings.Join(env, " ") != "MYSQL_PWD=s3cret" {
		t.Fatalf("%s %v %v %v", bin, args, env, err)
	}
	have := func(names ...string) func(string) (string, error) {
		return func(b string) (string, error) {
			for _, n := range names {
				if n == b {
					return "/usr/bin/" + b, nil
				}
			}
			return "", errors.New("not found")
		}
	}
	if b, err := findDBClient("mariadb", "mariadb", have("mariadb", "mysql")); err != nil || b != "mariadb" {
		t.Errorf("both: %s %v", b, err)
	}
	if b, err := findDBClient("mariadb", "mariadb", have("mysql")); err != nil || b != "mysql" {
		t.Errorf("mysql fallback: %s %v", b, err)
	}
	if _, err := findDBClient("mariadb", "mariadb", have()); err == nil || !strings.Contains(err.Error(), "mariadb nor mysql") {
		t.Errorf("none: %v", err)
	}
	if _, err := findDBClient("mysql", "mysql", have("mariadb")); err == nil || !strings.Contains(err.Error(), "mysql not found") {
		t.Errorf("mysql stays strict: %v", err)
	}
}
